package taxonomy

import (
	"context"
	"errors"
	"testing"
)

// mustCreateDelete drives a real taxonomy Create through the MemoryStore and
// fails the test on error, returning the persisted row. It reuses Create for
// fixture setup (delete does not re-implement create).
func mustCreateDelete(t *testing.T, svc *Service, in TypeCreateInput) *Type {
	t.Helper()
	got, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(%+v): %v", in, err)
	}
	return got
}

// TestD03 is the delete-slice acceptance umbrella. G02 mirrors the spec
// (reference/domains/03-catalog.md G2): build category A with an art content →
// delete is rejected with type_has_content; move the content away and delete
// again → success, with the surviving child promoted to top-level (pid=0) and
// its content's derived parent (type_id_1) reset to 0. G06 (03-catalog.md line
// 106) covers the move-content replay idempotency and the concurrent
// delete-vs-create no-orphan invariant.
func TestD03(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("delete_type_has_content_then_move_and_promote_orphan", testDeleteG02)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("move_content_replay_moves_zero", testMoveContentReplayMovesZero)
		t.Run("concurrent_delete_vs_create_no_orphan", testConcurrentDeleteVsCreate)
	})
}

func testDeleteG02(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "文章分类A", En: "arta", Mid: 2})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "子分类B", En: "artb", Mid: 2, Pid: a.ID})

	// A 挂一条 art 内容 → 删除被拒 type_has_content。
	store.SeedContent("art", a.ID, 0)
	err := svc.Delete(ctx, []int32{a.ID})
	if !errors.Is(err, ErrTypeHasContent) {
		t.Fatalf("Delete(A with content) err = %v, want ErrTypeHasContent", err)
	}
	if code := Code(err); code != CodeTypeHasContent {
		t.Fatalf("code = %q, want %q", code, CodeTypeHasContent)
	}
	if got, _ := store.Find(ctx, a.ID); got == nil {
		t.Fatalf("rejected delete must leave A in place")
	}

	// 移内容（A 的内容移走）；B 带一条脏数据内容（type_id_1 指向别处），A 可删。
	store.RemoveContent("art", a.ID)
	store.SeedContent("art", b.ID, 65000)

	if err := svc.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete(A after moving content) err = %v, want nil", err)
	}
	if got, _ := store.Find(ctx, a.ID); got != nil {
		t.Fatalf("A must be gone after successful delete")
	}
	if got, _ := store.Find(ctx, b.ID); got == nil {
		t.Fatalf("surviving child B must still exist")
	}
	if pid, _ := store.Find(ctx, b.ID); pid.Pid != 0 {
		t.Fatalf("orphan B pid = %d, want 0", pid.Pid)
	}
	if typeID1, ok := store.ContentTypeID1("art", b.ID); !ok || typeID1 != 0 {
		t.Fatalf("orphan B content type_id_1 = (%d, %v), want (0, true)", typeID1, ok)
	}
}

// TestDeleteRejectsTypeWithContent covers the G02 negative branch alone: a type
// that directly holds content (type_id = id) reports type_has_content with no
// mutation.
func TestDeleteRejectsTypeWithContent(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	store.SeedContent("vod", a.ID, 0)

	err := svc.Delete(ctx(), []int32{a.ID})
	if !errors.Is(err, ErrTypeHasContent) {
		t.Fatalf("Delete err = %v, want ErrTypeHasContent", err)
	}
	if Code(err) != CodeTypeHasContent {
		t.Fatalf("code = %q, want %q", Code(err), CodeTypeHasContent)
	}
	if got, _ := store.Find(ctx(), a.ID); got == nil {
		t.Fatalf("rejected delete must leave the type in place")
	}
}

// TestDeleteRejectsChildContentBlockingParent mirrors the v11 E1 case: a child's
// content whose type_id_1 equals the parent blocks the parent's deletion (the
// child content's derived parent references the parent).
func TestDeleteRejectsChildContentBlockingParent(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})
	store.SeedContent("vod", b.ID, a.ID)

	err := svc.Delete(ctx(), []int32{a.ID})
	if !errors.Is(err, ErrTypeHasContent) {
		t.Fatalf("Delete(parent with content-bearing child) err = %v, want ErrTypeHasContent", err)
	}
	if got, _ := store.Find(ctx(), a.ID); got == nil {
		t.Fatalf("parent must survive rejected delete")
	}
	if got, _ := store.Find(ctx(), b.ID); got == nil {
		t.Fatalf("child must survive rejected delete")
	}
}

// TestDeletePromotesOrphanChildToTopLevel mirrors the v11 E3 case: deleting a
// content-free parent promotes its surviving child to top-level (pid=0).
func TestDeletePromotesOrphanChildToTopLevel(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})

	if err := svc.Delete(ctx(), []int32{a.ID}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, _ := store.Find(ctx(), a.ID); got != nil {
		t.Fatalf("A must be gone")
	}
	if got, _ := store.Find(ctx(), b.ID); got == nil || got.Pid != 0 {
		t.Fatalf("orphan B must survive with pid=0, got %+v", got)
	}
}

