package taxonomy

import (
	"context"
	"errors"
	"testing"
)

// mustCreate drives a real taxonomy Create through the MemoryStore and fails the
// test on error, returning the persisted row.
func mustCreate(t *testing.T, svc *Service, in TypeCreateInput) *Type {
	t.Helper()
	got, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create(%+v): %v", in, err)
	}
	return got
}

// contentRowsFor returns a snapshot of the content rows in table whose type_id
// equals typeID (same-package test helper reading the store internals).
func contentRowsFor(store *MemoryStore, table string, typeID int32) []contentRow {
	store.mu.RLock()
	defer store.mu.RUnlock()
	var out []contentRow
	for _, c := range store.content {
		if c.table == table && c.typeID == typeID {
			out = append(out, c)
		}
	}
	return out
}

// allTypes returns a snapshot of every type row (same-package test helper).
func allTypes(store *MemoryStore) []*Type {
	store.mu.RLock()
	defer store.mu.RUnlock()
	out := make([]*Type, 0, len(store.byID))
	for _, t := range store.byID {
		out = append(out, t)
	}
	return out
}

// gatedCreateStore wraps MemoryStore and blocks Create before the underlying
// locked parent re-check, so a test can deterministically interleave a Delete
// between the service's unlocked parent validation and the store's locked
// re-check (the check-then-insert window the re-check closes).
type gatedCreateStore struct {
	*MemoryStore
	gate    <-chan struct{}
	arrived chan struct{}
}

func (g *gatedCreateStore) Create(ctx context.Context, t *Type) (*Type, error) {
	close(g.arrived)
	<-g.gate
	return g.MemoryStore.Create(ctx, t)
}

