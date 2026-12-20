package themedisplaysyncannex

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

const testPrefix = "https://cdn.example.com"

// url builds a local disk URL for a path.
func url(path string) string { return testPrefix + "/" + path }

// testService builds a Service over cfg and store with the test disk prefix.
func testService(cfg map[string]any, store *MemoryStore) *Service {
	return New(ConfigFunc(func(context.Context) (map[string]any, error) { return cfg, nil }), store,
		WithDiskURL(func(string) string { return testPrefix }))
}

func TestReconcileClaimsReferencedRow(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/2026/a.jpg"})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/2026/a.jpg")}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 1 || res.Released != 0 {
		t.Fatalf("Reconcile = %+v, want Claimed=1 Released=0", res)
	}
	row, _ := store.Row(1)
	if row.MID != annex.MidThemeDisplay || row.RID != 0 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want (36, 0)", row.MID, row.RID)
	}
}

func TestReconcileSkipsMissingLedgerRow(t *testing.T) {
	store := NewMemoryStore()
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/2026/none.jpg")}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 0 || res.Released != 0 {
		t.Fatalf("Reconcile = %+v, want no-op (no ledger row)", res)
	}
}

func TestReconcileSkipsExternalURL(t *testing.T) {
	store := NewMemoryStore()
	cfg := map[string]any{"logo": map[string]any{"bpic": "https://external.example.com/x.jpg"}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 0 || res.Released != 0 || store.Count() != 0 {
		t.Fatalf("external URL must be a no-op: %+v (rows=%d)", res, store.Count())
	}
}

func TestReconcileDoesNotStealOtherDomainReference(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/2026/a.jpg", MID: annex.MidVod, RID: 5})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/2026/a.jpg")}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 0 {
		t.Fatalf("Claimed = %d, want 0 (must not steal another domain's reference)", res.Claimed)
	}
	row, _ := store.Row(1)
	if row.MID != annex.MidVod || row.RID != 5 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want unchanged (1, 5)", row.MID, row.RID)
	}
}

func TestReconcileReleasesStaleReference(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/old.jpg", MID: annex.MidThemeDisplay, RID: 0})
	cfg := map[string]any{"logo": map[string]any{"bpic": ""}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Released != 1 || res.Claimed != 0 {
		t.Fatalf("Reconcile = %+v, want Released=1 Claimed=0", res)
	}
	row, _ := store.Row(1)
	if row.MID != 0 || row.RID != 0 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want (0, 0)", row.MID, row.RID)
	}
}

func TestReconcileKeepsCurrentReference(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/2026/a.jpg", MID: annex.MidThemeDisplay, RID: 0})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/2026/a.jpg")}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 0 || res.Released != 0 {
		t.Fatalf("Reconcile = %+v, want no-op (already claimed, still referenced)", res)
	}
	row, _ := store.Row(1)
	if row.MID != annex.MidThemeDisplay || row.RID != 0 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want unchanged (36, 0)", row.MID, row.RID)
	}
}

func TestReconcileReleasesWrongDisk(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "oss", Path: "uploads/2026/a.jpg", MID: annex.MidThemeDisplay, RID: 0})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/2026/a.jpg")}}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	// The config still references the path, but the row lives on a different
	// disk: it cannot be claimed (lookup is on disk=s3) and must be released.
	if res.Released != 1 || res.Claimed != 0 {
		t.Fatalf("Reconcile = %+v, want Released=1 Claimed=0", res)
	}
	row, _ := store.Row(1)
	if row.MID != 0 || row.RID != 0 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want (0, 0)", row.MID, row.RID)
	}
}

func TestReconcileWildcardPaths(t *testing.T) {
	store := NewMemoryStore(
		annex.Record{ID: 1, Disk: "s3", Path: "uploads/t1.jpg"},
		annex.Record{ID: 2, Disk: "s3", Path: "uploads/t2.jpg"},
		annex.Record{ID: 3, Disk: "s3", Path: "uploads/a1.jpg"},
		annex.Record{ID: 4, Disk: "s3", Path: "uploads/a2.jpg"},
		annex.Record{ID: 5, Disk: "s3", Path: "uploads/h1.jpg"},
	)
	cfg := map[string]any{
		"type": map[string]any{
			"hom": []any{
				map[string]any{"icon_l": url("uploads/t1.jpg"), "icon_b": url("uploads/t2.jpg")},
			},
		},
		"ad_slots": map[string]any{
			"banner1": map[string]any{
				"ad_data": []any{
					map[string]any{"image": url("uploads/a1.jpg"), "image_mobile": url("uploads/a2.jpg")},
				},
			},
		},
		"homemenu": []any{
			map[string]any{"icon": url("uploads/h1.jpg")},
		},
	}

	res, err := testService(cfg, store).Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile err = %v, want nil", err)
	}
	if res.Claimed != 5 || res.Released != 0 {
		t.Fatalf("Reconcile = %+v, want Claimed=5 Released=0", res)
	}
	for _, id := range []int64{1, 2, 3, 4, 5} {
		row, _ := store.Row(id)
		if row.MID != annex.MidThemeDisplay {
			t.Fatalf("row %d mid = %d, want 36", id, row.MID)
		}
	}
}

func TestReconcileConfigErrorPropagates(t *testing.T) {
	want := errors.New("config read failed")
	svc := New(ConfigFunc(func(context.Context) (map[string]any, error) { return nil, want }), NewMemoryStore(),
		WithDiskURL(func(string) string { return testPrefix }))
	if _, err := svc.Reconcile(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Reconcile err = %v, want %v", err, want)
	}
}

