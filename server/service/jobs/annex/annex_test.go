package annex

import (
	"context"
	"errors"
	"testing"
	"time"
)

var (
	fixedNow     = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	testDiskBase = "https://cdn.example.com"
	fixedURL     = DiskBaseURL(func(string) string { return testDiskBase })
)

func testCtx() context.Context { return context.Background() }

// newTestService builds a Service over in-memory store/object bucket with a
// fixed clock and a fixed public URL prefix.
func newTestService() (*MemoryStore, *MemoryObjectStore, *Service) {
	store := NewMemoryStore()
	objects := NewMemoryObjectStore()
	svc := New(store, objects, WithNow(func() time.Time { return fixedNow }), WithDiskBaseURL(fixedURL))
	return store, objects, svc
}

func seedRecord(store *MemoryStore, r Record) *Record {
	got, err := store.Create(testCtx(), &r)
	if err != nil {
		panic(err)
	}
	return got
}

func TestCreateWritesImmutableObjectThenLedger(t *testing.T) {
	store, objects, svc := newTestService()
	data := []byte("hello annex")

	rec, err := svc.Create(testCtx(), NewInput{MIME: "text/plain", Ext: "txt"}, data)
	if err != nil {
		t.Fatal(err)
	}

	wantHash := hashHex(data)
	wantKey := "uploads/20261009/" + wantHash + ".txt"
	if rec.Path != wantKey {
		t.Fatalf("Path = %q, want %q", rec.Path, wantKey)
	}
	if rec.Hash != wantHash || rec.Size != int64(len(data)) || rec.MIME != "text/plain" || rec.Ext != "txt" {
		t.Fatalf("record fields = %+v, want hash/size/mime/ext set", rec)
	}
	if rec.Disk != DefaultDisk {
		t.Fatalf("Disk = %q, want %q", rec.Disk, DefaultDisk)
	}

	// The object bytes live only in the isolated bucket.
	if got, ok := objects.Bytes(wantKey); !ok || string(got) != "hello annex" {
		t.Fatalf("bucket[%q] = %q (present=%v), want the written bytes", wantKey, got, ok)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
}

func TestCreatePutFailureLeavesNoRow(t *testing.T) {
	store, objects, svc := newTestService()
	upstream := errors.New("bucket down")
	objects.SetFailPut(upstream)

	if _, err := svc.Create(testCtx(), NewInput{MIME: "text/plain", Ext: "txt"}, []byte("x")); !errors.Is(err, upstream) {
		t.Fatalf("Create err = %v, want upstream put error", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (no row on write failure)", store.RowCount())
	}
}

func TestCreateValidationFailureLeavesNoRow(t *testing.T) {
	store, objects, svc := newTestService()
	objects.SetCorruptPut(true) // written bytes won't match what we validate against

	if _, err := svc.Create(testCtx(), NewInput{MIME: "text/plain", Ext: "txt"}, []byte("x")); !errors.Is(err, ErrObjectMismatch) {
		t.Fatalf("Create err = %v, want ErrObjectMismatch", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (no row on checksum failure)", store.RowCount())
	}
	if objects.Count() != 0 {
		t.Fatalf("bucket objects = %d, want 0 (corrupt object rolled back)", objects.Count())
	}
}

func TestReplaceValidationFailureSameKeyRestoresOldVersion(t *testing.T) {
	store, objects, svc := newTestService()
	data := []byte("same bytes")
	old, err := svc.Create(testCtx(), NewInput{MIME: "text/plain", Ext: "txt"}, data)
	if err != nil {
		t.Fatal(err)
	}
	oldKey := old.Path

	objects.SetCorruptNextPut(true)
	if _, err := svc.Replace(testCtx(), old.ID, data, "text/plain", "txt"); !errors.Is(err, ErrObjectMismatch) {
		t.Fatalf("Replace err = %v, want ErrObjectMismatch", err)
	}
	row, err := store.FindByID(testCtx(), old.ID)
	if err != nil || row == nil || row.Path != oldKey {
		t.Fatalf("row after checksum failure = %+v (%v), want unchanged path %q", row, err, oldKey)
	}
	got, ok := objects.Bytes(oldKey)
	if !ok || string(got) != string(data) {
		t.Fatalf("old object after failed same-key replace = %q (present=%v), want original bytes", got, ok)
	}
}

func TestReplaceSwitchesReference(t *testing.T) {
	store, objects, svc := newTestService()

	old := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/old/oldhash.txt", Hash: "oldhash", Size: 3,
		MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow.Add(-time.Hour),
	})
	oldKey := old.Path
	if err := objects.Put(testCtx(), oldKey, []byte("old"), ""); err != nil {
		t.Fatal(err)
	}

	newData := []byte("new object bytes")
	rec, err := svc.Replace(testCtx(), old.ID, newData, "text/plain", "txt")
	if err != nil {
		t.Fatal(err)
	}

	newKey := "uploads/20261009/" + hashHex(newData) + ".txt"
	if rec.Path != newKey {
		t.Fatalf("switched Path = %q, want %q", rec.Path, newKey)
	}
	if rec.ID != old.ID {
		t.Fatalf("ID = %d, want the same row %d", rec.ID, old.ID)
	}

	got, ok := objects.Bytes(newKey)
	if !ok || string(got) != "new object bytes" {
		t.Fatalf("new object unreadable: %q (present=%v)", got, ok)
	}

	// Ledger still has exactly one row, now pointing at the new object.
	rows := store.IDs()
	if len(rows) != 1 || rows[0] != old.ID {
		t.Fatalf("ledger ids = %v, want [%d]", rows, old.ID)
	}
}

func TestReplacePutFailureKeepsOldVersion(t *testing.T) {
	store, objects, svc := newTestService()

	old := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/old/oldhash.txt", Hash: "oldhash", Size: 3,
		MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow.Add(-time.Hour),
	})
	oldKey := old.Path
	if err := objects.Put(testCtx(), oldKey, []byte("old"), ""); err != nil {
		t.Fatal(err)
	}

	upstream := errors.New("bucket down")
	objects.SetFailPut(upstream)

	if _, err := svc.Replace(testCtx(), old.ID, []byte("new"), "text/plain", "txt"); !errors.Is(err, upstream) {
		t.Fatalf("Replace err = %v, want upstream put error", err)
	}

	// Old row unchanged.
	row, err := store.FindByID(testCtx(), old.ID)
	if err != nil || row == nil {
		t.Fatalf("old row lost: (%v, %v)", row, err)
	}
	if row.Path != oldKey {
		t.Fatalf("Path after failed replace = %q, want old %q", row.Path, oldKey)
	}
	// Old object still readable from the isolated bucket.
	if got, ok := objects.Bytes(oldKey); !ok || string(got) != "old" {
		t.Fatalf("old object unreadable after failed replace: %q (present=%v)", got, ok)
	}
}