// testMoveContentReplayMovesZero is the G06 move-content idempotency acceptance:
// one moveContent request transfers the source's content, and replaying the
// same request a second time returns moved=0 (no row still points at the
// sources after the first call).
func testMoveContentReplayMovesZero(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	src := mustCreate(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	store.SeedContent("vod", src.ID, 0)
	store.SeedContent("vod", src.ID, 0)
	store.SeedContent("vod", src.ID, 0)

	moved, err := svc.MoveContent(ctx, []int32{src.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != 3 {
		t.Fatalf("moved = %d, want 3", moved)
	}
	if rows := contentRowsFor(store, "vod", tgt.ID); len(rows) != 3 {
		t.Fatalf("content under target = %d, want 3", len(rows))
	}
	if rows := contentRowsFor(store, "vod", src.ID); len(rows) != 0 {
		t.Fatalf("content under source = %d, want 0", len(rows))
	}

	// 重放 → moved=0（幂等）。
	replay, err := svc.MoveContent(ctx, []int32{src.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("replay MoveContent: %v", err)
	}
	if replay != 0 {
		t.Fatalf("replay moved = %d, want 0", replay)
	}
}

// testConcurrentDeleteVsCreate is the G06 concurrent no-orphan acceptance:
// deleting a category races with creating a child under it. The create's parent
// check is re-run under the store's write lock (the in-memory analogue of the
// row lock the GORM adapter owns), so when the delete wins the lock the create
// observes the parent is gone and is rejected (type_parent_invalid → 422), and
// no child is left pointing at the removed parent (no orphan).
func testConcurrentDeleteVsCreate(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	a := mustCreate(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})

	gate := make(chan struct{})
	arrived := make(chan struct{})
	gated := &gatedCreateStore{MemoryStore: store, gate: gate, arrived: arrived}
	svc2 := New(gated, func(name string, maxLen int) string {
		return Pinyin(name, testTable(), maxLen)
	})

	var createErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, createErr = svc2.Create(ctx, TypeCreateInput{Name: "动作", En: "action", Mid: 1, Pid: a.ID})
	}()

	// 等 create 通过未加锁的父级校验、停在加锁复检之前；此时 A 仍存在。
	<-arrived

	// delete 确定性赢下锁并删除 A。
	if err := svc.Delete(ctx, []int32{a.ID}); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// 释放 create → 加锁复检发现父分类已删 → ErrParentInvalid。
	close(gate)
	<-done

	// 仅一方成功：delete 成功，create 被拒（422 type_parent_invalid）。
	if !errors.Is(createErr, ErrParentInvalid) {
		t.Fatalf("Create err = %v, want ErrParentInvalid (delete won the lock, create must lose)", createErr)
	}
	if Code(createErr) != CodeTypeParentInvalid {
		t.Fatalf("create code = %q, want %q", Code(createErr), CodeTypeParentInvalid)
	}
	if got, _ := store.Find(ctx, a.ID); got != nil {
		t.Fatalf("A must be gone after delete")
	}
	// 无孤儿：没有任何分类的 pid 指向已删的 A。
	for _, row := range allTypes(store) {
		if row.Pid == a.ID {
			t.Fatalf("orphan row %d still has pid=%d pointing at deleted A", row.ID, a.ID)
		}
	}
}

// TestMoveContentPropagatesTargetPid verifies the moved content's derived
// parent is set to the target's pid (v11 `type_id_1 = 目标的 pid`).
func TestMoveContentPropagatesTargetPid(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	parent := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "动作", En: "dongzuo", Mid: 1, Pid: parent.ID})
	src := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	store.SeedContent("vod", src.ID, 0)

	moved, err := svc.MoveContent(ctx, []int32{src.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}
	rows := contentRowsFor(store, "vod", tgt.ID)
	if len(rows) != 1 || rows[0].typeID != tgt.ID || rows[0].typeID1 != parent.ID {
		t.Fatalf("moved content = %+v, want typeID=%d typeID1=%d", rows, tgt.ID, parent.ID)
	}
}

// TestMoveContentMatchesDerivedParent verifies content matched via type_id_1
// (the derived parent) is also moved, per v11's `type_id IN ids OR type_id_1 IN
// ids` scope.
func TestMoveContentMatchesDerivedParent(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	src := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	// 内容挂在子分类 999 下，type_id_1 指向源分类（派生父级命中）。
	store.SeedContent("vod", 999, src.ID)

	moved, err := svc.MoveContent(ctx, []int32{src.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}
	rows := contentRowsFor(store, "vod", tgt.ID)
	if len(rows) != 1 || rows[0].typeID != tgt.ID || rows[0].typeID1 != tgt.Pid {
		t.Fatalf("moved content = %+v, want typeID=%d typeID1=%d", rows, tgt.ID, tgt.Pid)
	}
}

// TestMoveContentMultipleSources verifies a single request moves content from
// every source id in one go.
func TestMoveContentMultipleSources(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	a := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	b := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "动漫", En: "dongman", Mid: 1})
	store.SeedContent("vod", a.ID, 0)
	store.SeedContent("vod", b.ID, 0)
	store.SeedContent("vod", b.ID, 0)

	moved, err := svc.MoveContent(ctx, []int32{a.ID, b.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != 3 {
		t.Fatalf("moved = %d, want 3", moved)
	}
	if rows := contentRowsFor(store, "vod", tgt.ID); len(rows) != 3 {
		t.Fatalf("content under target = %d, want 3", len(rows))
	}
}

// TestMoveContentNoLimit verifies there is no row-count cap: a bulk of rows
// moves in a single request (v11 无条数上限).
func TestMoveContentNoLimit(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	a := mustCreate(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	const n = 2000
	for i := 0; i < n; i++ {
		store.SeedContent("vod", a.ID, 0)
	}

	moved, err := svc.MoveContent(ctx, []int32{a.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != n {
		t.Fatalf("moved = %d, want %d", moved, n)
	}
	if rows := contentRowsFor(store, "vod", tgt.ID); len(rows) != n {
		t.Fatalf("content under target = %d, want %d", len(rows), n)
	}
}

// TestMoveContentDoesNotTouchOtherTables verifies only the content table mapped
// by the category's mid is rewritten (mid=1 → vod only).
func TestMoveContentDoesNotTouchOtherTables(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()

	a := mustCreate(t, svc, TypeCreateInput{Name: "影片分类", En: "movie", Mid: 1})
	b := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	store.SeedContent("vod", a.ID, 0)
	store.SeedContent("art", a.ID, 0) // 别的表，不该被动

	moved, err := svc.MoveContent(ctx, []int32{a.ID}, b.ID)
	if err != nil {
		t.Fatalf("MoveContent: %v", err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1 (only vod)", moved)
	}
	if rows := contentRowsFor(store, "vod", b.ID); len(rows) != 1 {
		t.Fatalf("vod content under target = %d, want 1", len(rows))
	}
	if rows := contentRowsFor(store, "art", a.ID); len(rows) != 1 {
		t.Fatalf("art content under source = %d, want 1 (untouched)", len(rows))
	}
}

// TestMoveContentTargetInSourcesRejected: the target must not be among the
// source ids (v11 `in_array($target, $ids)` → 422).
func TestMoveContentTargetInSourcesRejected(t *testing.T) {
	svc, _ := newSvc()
	a := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	b := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})

	_, err := svc.MoveContent(ctx(), []int32{a.ID, b.ID}, b.ID)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("MoveContent err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

// TestMoveContentTargetMissingNotFound: a missing target is not_found.
func TestMoveContentTargetMissingNotFound(t *testing.T) {
	svc, _ := newSvc()
	a := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})

	_, err := svc.MoveContent(ctx(), []int32{a.ID}, 999999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("MoveContent err = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

// TestMoveContentSourceMissingNotFound: a missing source is not_found.
func TestMoveContentSourceMissingNotFound(t *testing.T) {
	svc, _ := newSvc()
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})

	_, err := svc.MoveContent(ctx(), []int32{999999}, tgt.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("MoveContent err = %v, want ErrNotFound", err)
	}
}

// TestMoveContentMissingSourceBeatsMidMismatch locks v11's ordering: the
// existence check (`count(sources) != count(ids)` → not_found) runs before the
// mid comparison, so a missing source wins over a mid mismatch.
func TestMoveContentMissingSourceBeatsMidMismatch(t *testing.T) {
	svc, _ := newSvc()
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	wrong := mustCreate(t, svc, TypeCreateInput{Name: "文章分类", En: "artcat", Mid: 2})

	// ids 里既有 mid 不匹配的源（mid=2），又有不存在的源（999999）。
	_, err := svc.MoveContent(ctx(), []int32{wrong.ID, 999999}, tgt.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("MoveContent err = %v, want ErrNotFound (missing source beats mid mismatch)", err)
	}
}

// TestMoveContentMidMismatchRejected: source and target mid must match.
func TestMoveContentMidMismatchRejected(t *testing.T) {
	svc, _ := newSvc()
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	art := mustCreate(t, svc, TypeCreateInput{Name: "文章分类", En: "artcat", Mid: 2})

	_, err := svc.MoveContent(ctx(), []int32{art.ID}, tgt.ID)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("MoveContent err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", Code(err), CodeValidationFailed)
	}
}

// TestMoveContentMidWithoutContentTableRejected: a mid with no content table
// (3=topic) is validation_failed.
func TestMoveContentMidWithoutContentTableRejected(t *testing.T) {
	svc, _ := newSvc()
	src := mustCreate(t, svc, TypeCreateInput{Name: "专题", En: "topic", Mid: 3})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "专题2", En: "topic2", Mid: 3})

	_, err := svc.MoveContent(ctx(), []int32{src.ID}, tgt.ID)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("MoveContent err = %v, want ErrValidationFailed (mid=3 has no content table)", err)
	}
}

// TestMoveContentEmptyIDsValidationFailed: an empty id list is
// validation_failed.
func TestMoveContentEmptyIDsValidationFailed(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.MoveContent(ctx(), nil, 1)
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("MoveContent(nil) err = %v, want ErrValidationFailed", err)
	}
}

