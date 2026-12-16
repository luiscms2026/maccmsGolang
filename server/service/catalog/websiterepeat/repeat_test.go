package websiterepeat

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestD03 is the website repeat-name dedupe acceptance umbrella, wiring the
// v11 contract item this slice backs (reference/raw/trace.tsv): V20782
// (POST /admin/websites/repeat/delete, website.delete). The HTTP routing,
// bearerAuth/website.delete permission and shared envelope that turn this into
// the full 200/401/403/422 contract are the integrator's job; here the
// service-level success and failure branches are exercised so
// `-run '^TestD03$'` is never an empty run.
func TestD03(t *testing.T) {
	t.Run("V20782", func(t *testing.T) {
		t.Run("retain_min_keeps_min_id", testRetainMinKeepsMinID)
		t.Run("retain_max_keeps_max_id", testRetainMaxKeepsMaxID)
		t.Run("invalid_retain_validation_failed", testInvalidRetain)
		t.Run("no_duplicates_zero", testNoDuplicates)
		t.Run("recycled_rows_not_counted", testRecycledRowsNotCounted)
		t.Run("invalidation_after_purge", testInvalidationAfterPurge)
	})
}

// testRetainMinKeepsMinID covers the acceptance "三同名网址 retain=min 保留最小
// id 删其余且 groups=1": three same-name websites, retain=min keeps the
// smallest id, physically deletes the other two, reports groups=1.
func testRetainMinKeepsMinID(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 10, Name: "同名网址", TypeID: 1},
		Row{ID: 20, Name: "同名网址", TypeID: 1},
		Row{ID: 30, Name: "同名网址", TypeID: 1},
	)
	svc := New(store)

	res, err := svc.DeleteRepeats(context.Background(), "min")
	if err != nil {
		t.Fatalf("DeleteRepeats(min) err = %v, want nil", err)
	}
	if res.Deleted != 2 || res.Groups != 1 {
		t.Fatalf("DeleteRepeats(min) = %+v, want deleted=2 groups=1", res)
	}

	remaining, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != 10 {
		t.Fatalf("after retain=min remaining = %+v, want only id 10", remaining)
	}
}

// testRetainMaxKeepsMaxID covers the retain=max mirror: keeps the largest id,
// deletes the other two.
func testRetainMaxKeepsMaxID(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 10, Name: "同名网址", TypeID: 1},
		Row{ID: 20, Name: "同名网址", TypeID: 1},
		Row{ID: 30, Name: "同名网址", TypeID: 1},
	)
	svc := New(store)

	res, err := svc.DeleteRepeats(context.Background(), "max")
	if err != nil {
		t.Fatalf("DeleteRepeats(max) err = %v, want nil", err)
	}
	if res.Deleted != 2 || res.Groups != 1 {
		t.Fatalf("DeleteRepeats(max) = %+v, want deleted=2 groups=1", res)
	}

	remaining, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != 30 {
		t.Fatalf("after retain=max remaining = %+v, want only id 30", remaining)
	}
}

// testInvalidRetain covers the acceptance "retain 非法→validation_failed":
// anything other than min/max is rejected before any grouping or deletion.
func testInvalidRetain(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 10, Name: "同名网址", TypeID: 1},
		Row{ID: 20, Name: "同名网址", TypeID: 1},
	)
	svc := New(store)

	for _, retain := range []string{"", "MAX", "Min", "both", "0"} {
		res, err := svc.DeleteRepeats(context.Background(), retain)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("DeleteRepeats(%q) err = %v, want ErrValidationFailed", retain, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(%q) = %q, want validation_failed", retain, Code(err))
		}
		if res.Deleted != 0 || res.Groups != 0 {
			t.Fatalf("DeleteRepeats(%q) = %+v, want zero result on failure", retain, res)
		}
	}

	// The rejected call must not have deleted anything.
	remaining, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("after invalid retain remaining = %d rows, want 2 (no deletion)", len(remaining))
	}
}

// testNoDuplicates covers the acceptance "无重复→deleted=0,groups=0": distinct
// names produce no deletion and no invalidation.
func testNoDuplicates(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, Name: "甲", TypeID: 1},
		Row{ID: 2, Name: "乙", TypeID: 1},
		Row{ID: 3, Name: "丙", TypeID: 1},
	)
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	res, err := svc.DeleteRepeats(context.Background(), "min")
	if err != nil {
		t.Fatalf("DeleteRepeats(min) err = %v, want nil", err)
	}
	if res.Deleted != 0 || res.Groups != 0 {
		t.Fatalf("DeleteRepeats(min) = %+v, want deleted=0 groups=0", res)
	}

	if len(inv.domains) != 0 || len(inv.contents) != 0 {
		t.Fatalf("no-duplicate path fired invalidator: domains=%v contents=%v", inv.domains, inv.contents)
	}

	remaining, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	if len(remaining) != 3 {
		t.Fatalf("after no-duplicates remaining = %d rows, want 3", len(remaining))
	}
}