func TestReplaceValidationFailureKeepsOldVersion(t *testing.T) {
	store, objects, svc := newTestService()

	old := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/old/oldhash.txt", Hash: "oldhash", Size: 3,
		MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow.Add(-time.Hour),
	})
	oldKey := old.Path
	if err := objects.Put(testCtx(), oldKey, []byte("old"), ""); err != nil {
		t.Fatal(err)
	}

	objects.SetCorruptPut(true) // new object is written corrupted, checksum fails

	if _, err := svc.Replace(testCtx(), old.ID, []byte("new"), "text/plain", "txt"); !errors.Is(err, ErrObjectMismatch) {
		t.Fatalf("Replace err = %v, want ErrObjectMismatch", err)
	}

	row, err := store.FindByID(testCtx(), old.ID)
	if err != nil || row == nil || row.Path != oldKey {
		t.Fatalf("row after checksum failure = %+v (%v), want old path %q", row, err, oldKey)
	}
	if got, ok := objects.Bytes(oldKey); !ok || string(got) != "old" {
		t.Fatalf("old object unreadable after checksum failure: %q (present=%v)", got, ok)
	}
}

func TestReplaceNotFound(t *testing.T) {
	_, _, svc := newTestService()
	if _, err := svc.Replace(testCtx(), 9999, []byte("x"), "text/plain", "txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Replace err = %v, want ErrNotFound", err)
	}
}