// TestMoveContentNonPositiveIDValidationFailed: a non-positive id is
// validation_failed.
func TestMoveContentNonPositiveIDValidationFailed(t *testing.T) {
	svc, _ := newSvc()
	for _, ids := range [][]int32{{0}, {-1}} {
		if _, err := svc.MoveContent(ctx(), ids, 1); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("MoveContent(%v) err = %v, want ErrValidationFailed", ids, err)
		}
	}
}

// TestMoveContentDeduplicatesIDs: repeated ids collapse to one, so a duplicated
// source id does not double-count moved rows.
func TestMoveContentDeduplicatesIDs(t *testing.T) {
	svc, store := newSvc()
	ctx := ctx()
	a := mustCreate(t, svc, TypeCreateInput{Name: "电影", En: "dianying", Mid: 1})
	tgt := mustCreate(t, svc, TypeCreateInput{Name: "剧集", En: "juji", Mid: 1})
	store.SeedContent("vod", a.ID, 0)

	moved, err := svc.MoveContent(ctx, []int32{a.ID, a.ID}, tgt.ID)
	if err != nil {
		t.Fatalf("MoveContent(dup): %v", err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1 (deduplicated)", moved)
	}
}

// storeWithoutMove implements Store but deliberately omits Mover, standing in
// for an adapter that has not wired the transaction/row-lock move slice
// (待联调).
type storeWithoutMove struct{ Store }

// TestMoveContentUnsupportedStore: Service.MoveContent over a Store that lacks
// Mover reports ErrMoveUnsupported instead of fabricating behavior.
func TestMoveContentUnsupportedStore(t *testing.T) {
	base := NewMemoryStore(
		Type{ID: 1, Name: "电影", En: "dianying", Mid: 1},
		Type{ID: 2, Name: "剧集", En: "juji", Mid: 1},
	)
	svc := New(storeWithoutMove{base}, nil)
	_, err := svc.MoveContent(ctx(), []int32{1}, 2)
	if !errors.Is(err, ErrMoveUnsupported) {
		t.Fatalf("MoveContent err = %v, want ErrMoveUnsupported", err)
	}
}

// TestMemoryStoreCreateRechecksParent locks the store-level parent re-check:
// MemoryStore.Create re-validates the parent under the write lock (exists,
// still top-level, mid matches), closing the check-then-insert window the
// service's unlocked ValidateParent leaves open.
func TestMemoryStoreCreateRechecksParent(t *testing.T) {
	// 父分类存在且合法 → 成功。
	store := NewMemoryStore(Type{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	if _, err := store.Create(ctx(), &Type{Name: "动作", En: "action", Mid: 1, Pid: 1}); err != nil {
		t.Fatalf("Create under valid parent: %v", err)
	}

	// 父分类不存在 → 拒绝。
	if _, err := store.Create(ctx(), &Type{Name: "科幻", En: "kehuan", Mid: 1, Pid: 999}); !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("Create under missing parent err = %v, want ErrParentInvalid", err)
	}

	// 父分类本身是子级（三级嵌套）→ 拒绝。
	nested := NewMemoryStore(
		Type{ID: 2, Name: "子", En: "child", Mid: 1, Pid: 3},
		Type{ID: 3, Name: "顶", En: "top", Mid: 1, Pid: 0},
	)
	if _, err := nested.Create(ctx(), &Type{Name: "孙", En: "grand", Mid: 1, Pid: 2}); !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("Create under non-top parent err = %v, want ErrParentInvalid", err)
	}

	// 父分类 mid 不一致 → 拒绝。
	mismatch := NewMemoryStore(Type{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	if _, err := mismatch.Create(ctx(), &Type{Name: "文章", En: "art", Mid: 2, Pid: 1}); !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("Create with mid mismatch err = %v, want ErrParentInvalid", err)
	}
}
