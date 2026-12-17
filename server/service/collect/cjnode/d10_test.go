package cjnode

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
)

// TestD10 is the D10 domain entry for this slice. G06 runs the three CJ
// acceptance assertions from docs/reference/domains/10-collect.md G06
// (CjNodeService/CjContentService):
//
//  1. a source_type=1 numbered node whose range exceeds MAX_LIST_PAGES is
//     rejected at save with a 422 (validation_failed / ErrListPagesOverLimit);
//  2. a URL whose md5 fingerprint is already in cj_history is not written to
//     cj_content a second time;
//  3. a batch publish containing a non-existent id publishes the other
//     pending-publish rows normally instead of failing the whole batch.
func TestD10(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("list_pages_over_limit_save_422", testG06ListPagesOverLimit)
		t.Run("md5_hit_no_duplicate_cj_content", testG06MD5Dedupe)
		t.Run("batch_publish_ignores_missing_id", testG06PublishSilentIgnore)
	})
}

func testG06ListPagesOverLimit(t *testing.T) {
	store := NewMemoryStore()
	svc := NewNodeService(store)
	ctx := context.Background()

	w := validWrite()
	w.SourceType = intPtr(int(cj.SourceTypeNumbered))
	w.PagesizeStart = intPtr(1)
	w.PagesizeEnd = intPtr(cj.MaxListPages + 1)
	w.ParNum = intPtr(1)

	_, err := svc.Create(ctx, w)
	if !errors.Is(err, ErrListPagesOverLimit) {
		t.Fatalf("Create(over limit) err = %v, want ErrListPagesOverLimit", err)
	}
	if Code(err) != CodeValidation {
		t.Fatalf("Create(over limit) code = %q, want %q (422)", Code(err), CodeValidation)
	}
	if _, total, _ := store.ListNode(ctx, 1, 20); total != 0 {
		t.Fatalf("over-limit create persisted %d row(s), want 0", total)
	}
}

func testG06MD5Dedupe(t *testing.T) {
	store := NewMemoryStore()
	svc := NewContentService(store, nil)
	ctx := context.Background()

	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	ok, err := svc.IngestURL(ctx, 1, "http://src.example/1.html", "one")
	if err != nil || !ok {
		t.Fatalf("IngestURL(first) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = svc.IngestURL(ctx, 1, "http://src.example/1.html", "one (dup)")
	if err != nil || ok {
		t.Fatalf("IngestURL(md5 hit) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, total, _ := store.ListContent(ctx, 1, nil, 1, 100); total != 1 {
		t.Fatalf("cj_content total = %d, want 1 (md5 hit duplicated the URL)", total)
	}
}

func testG06PublishSilentIgnore(t *testing.T) {
	store := NewMemoryStore()
	q := &recordingQueue{}
	svc := NewContentService(store, q)
	ctx := context.Background()

	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)
	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingPublish, URL: "http://a"})
	store.SeedContent(ContentRow{ID: 11, NodeID: 1, Status: StatusPendingPublish, URL: "http://b"})

	n, err := svc.StartPublish(ctx, 1, []int64{10, 11, 9999})
	if err != nil {
		t.Fatalf("StartPublish: %v", err)
	}
	if n != 2 {
		t.Fatalf("StartPublish = %d jobs, want 2 (non-existent id must be silently ignored)", n)
	}
}
