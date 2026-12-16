package annextool

import (
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// seedWithObject seeds an annex row and its object bytes.
func seedWithObject(t *testing.T, ledger *MemoryLedger, objects *annex.MemoryObjectStore, r annex.Record, data []byte) *annex.Record {
	t.Helper()
	rec := seedAnnex(ledger, r)
	if err := objects.Put(testCtx(), rec.Path, data, ""); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestBatchDeleteUnreferencedDeletesObjectAndRow(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	rec := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/a.txt", Hash: "h", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow,
	}, []byte("a"))

	res, err := svc.BatchDelete(testCtx(), []int64{rec.ID}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || res.Deleted[0].ID != rec.ID {
		t.Fatalf("Deleted = %+v, want one row %d", res.Deleted, rec.ID)
	}
	if ledger.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0", ledger.RowCount())
	}
	if objects.Has(rec.Path) {
		t.Fatalf("object %q still present, want deleted", rec.Path)
	}
}

func TestBatchDeleteRealReferenceRefusedWithoutForce(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	free := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/free.jpg", Hash: "h1", Size: 1, MIME: "image/jpeg", Ext: "jpg", CreatedAt: fixedNow,
	}, []byte("f"))
	used := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/used.jpg", Hash: "h2", Size: 1, MIME: "image/jpeg", Ext: "jpg", MID: annex.MidArt, RID: 9, CreatedAt: fixedNow,
	}, []byte("u"))

	res, err := svc.BatchDelete(testCtx(), []int64{free.ID, used.ID}, nil, false)
	if !errors.Is(err, annex.ErrInUse) {
		t.Fatalf("err = %v, want annex.ErrInUse (whole-batch rejection)", err)
	}
	if len(res.Deleted) != 0 {
		t.Fatalf("Deleted = %+v, want nothing deleted on whole-batch rejection", res.Deleted)
	}
	if len(res.InUse) != 1 || res.InUse[0].ID != used.ID || res.InUse[0].MID != annex.MidArt || res.InUse[0].RID != 9 {
		t.Fatalf("InUse = %+v, want the referenced row", res.InUse)
	}
	// Whole-batch rejection: BOTH rows are untouched — the free row's object
	// and ledger row must also survive.
	if !objects.Has(used.Path) {
		t.Fatalf("referenced object %q was deleted", used.Path)
	}
	if !objects.Has(free.Path) {
		t.Fatalf("unreferenced object %q was deleted despite whole-batch rejection", free.Path)
	}
	if ledger.RowCount() != 2 {
		t.Fatalf("ledger rows = %d, want 2 (nothing deleted)", ledger.RowCount())
	}
}

func TestBatchDeleteForceDeletesReferenced(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	used := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/used.jpg", Hash: "h", Size: 1, MIME: "image/jpeg", Ext: "jpg", MID: annex.MidVod, RID: 5, CreatedAt: fixedNow,
	}, []byte("u"))

	res, err := svc.BatchDelete(testCtx(), []int64{used.ID}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || len(res.InUse) != 0 {
		t.Fatalf("Deleted=%+v InUse=%+v, want force delete", res.Deleted, res.InUse)
	}
	if ledger.RowCount() != 0 || objects.Has(used.Path) {
		t.Fatalf("force delete left rows=%d object_present=%v", ledger.RowCount(), objects.Has(used.Path))
	}
}

func TestBatchDeleteLegacyUploadNeedsNoForce(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	legacy := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/legacy.jpg", Hash: "h", Size: 1, MIME: "image/jpeg", Ext: "jpg", MID: annex.MidLegacyUpload, RID: 0, CreatedAt: fixedNow,
	}, []byte("l"))

	res, err := svc.BatchDelete(testCtx(), []int64{legacy.ID}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || len(res.InUse) != 0 {
		t.Fatalf("Deleted=%+v InUse=%+v, want LegacyUpload deletable without force", res.Deleted, res.InUse)
	}
}

func TestBatchDeleteByPathAndNotFoundEcho(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	byPath := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/a.jpg", Hash: "h", Size: 1, MIME: "image/jpeg", Ext: "jpg", CreatedAt: fixedNow,
	}, []byte("a"))

	res, err := svc.BatchDelete(testCtx(), []int64{999999999}, []string{"uploads/a.jpg", "uploads/gone.jpg"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || res.Deleted[0].ID != byPath.ID {
		t.Fatalf("Deleted = %+v, want the by-path row", res.Deleted)
	}
	if len(res.NotFound.IDs) != 1 || res.NotFound.IDs[0] != 999999999 {
		t.Fatalf("NotFound.IDs = %v, want [999999999]", res.NotFound.IDs)
	}
	if len(res.NotFound.Paths) != 1 || res.NotFound.Paths[0] != "uploads/gone.jpg" {
		t.Fatalf("NotFound.Paths = %v, want the missing path", res.NotFound.Paths)
	}
}

func TestBatchDeleteDedupesIDs(t *testing.T) {
	ledger, objects, _, _, _, svc := newToolFixture()
	rec := seedWithObject(t, ledger, objects, annex.Record{
		Disk: "s3", Path: "uploads/a.txt", Hash: "h", Size: 1, MIME: "text/plain", Ext: "txt", CreatedAt: fixedNow,
	}, []byte("a"))

	res, err := svc.BatchDelete(testCtx(), []int64{rec.ID, rec.ID}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 {
		t.Fatalf("Deleted = %+v, want one (de-duplicated)", res.Deleted)
	}
}