func TestResolveURLFoundAndMissing(t *testing.T) {
	store, _, svc := newTestService()
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/2026/abc 123/x y.jpg", Hash: "h", Size: 1,
		MIME: "image/jpeg", Ext: "jpg", CreatedAt: fixedNow,
	})

	u, found, err := svc.ResolveURL(testCtx(), rec.ID)
	if err != nil || !found {
		t.Fatalf("ResolveURL(existing) = (%q, %v, %v), want found", u, found, err)
	}
	if u != "https://cdn.example.com/uploads/2026/abc%20123/x%20y.jpg" {
		t.Fatalf("URL = %q, want escaped URL", u)
	}

	u, found, err = svc.ResolveURL(testCtx(), 9999)
	if err != nil || found {
		t.Fatalf("ResolveURL(missing) = (%q, %v, %v), want found=false nil err", u, found, err)
	}
}

func TestDeleteUnreferencedWithoutForce(t *testing.T) {
	store, objects, svc := newTestService()
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/2026/a.txt", Hash: "h", Size: 1,
		MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow,
	})
	if err := objects.Put(testCtx(), rec.Path, []byte("a"), ""); err != nil {
		t.Fatal(err)
	}

	if err := svc.Delete(testCtx(), rec.ID, false); err != nil {
		t.Fatalf("Delete(unreferenced, no force) err = %v, want nil", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", store.RowCount())
	}
	if objects.Has(rec.Path) {
		t.Fatalf("object %q still present, want deleted", rec.Path)
	}
}

func TestDeleteRealReferenceRequiresForce(t *testing.T) {
	store, objects, svc := newTestService()
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/2026/a.jpg", Hash: "h", Size: 1,
		MIME: "image/jpeg", Ext: "jpg", MID: MidAdminLoginBg, RID: 7, CreatedAt: fixedNow,
	})
	if err := objects.Put(testCtx(), rec.Path, []byte("a"), ""); err != nil {
		t.Fatal(err)
	}

	// No force: refused, nothing touched.
	if err := svc.Delete(testCtx(), rec.ID, false); !errors.Is(err, ErrInUse) {
		t.Fatalf("Delete(referenced, no force) err = %v, want ErrInUse", err)
	}
	if store.RowCount() != 1 || !objects.Has(rec.Path) {
		t.Fatalf("referenced row/object mutated on refused delete: rows=%d object_present=%v", store.RowCount(), objects.Has(rec.Path))
	}

	// Force: object and ledger row cleared together.
	if err := svc.Delete(testCtx(), rec.ID, true); err != nil {
		t.Fatalf("Delete(referenced, force) err = %v, want nil", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 after force delete", store.RowCount())
	}
	if objects.Has(rec.Path) {
		t.Fatalf("object %q still present after force delete", rec.Path)
	}
}

func TestDeleteLegacyUploadNeedsNoForce(t *testing.T) {
	store, objects, svc := newTestService()
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/2026/a.jpg", Hash: "h", Size: 1,
		MIME: "image/jpeg", Ext: "jpg", MID: MidLegacyUpload, RID: 0, CreatedAt: fixedNow,
	})
	if err := objects.Put(testCtx(), rec.Path, []byte("a"), ""); err != nil {
		t.Fatal(err)
	}

	if err := svc.Delete(testCtx(), rec.ID, false); err != nil {
		t.Fatalf("Delete(legacy, no force) err = %v, want nil (LegacyUpload is not a real reference)", err)
	}
	if store.RowCount() != 0 || objects.Has(rec.Path) {
		t.Fatalf("legacy row/object not cleared: rows=%d object_present=%v", store.RowCount(), objects.Has(rec.Path))
	}
}