// TestDeleteParentAndChildSameBatch: deleting a parent and its child in one
// call removes both (no orphan promotion for the child because it is itself in
// the delete set).
func TestDeleteParentAndChildSameBatch(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})

	if err := svc.Delete(ctx(), []int32{a.ID, b.ID}); err != nil {
		t.Fatalf("Delete(parent+child): %v", err)
	}
	if got, _ := store.Find(ctx(), a.ID); got != nil {
		t.Fatalf("A must be gone")
	}
	if got, _ := store.Find(ctx(), b.ID); got != nil {
		t.Fatalf("B must be gone")
	}
}

// TestDeleteOrphanContentDerivedParentReset: a surviving child's own content
// (type_id = child, type_id_1 = dirty non-parent value) has its derived parent
// reset to 0 when the parent is deleted — v11 leaves no orphan pointing at a
// removed parent.
func TestDeleteOrphanContentDerivedParentReset(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "文章分类", En: "art", Mid: 2})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "子文章", En: "artchild", Mid: 2, Pid: a.ID})
	store.SeedContent("art", b.ID, 65000)

	if err := svc.Delete(ctx(), []int32{a.ID}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, _ := store.Find(ctx(), b.ID); got == nil || got.Pid != 0 {
		t.Fatalf("orphan B must survive with pid=0, got %+v", got)
	}
	if typeID1, ok := store.ContentTypeID1("art", b.ID); !ok || typeID1 != 0 {
		t.Fatalf("orphan content type_id_1 = (%d, %v), want (0, true)", typeID1, ok)
	}
}

// TestDeleteMidWithoutContentTable: a mid with no content table (3=topic) never
// blocks deletion and its orphans are still promoted.
func TestDeleteMidWithoutContentTable(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "专题", En: "topic", Mid: 3})
	b := mustCreateDelete(t, svc, TypeCreateInput{Name: "专题子类", En: "topicchild", Mid: 3, Pid: a.ID})

	if err := svc.Delete(ctx(), []int32{a.ID}); err != nil {
		t.Fatalf("Delete(topic): %v", err)
	}
	if got, _ := store.Find(ctx(), b.ID); got == nil || got.Pid != 0 {
		t.Fatalf("orphan topic child must survive with pid=0, got %+v", got)
	}
}

// TestDeleteMissingTypeReturnsNotFound mirrors the v11 not_found branch.
func TestDeleteMissingTypeReturnsNotFound(t *testing.T) {
	svc, _ := newSvc()
	err := svc.Delete(ctx(), []int32{999999})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

// TestDeleteEmptyIDsValidationFailed: an empty id list is validation_failed
// (TypeService::normalizeIds).
func TestDeleteEmptyIDsValidationFailed(t *testing.T) {
	svc, _ := newSvc()
	err := svc.Delete(ctx(), nil)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Delete(nil) err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

// TestDeleteNonPositiveIDValidationFailed: a non-positive id is
// validation_failed, matching v11's strict-positive normalization.
func TestDeleteNonPositiveIDValidationFailed(t *testing.T) {
	svc, _ := newSvc()
	for _, ids := range [][]int32{{0}, {-1}} {
		if err := svc.Delete(ctx(), ids); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Delete(%v) err = %v, want ErrValidationFailed", ids, err)
		}
	}
}

// TestDeleteDeduplicatesIDs: repeated ids collapse to one, so a duplicated id
// does not trip the count(rows) != count(ids) not_found guard.
func TestDeleteDeduplicatesIDs(t *testing.T) {
	svc, store := newSvc()
	a := mustCreateDelete(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})

	if err := svc.Delete(ctx(), []int32{a.ID, a.ID}); err != nil {
		t.Fatalf("Delete(dup) err = %v, want nil", err)
	}
	if got, _ := store.Find(ctx(), a.ID); got != nil {
		t.Fatalf("A must be gone after deduplicated delete")
	}
}

// storeWithoutDelete implements Store but deliberately omits Deleter, standing
// in for an adapter that has not wired the transaction/row-lock delete slice
// (待联调).
type storeWithoutDelete struct{ Store }

// TestDeleteUnsupportedStore: Service.Delete over a Store that lacks Deleter
// reports ErrDeleteUnsupported instead of fabricating behavior.
func TestDeleteUnsupportedStore(t *testing.T) {
	svc := New(storeWithoutDelete{NewMemoryStore()}, nil)
	err := svc.Delete(ctx(), []int32{1})
	if !errors.Is(err, ErrDeleteUnsupported) {
		t.Fatalf("Delete err = %v, want ErrDeleteUnsupported", err)
	}
}