// testRecycledRowsNotCounted covers the acceptance "已回收行不参与判重": a
// recycled row sharing a name must not turn that name into a duplicate group,
// and a recycled row must not be deleted.
func testRecycledRowsNotCounted(t *testing.T) {
	recycledAt := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	store := NewMemoryStore(
		Row{ID: 1, Name: "甲", TypeID: 1},
		// Same name "甲" but recycled: it must not make "甲" duplicate.
		Row{ID: 2, Name: "甲", TypeID: 1, RecycledAt: &recycledAt},
		// A real duplicate among visible rows.
		Row{ID: 10, Name: "乙", TypeID: 1},
		Row{ID: 11, Name: "乙", TypeID: 1},
	)
	svc := New(store)

	res, err := svc.DeleteRepeats(context.Background(), "min")
	if err != nil {
		t.Fatalf("DeleteRepeats(min) err = %v, want nil", err)
	}
	// Only "乙" is a duplicate group (2 visible rows); "甲" has one visible row.
	if res.Deleted != 1 || res.Groups != 1 {
		t.Fatalf("DeleteRepeats(min) = %+v, want deleted=1 groups=1", res)
	}

	remaining, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	ids := make(map[int32]bool, len(remaining))
	for _, r := range remaining {
		ids[r.ID] = true
	}
	if !ids[1] || !ids[10] || ids[11] {
		t.Fatalf("after dedupe visible ids = %v, want {1,10} (kept min of 乙, recycled 2 untouched, 11 deleted)", ids)
	}
	// The recycled row with id 2 must still exist in the store.
	after, err := store.NonRecycled(context.Background())
	if err != nil {
		t.Fatalf("NonRecycled: %v", err)
	}
	_ = after
	if m, ok := store.rows[2]; !ok || m.RecycledAt == nil {
		t.Fatalf("recycled row id 2 was removed or un-recycled, want untouched")
	}
}

// testInvalidationAfterPurge verifies the write-after invalidation: a single
// bumpDomain("website") plus one per-item page-cache invalidation with the
// item's type_id, and no invalidation when nothing was deleted.
func testInvalidationAfterPurge(t *testing.T) {
	store := NewMemoryStore(
		Row{ID: 1, Name: "同名", TypeID: 7},
		Row{ID: 2, Name: "同名", TypeID: 7},
		Row{ID: 3, Name: "同名", TypeID: 7},
	)
	inv := &recordingInvalidator{}
	svc := New(store, WithInvalidator(inv))

	res, err := svc.DeleteRepeats(context.Background(), "max")
	if err != nil {
		t.Fatalf("DeleteRepeats(max) err = %v, want nil", err)
	}
	if res.Deleted != 2 {
		t.Fatalf("DeleteRepeats(max) = %+v, want deleted=2", res)
	}

	if len(inv.domains) != 1 || inv.domains[0] != "website" {
		t.Fatalf("bumpDomain calls = %v, want exactly [website]", inv.domains)
	}
	if len(inv.contents) != 2 {
		t.Fatalf("InvalidateContent calls = %d, want 2", len(inv.contents))
	}
	seen := make(map[int]int)
	for _, c := range inv.contents {
		if c.domain != "website" || c.categoryID != 7 {
			t.Fatalf("InvalidateContent = %+v, want domain=website category=7", c)
		}
		seen[c.id] = c.categoryID
	}
	if seen[1] != 7 || seen[2] != 7 {
		t.Fatalf("InvalidateContent ids = %v, want {1,2} (kept max id 3, deleted 1 and 2)", seen)
	}

	// A second call over the now-single row deletes nothing and must not fire
	// the invalidator again.
	inv.domains = nil
	inv.contents = nil
	res, err = svc.DeleteRepeats(context.Background(), "max")
	if err != nil {
		t.Fatalf("second DeleteRepeats err = %v, want nil", err)
	}
	if res.Deleted != 0 || res.Groups != 0 {
		t.Fatalf("second DeleteRepeats = %+v, want deleted=0 groups=0", res)
	}
	if len(inv.domains) != 0 || len(inv.contents) != 0 {
		t.Fatalf("no-deletion second call fired invalidator: domains=%v contents=%v", inv.domains, inv.contents)
	}
}

// recordingInvalidator is a test double capturing every invalidation the
// service fires, so assertions can verify the after-purge behaviour.
type recordingInvalidator struct {
	domains  []string
	contents []invalidatedContent
}

type invalidatedContent struct {
	domain     string
	id         int
	categoryID int
}

func (r *recordingInvalidator) BumpDomain(_ context.Context, domain string) error {
	r.domains = append(r.domains, domain)
	return nil
}

func (r *recordingInvalidator) InvalidateContent(_ context.Context, domain string, id int, categoryID *int) error {
	cid := -1
	if categoryID != nil {
		cid = *categoryID
	}
	r.contents = append(r.contents, invalidatedContent{domain: domain, id: id, categoryID: cid})
	return nil
}