func TestDeleteNotFound(t *testing.T) {
	_, _, svc := newTestService()
	if err := svc.Delete(testCtx(), 9999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete err = %v, want ErrNotFound", err)
	}
}

func TestPruneOnlyRemovesUnreferencedOldRows(t *testing.T) {
	store, objects, svc := newTestService()

	old := fixedNow.Add(-3 * 24 * time.Hour)
	recent := fixedNow.Add(-1 * time.Hour)

	unrefOld := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/uold.txt", Hash: "h1", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: old,
	})
	referencedOld := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/rold.jpg", Hash: "h2", Size: 1, MIME: "image/jpeg", Ext: "jpg", MID: MidVod, RID: 1, CreatedAt: old,
	})
	legacyOld := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/lold.jpg", Hash: "h3", Size: 1, MIME: "image/jpeg", Ext: "jpg", MID: MidLegacyUpload, RID: 0, CreatedAt: old,
	})
	unrefRecent := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/urecent.txt", Hash: "h4", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: recent,
	})

	for _, rec := range []*Record{unrefOld, referencedOld, legacyOld, unrefRecent} {
		if err := objects.Put(testCtx(), rec.Path, []byte(rec.Path), ""); err != nil {
			t.Fatal(err)
		}
	}

	count, err := svc.Prune(testCtx(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("prune count = %d, want 1 (only the unreferenced old row)", count)
	}

	// Only the unreferenced old row's object+row are gone; referenced and
	// LegacyUpload survive even though they are old, and the recent unreferenced
	// row survives too.
	if objects.Has(unrefOld.Path) {
		t.Fatalf("unreferenced old object still present, want pruned")
	}
	if r, err := store.FindByID(testCtx(), unrefOld.ID); err != nil || r != nil {
		t.Fatalf("unreferenced old row still present (%v), want pruned", err)
	}
	for _, keep := range []*Record{referencedOld, legacyOld, unrefRecent} {
		if !objects.Has(keep.Path) {
			t.Fatalf("object %q was mis-deleted by prune", keep.Path)
		}
		if r, err := store.FindByID(testCtx(), keep.ID); err != nil || r == nil {
			t.Fatalf("row %d was mis-deleted by prune (%v)", keep.ID, err)
		}
	}
}

func TestPruneKeepsRowWhenObjectDeleteFails(t *testing.T) {
	store, objects, svc := newTestService()
	old := fixedNow.Add(-3 * 24 * time.Hour)
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/uold.txt", Hash: "h", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: old,
	})
	if err := objects.Put(testCtx(), rec.Path, []byte("a"), ""); err != nil {
		t.Fatal(err)
	}
	objects.SetFailDelete(errors.New("delete down"))

	count, err := svc.Prune(testCtx(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("prune count = %d, want 0 (object delete failed)", count)
	}
	if r, err := store.FindByID(testCtx(), rec.ID); err != nil || r == nil {
		t.Fatalf("row removed despite failed object delete: (%v, %v)", r, err)
	}
}