func TestReconcileListErrorPropagates(t *testing.T) {
	store := NewMemoryStore()
	store.FailList(errors.New("list failed"))
	if _, err := testService(map[string]any{}, store).Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile err = nil, want non-nil (list failure)")
	}
}

func TestReconcileClaimErrorPropagates(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/a.jpg"})
	store.FailClaim(errors.New("claim failed"))
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/a.jpg")}}
	if _, err := testService(cfg, store).Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile err = nil, want non-nil (claim failure)")
	}
}

func TestReconcileReleaseErrorPropagates(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/old.jpg", MID: annex.MidThemeDisplay, RID: 0})
	store.FailRelease(errors.New("release failed"))
	if _, err := testService(map[string]any{}, store).Reconcile(context.Background()); err == nil {
		t.Fatal("Reconcile err = nil, want non-nil (release failure)")
	}
}

func TestReconcileMisWiringFailsClosed(t *testing.T) {
	if _, err := New(nil, NewMemoryStore(), WithDiskURL(func(string) string { return testPrefix })).Reconcile(context.Background()); !errors.Is(err, errMissingConfig) {
		t.Fatalf("nil config err = %v, want errMissingConfig", err)
	}
	if _, err := New(ConfigFunc(func(context.Context) (map[string]any, error) { return nil, nil }), nil, WithDiskURL(func(string) string { return testPrefix })).Reconcile(context.Background()); !errors.Is(err, errMissingStore) {
		t.Fatalf("nil store err = %v, want errMissingStore", err)
	}
}

// TestReconcileMissingDiskURLFailsClosed locks the review P1: without the disk
// public-prefix resolver the reconcile must fail closed, not drop every URL,
// release every existing theme-display reference and still report success.
func TestReconcileMissingDiskURLFailsClosed(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/a.jpg", MID: annex.MidThemeDisplay, RID: 0})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/a.jpg")}}
	svc := New(ConfigFunc(func(context.Context) (map[string]any, error) { return cfg, nil }), store)

	if _, err := svc.Reconcile(context.Background()); !errors.Is(err, errMissingDiskURL) {
		t.Fatalf("Reconcile err = %v, want errMissingDiskURL", err)
	}
	// The existing theme-display reference must be untouched by the failed pass.
	row, _ := store.Row(1)
	if row.MID != annex.MidThemeDisplay || row.RID != 0 {
		t.Fatalf("row ref = (mid=%d, rid=%d), want unchanged (36, 0)", row.MID, row.RID)
	}
}

// TestWithDiskURLNilFailsClosed: a nil resolver (explicitly injected) is the
// same fail-closed state — it must not panic and must not report success.
func TestWithDiskURLNilFailsClosed(t *testing.T) {
	svc := New(ConfigFunc(func(context.Context) (map[string]any, error) { return map[string]any{}, nil }), NewMemoryStore(),
		WithDiskURL(nil))
	if _, err := svc.Reconcile(context.Background()); !errors.Is(err, errMissingDiskURL) {
		t.Fatalf("Reconcile err = %v, want errMissingDiskURL", err)
	}
}

func TestReconcileTooManyImages(t *testing.T) {
	// 513 entries in one wildcard list -> errTooManyImages before any claim.
	homemenu := make([]any, 0, MaxReferences+1)
	for i := 0; i < MaxReferences+1; i++ {
		homemenu = append(homemenu, map[string]any{"icon": url(fmt.Sprintf("uploads/m%d.jpg", i))})
	}
	cfg := map[string]any{"homemenu": homemenu}
	if _, err := testService(cfg, NewMemoryStore()).Reconcile(context.Background()); !errors.Is(err, errTooManyImages) {
		t.Fatalf("Reconcile err = %v, want errTooManyImages", err)
	}
}

func TestReconcileTooManyReferences(t *testing.T) {
	// 260 type.hom entries, each contributing two distinct paths (icon_l/icon_b)
	// -> 520 deduped paths, but each wildcard walk stays under 512, so the
	// deduped-paths cap (errTooManyReferences) is the one that fires.
	hom := make([]any, 0, 260)
	for i := 0; i < 260; i++ {
		hom = append(hom, map[string]any{
			"icon_l": url(fmt.Sprintf("uploads/l%d.jpg", i)),
			"icon_b": url(fmt.Sprintf("uploads/b%d.jpg", i)),
		})
	}
	cfg := map[string]any{"type": map[string]any{"hom": hom}}
	if _, err := testService(cfg, NewMemoryStore()).Reconcile(context.Background()); !errors.Is(err, errTooManyReferences) {
		t.Fatalf("Reconcile err = %v, want errTooManyReferences", err)
	}
}

func TestReconcileTooManyLedger(t *testing.T) {
	rows := make([]annex.Record, 0, MaxReferences+1)
	for i := 0; i < MaxReferences+1; i++ {
		rows = append(rows, annex.Record{ID: int64(i + 1), Disk: "s3", Path: fmt.Sprintf("uploads/%d.jpg", i), MID: annex.MidThemeDisplay, RID: 0})
	}
	store := NewMemoryStore(rows...)
	if _, err := testService(map[string]any{}, store).Reconcile(context.Background()); !errors.Is(err, errTooManyLedger) {
		t.Fatalf("Reconcile err = %v, want errTooManyLedger", err)
	}
}