// TestPruneWatermarkExemption verifies the v11 AnnexService::prune watermark
// exemption: an unreferenced row whose id equals the configured
// watermark.image_annex_id is never pruned, while other unreferenced old rows
// are still cleaned.
func TestPruneWatermarkExemption(t *testing.T) {
	store, objects, _ := newTestService()
	old := fixedNow.Add(-3 * 24 * time.Hour)

	watermark := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/watermark.png", Hash: "h1", Size: 1, MIME: "image/png", Ext: "png", CreatedAt: old,
	})
	unrefOld := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/uold.txt", Hash: "h2", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: old,
	})
	for _, rec := range []*Record{watermark, unrefOld} {
		if err := objects.Put(testCtx(), rec.Path, []byte(rec.Path), ""); err != nil {
			t.Fatal(err)
		}
	}

	svc := New(store, objects,
		WithNow(func() time.Time { return fixedNow }),
		WithDiskBaseURL(fixedURL),
		WithWatermarkAnnexID(func() (int64, bool) { return watermark.ID, true }),
	)

	count, err := svc.Prune(testCtx(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("prune count = %d, want 1 (watermark exempted, other unreferenced old row removed)", count)
	}

	// The watermark row and object survive; the other unreferenced old row/object are gone.
	if r, err := store.FindByID(testCtx(), watermark.ID); err != nil || r == nil {
		t.Fatalf("watermark row was pruned: (%v, %v)", r, err)
	}
	if !objects.Has(watermark.Path) {
		t.Fatalf("watermark object %q was pruned", watermark.Path)
	}
	if r, err := store.FindByID(testCtx(), unrefOld.ID); err != nil || r != nil {
		t.Fatalf("unreferenced old row should be pruned: (%v, %v)", r, err)
	}
	if objects.Has(unrefOld.Path) {
		t.Fatalf("unreferenced old object %q should be pruned", unrefOld.Path)
	}
}

// TestPruneWatermarkExemptionOnlyWhenConfigured verifies that no row is
// exempted when the watermark resolver reports ok=false (the default wiring
// and any "config unset" path).
func TestPruneWatermarkExemptionOnlyWhenConfigured(t *testing.T) {
	store, objects, _ := newTestService()
	old := fixedNow.Add(-3 * 24 * time.Hour)

	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/uold.txt", Hash: "h", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: old,
	})
	if err := objects.Put(testCtx(), rec.Path, []byte("a"), ""); err != nil {
		t.Fatal(err)
	}

	svc := New(store, objects,
		WithNow(func() time.Time { return fixedNow }),
		WithWatermarkAnnexID(func() (int64, bool) { return rec.ID, false }), // config unset
	)

	count, err := svc.Prune(testCtx(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("prune count = %d, want 1 (no watermark configured, row pruned)", count)
	}
	if r, err := store.FindByID(testCtx(), rec.ID); err != nil || r != nil {
		t.Fatalf("row should be pruned when no watermark is configured: (%v, %v)", r, err)
	}
	if objects.Has(rec.Path) {
		t.Fatalf("object should be pruned when no watermark is configured")
	}
}

func TestHasRealReference(t *testing.T) {
	cases := []struct {
		mid  int32
		want bool
	}{
		{MidNone, false},
		{MidLegacyUpload, false},
		{MidVod, true},
		{MidAdminLoginBg, true},
	}
	for _, c := range cases {
		if got := (&Record{MID: c.mid}).HasRealReference(); got != c.want {
			t.Fatalf("HasRealReference(mid=%d) = %v, want %v", c.mid, got, c.want)
		}
	}
}

func TestPublicURL(t *testing.T) {
	cases := []struct {
		name string
		base string
		path string
		want string
	}{
		{"plain", "https://cdn.example.com", "uploads/2026/a.jpg", "https://cdn.example.com/uploads/2026/a.jpg"},
		{"trailing slash", "https://cdn.example.com/", "uploads/a.jpg", "https://cdn.example.com/uploads/a.jpg"},
		{"escape spaces", "https://cdn.example.com", "uploads/a b/c d.jpg", "https://cdn.example.com/uploads/a%20b/c%20d.jpg"},
		{"no base", "", "uploads/a.jpg", ""},
		{"empty segment", "https://cdn.example.com", "uploads//a.jpg", ""},
		{"dot segment", "https://cdn.example.com", "uploads/../a.jpg", ""},
		{"backslash", "https://cdn.example.com", "uploads\\a.jpg", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PublicURL(c.base, c.path); got != c.want {
				t.Fatalf("PublicURL(%q, %q) = %q, want %q", c.base, c.path, got, c.want)
			}
		})
	}
}

func TestCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrInUse, CodeInUse},
		{ErrObjectMismatch, CodeObjectMismatch},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
	}
}
