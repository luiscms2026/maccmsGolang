package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/inbox"
)

func ctx() context.Context { return context.Background() }

func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }

// stubAuthorizer is a deterministic Authorizer: it grants the permissions in
// allowed and denies everything else, recording every Assert call so tests can
// assert ordering (permission before store) and that exactly the expected
// permission point was consulted.
type stubAuthorizer struct {
	allowed map[Permission]bool
	calls   []Permission
}

func newStubAuthorizer(allowed ...Permission) *stubAuthorizer {
	a := &stubAuthorizer{allowed: make(map[Permission]bool, len(allowed))}
	for _, p := range allowed {
		a.allowed[p] = true
	}
	return a
}

func (a *stubAuthorizer) Assert(_ context.Context, perm Permission) error {
	a.calls = append(a.calls, perm)
	if a.allowed[perm] {
		return nil
	}
	return ErrForbidden
}

// spyStore wraps a MemoryStore and counts every persistence call, so tests can
// assert that a denied request never reaches the store (the "permission before
// sensitive read/write" invariant) and pin the exact side effects of a granted
// request.
type spyStore struct {
	*MemoryStore
	listCountCalls       int
	listItemsCalls       int
	findCalls            int
	findByIDsCalls       int
	deleteCalls          int
	deleteByIDsCalls     int
	deleteAllBCCalls     int
	deleteReadsCalls     int
	deleteReadsManyCalls int
	deleteAllReadsCalls  int
	setReadCalls         int
}

func newSpyStore(notifies ...Notify) *spyStore {
	return &spyStore{MemoryStore: NewMemoryStore(notifies...)}
}

func (s *spyStore) touches() int {
	return s.listCountCalls + s.listItemsCalls + s.findCalls + s.findByIDsCalls +
		s.deleteCalls + s.deleteByIDsCalls + s.deleteAllBCCalls + s.deleteReadsCalls +
		s.deleteReadsManyCalls + s.deleteAllReadsCalls + s.setReadCalls
}

func (s *spyStore) ListCount(c context.Context, f Filter) (int, error) {
	s.listCountCalls++
	return s.MemoryStore.ListCount(c, f)
}

func (s *spyStore) ListItems(c context.Context, f Filter, o, l int) ([]Notify, error) {
	s.listItemsCalls++
	return s.MemoryStore.ListItems(c, f, o, l)
}

func (s *spyStore) Find(c context.Context, id int64) (Notify, bool, error) {
	s.findCalls++
	return s.MemoryStore.Find(c, id)
}

func (s *spyStore) FindByIDs(c context.Context, ids []int64) ([]Notify, error) {
	s.findByIDsCalls++
	return s.MemoryStore.FindByIDs(c, ids)
}

func (s *spyStore) Delete(c context.Context, id int64) (int64, error) {
	s.deleteCalls++
	return s.MemoryStore.Delete(c, id)
}

func (s *spyStore) DeleteByIDs(c context.Context, ids []int64) (int64, error) {
	s.deleteByIDsCalls++
	return s.MemoryStore.DeleteByIDs(c, ids)
}

func (s *spyStore) DeleteAllBroadcasts(c context.Context) (int64, error) {
	s.deleteAllBCCalls++
	return s.MemoryStore.DeleteAllBroadcasts(c)
}

func (s *spyStore) DeleteReadsByNotify(c context.Context, notifyID int64) error {
	s.deleteReadsCalls++
	return s.MemoryStore.DeleteReadsByNotify(c, notifyID)
}

func (s *spyStore) DeleteReadsByNotifies(c context.Context, notifyIDs []int64) error {
	s.deleteReadsManyCalls++
	return s.MemoryStore.DeleteReadsByNotifies(c, notifyIDs)
}

func (s *spyStore) DeleteAllReads(c context.Context) error {
	s.deleteAllReadsCalls++
	return s.MemoryStore.DeleteAllReads(c)
}

func (s *spyStore) SetRead(c context.Context, id int64, read bool) error {
	s.setReadCalls++
	return s.MemoryStore.SetRead(c, id, read)
}

func newService(store Store, cache Cache, a Authorizer) *Service {
	return New(store, cache, a)
}

func TestCodeAndHTTPStatus(t *testing.T) {
	if Code(ErrForbidden) != "forbidden" || HTTPStatus(ErrForbidden) != 403 {
		t.Fatalf("ErrForbidden mapping = %q/%d, want forbidden/403", Code(ErrForbidden), HTTPStatus(ErrForbidden))
	}
	if Code(ErrNotFound) != "not_found" || HTTPStatus(ErrNotFound) != 404 {
		t.Fatalf("ErrNotFound mapping = %q/%d, want not_found/404", Code(ErrNotFound), HTTPStatus(ErrNotFound))
	}
	if Code(nil) != "" || HTTPStatus(nil) != 0 {
		t.Fatalf("nil error must map to empty code / 0 status")
	}
	if Code(errors.New("boom")) != "" || HTTPStatus(errors.New("boom")) != 0 {
		t.Fatalf("unknown error must map to empty code / 0 status")
	}
}

// --- AdminList：权限 notify.read 在读取前校验 ---

func TestAdminListRequiresNotifyRead(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "t"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer()) // no notify.read

	_, err := svc.AdminList(ctx(), AdminListQuery{Page: 1, PerPage: 20})
	if !errors.Is(err, ErrForbidden) || Code(err) != "forbidden" || HTTPStatus(err) != 403 {
		t.Fatalf("AdminList denied = %v code %q status %d, want forbidden/403", err, Code(err), HTTPStatus(err))
	}
	if store.touches() != 0 {
		t.Fatalf("denied AdminList reached the store (%d calls), want 0", store.touches())
	}
}

func TestAdminListNilAuthorizerDenies(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "t"})
	svc := newService(store, NewMemoryCache(), nil)

	if _, err := svc.AdminList(ctx(), AdminListQuery{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminList(nil authorizer) = %v, want ErrForbidden", err)
	}
	if store.touches() != 0 {
		t.Fatalf("nil authorizer must read nothing")
	}
}

// --- AdminList 语义：分页 + type 筛选 + 排序 ---

func TestAdminListOrdersCreatedAtDescIDDesc(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "oldest", CreatedAt: "2026-12-15 10:00:00"},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "same-time-low-id", CreatedAt: "2026-12-15 11:00:00"},
		Notify{ID: 3, UserID: 0, Type: "system.broadcast", Title: "same-time-high-id", CreatedAt: "2026-12-15 11:00:00"},
	)
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyRead))

	res, err := svc.AdminList(ctx(), AdminListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 3 || res.Page != 1 || res.PerPage != 20 {
		t.Fatalf("envelope = total %d page %d perPage %d, want 3/1/20", res.Total, res.Page, res.PerPage)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(res.Items))
	}
	// Same created_at (11:00) → id DESC tie-break: id 3 then id 2, then id 1.
	for i, wantID := range []int64{3, 2, 1} {
		if res.Items[i].ID != wantID {
			t.Fatalf("items[%d].ID = %d, want %d", i, res.Items[i].ID, wantID)
		}
	}
	if res.Items[0].IsBroadcast != true || res.Items[0].UserID != 0 {
		t.Fatalf("broadcast view wrong: %+v", res.Items[0])
	}
}

func TestAdminListPagination(t *testing.T) {
	seed := make([]Notify, 0, 5)
	for i := 1; i <= 5; i++ {
		seed = append(seed, Notify{ID: int64(i), UserID: 0, Type: "system.broadcast", Title: "t", CreatedAt: "2026-12-15 12:00:00"})
	}
	store := newSpyStore(seed...)
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyRead))

	res, err := svc.AdminList(ctx(), AdminListQuery{Page: 2, PerPage: 2}) // ids 3,2
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 5 || res.Page != 2 || res.PerPage != 2 {
		t.Fatalf("envelope = total %d page %d perPage %d, want 5/2/2", res.Total, res.Page, res.PerPage)
	}
	if len(res.Items) != 2 || res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("page 2 items = %+v, want ids [3 2]", res.Items)
	}
}

func TestAdminListNormalizesDefaults(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "t"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyRead))

	res, err := svc.AdminList(ctx(), AdminListQuery{Page: 0, PerPage: 0}) // -> 1 / 20
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Page != 1 || res.PerPage != DefaultPerPage {
		t.Fatalf("normalized page/perPage = %d/%d, want 1/%d", res.Page, res.PerPage, DefaultPerPage)
	}

	res, err = svc.AdminList(ctx(), AdminListQuery{Page: 1, PerPage: 999}) // -> capped 100
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.PerPage != MaxPerPage {
		t.Fatalf("capped perPage = %d, want %d", res.PerPage, MaxPerPage)
	}
}

func TestAdminListFiltersByType(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告"},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "活动"},
		Notify{ID: 3, UserID: 7, Type: "comment.reply", Title: "回复"},
	)
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyRead))

	res, err := svc.AdminList(ctx(), AdminListQuery{Type: "system.activity"})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 2 {
		t.Fatalf("type filter = total %d items %+v, want only id 2", res.Total, res.Items)
	}

	// 未登记的原始 type 也按原值精确匹配（v11 legacy fallback）。
	res, err = svc.AdminList(ctx(), AdminListQuery{Type: "comment.reply"})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 1 || res.Items[0].ID != 3 {
		t.Fatalf("comment.reply filter = %+v, want only id 3", res.Items)
	}

	// 不存在的 type → 空结果（不是错误）。
	res, err = svc.AdminList(ctx(), AdminListQuery{Type: "no.such.type"})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 0 || len(res.Items) != 0 {
		t.Fatalf("unknown type = total %d items %d, want 0/0", res.Total, len(res.Items))
	}
}

func TestAdminListFiltersByUserIDIsReadKeyword(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "系统公告", IsRead: true},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "活动通知", IsRead: false},
		Notify{ID: 3, UserID: 7, Type: "comment.reply", Title: "你有新回复", IsRead: false},
	)
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyRead))

	// user_id=0 只筛广播。
	res, err := svc.AdminList(ctx(), AdminListQuery{UserID: int64Ptr(0)})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("user_id=0 filter = total %d, want 2 broadcasts", res.Total)
	}

	// is_read 筛选。
	res, err = svc.AdminList(ctx(), AdminListQuery{IsRead: boolPtr(false)})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 2 || res.Items[0].ID != 3 || res.Items[1].ID != 2 {
		t.Fatalf("is_read=false filter = %+v, want ids [3 2]", res.Items)
	}

	// keyword 标题模糊。
	res, err = svc.AdminList(ctx(), AdminListQuery{Keyword: "公告"})
	if err != nil {
		t.Fatalf("AdminList = %v", err)
	}
	if res.Total != 1 || res.Items[0].ID != 1 {
		t.Fatalf("keyword filter = %+v, want only id 1", res.Items)
	}
}

// --- AdminDelete：物理删广播级联 notify_read（V34463） ---

func TestAdminDeleteRequiresNotifyDelete(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "t"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer()) // no notify.delete

	if _, err := svc.AdminDelete(ctx(), 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminDelete denied = %v, want ErrForbidden", err)
	}
	if store.touches() != 0 {
		t.Fatalf("denied AdminDelete reached the store (%d calls), want 0", store.touches())
	}
}

func TestAdminDeleteBroadcastCascadesReads(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告"},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "活动"},
	)
	store.AddRead(7, 1, "2026-12-15 12:00:00")
	store.AddRead(8, 1, "2026-12-15 12:00:00")
	store.AddRead(8, 2, "2026-12-15 12:00:00") // 另一广播的已读，不该被删
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminDelete(ctx(), 1)
	if err != nil {
		t.Fatalf("AdminDelete = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}

	notifies, reads := store.Snapshot()
	if len(notifies) != 1 || notifies[0].ID != 2 {
		t.Fatalf("notify rows after delete = %+v, want only id 2", notifies)
	}
	if len(reads) != 1 || reads[0].NotifyID != 2 || reads[0].UserID != 8 {
		t.Fatalf("notify_read rows after cascade = %+v, want only (8,2)", reads)
	}
	// 广播删除不主动失效全站缓存（v11 已知限制）。
	if got := cache.Deleted(); len(got) != 0 {
		t.Fatalf("broadcast delete invalidated cache %v, want none", got)
	}
}

func TestAdminDeleteTargetedInvalidatesCache(t *testing.T) {
	store := newSpyStore(Notify{ID: 5, UserID: 7, Type: "comment.reply", Title: "回复"})
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminDelete(ctx(), 5)
	if err != nil {
		t.Fatalf("AdminDelete = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if notifies, reads := store.Snapshot(); len(notifies) != 0 || len(reads) != 0 {
		t.Fatalf("notify/read rows = %d/%d, want 0/0", len(notifies), len(reads))
	}
	got := cache.Deleted()
	want := inbox.UnreadCacheKey(7)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("targeted delete cache invalidation = %v, want [%s]", got, want)
	}
}

func TestAdminDeleteMissingReturnsZero(t *testing.T) {
	store := newSpyStore()
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminDelete(ctx(), 999)
	if err != nil {
		t.Fatalf("AdminDelete(missing) = %v, want nil", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0", deleted)
	}
}

// --- AdminSetRead：全站 is_read 置位（V34417） ---

func TestAdminSetReadRequiresNotifyUpdate(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "t"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer()) // no notify.update

	if _, err := svc.AdminSetRead(ctx(), 1, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminSetRead denied = %v, want ErrForbidden", err)
	}
	if store.touches() != 0 {
		t.Fatalf("denied AdminSetRead reached the store (%d calls), want 0", store.touches())
	}
}

func TestAdminSetReadBroadcastSetsWholeSiteNoCacheInvalidation(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告", IsRead: false})
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyUpdate))

	v, err := svc.AdminSetRead(ctx(), 1, true)
	if err != nil {
		t.Fatalf("AdminSetRead = %v", err)
	}
	if !v.IsRead || !v.IsBroadcast || v.UserID != 0 {
		t.Fatalf("view = %+v, want is_read=true is_broadcast=true user_id=0", v)
	}
	notifies, _ := store.Snapshot()
	if len(notifies) != 1 || !notifies[0].IsRead {
		t.Fatalf("stored row = %+v, want is_read=true", notifies)
	}
	// 广播设为全站已读不主动失效全站缓存（v11 已知限制）。
	if got := cache.Deleted(); len(got) != 0 {
		t.Fatalf("broadcast setRead invalidated cache %v, want none", got)
	}
}

func TestAdminSetReadTargetedInvalidatesCache(t *testing.T) {
	store := newSpyStore(Notify{ID: 5, UserID: 7, Type: "comment.reply", Title: "回复", IsRead: false})
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyUpdate))

	v, err := svc.AdminSetRead(ctx(), 5, true)
	if err != nil {
		t.Fatalf("AdminSetRead = %v", err)
	}
	if !v.IsRead || v.IsBroadcast {
		t.Fatalf("view = %+v, want is_read=true is_broadcast=false", v)
	}
	got := cache.Deleted()
	if len(got) != 1 || got[0] != inbox.UnreadCacheKey(7) {
		t.Fatalf("targeted setRead cache invalidation = %v, want [%s]", got, inbox.UnreadCacheKey(7))
	}
}

func TestAdminSetReadMissingNotFound(t *testing.T) {
	store := newSpyStore()
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyUpdate))

	_, err := svc.AdminSetRead(ctx(), 999, true)
	if !errors.Is(err, ErrNotFound) || Code(err) != "not_found" || HTTPStatus(err) != 404 {
		t.Fatalf("AdminSetRead(missing) = %v code %q status %d, want not_found/404", err, Code(err), HTTPStatus(err))
	}
}

func TestAdminSetReadUnsetReturnsView(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告", IsRead: true})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyUpdate))

	v, err := svc.AdminSetRead(ctx(), 1, false)
	if err != nil {
		t.Fatalf("AdminSetRead = %v", err)
	}
	if v.IsRead {
		t.Fatalf("view.is_read = true, want false (unset)")
	}
	notifies, _ := store.Snapshot()
	if notifies[0].IsRead {
		t.Fatalf("stored is_read = true, want false")
	}
}

// --- AdminBatchDelete：ids/all 整批（V34370） ---

func TestAdminBatchDeleteRequiresNotifyDelete(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "t"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer()) // no notify.delete

	if _, err := svc.AdminBatchDelete(ctx(), nil, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("AdminBatchDelete denied = %v, want ErrForbidden", err)
	}
	if store.touches() != 0 {
		t.Fatalf("denied AdminBatchDelete reached the store (%d calls), want 0", store.touches())
	}
}

func TestAdminBatchDeleteAllDeletesBroadcastsAndClearsReads(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告"},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "活动"},
		Notify{ID: 3, UserID: 7, Type: "comment.reply", Title: "定向", IsRead: false},
	)
	store.AddRead(7, 1, "2026-12-15 12:00:00")
	store.AddRead(8, 2, "2026-12-15 12:00:00")
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminBatchDelete(ctx(), nil, true)
	if err != nil {
		t.Fatalf("AdminBatchDelete(all) = %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2 (two broadcasts)", deleted)
	}
	notifies, reads := store.Snapshot()
	if len(notifies) != 1 || notifies[0].ID != 3 || notifies[0].UserID != 7 {
		t.Fatalf("notify rows after all = %+v, want only targeted id 3 kept", notifies)
	}
	if len(reads) != 0 {
		t.Fatalf("notify_read rows after all = %d, want 0 (orphan cleanup)", len(reads))
	}
	// all 只删广播，不失效全站缓存。
	if got := cache.Deleted(); len(got) != 0 {
		t.Fatalf("batch(all) invalidated cache %v, want none", got)
	}
}

func TestAdminBatchDeleteIDsCascadesAndInvalidates(t *testing.T) {
	store := newSpyStore(
		Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告"},
		Notify{ID: 2, UserID: 0, Type: "system.activity", Title: "活动"},
		Notify{ID: 3, UserID: 7, Type: "comment.reply", Title: "定向A"},
		Notify{ID: 4, UserID: 9, Type: "comment.reply", Title: "定向B"},
		Notify{ID: 5, UserID: 7, Type: "comment.reply", Title: "定向A2"},
	)
	store.AddRead(7, 1, "2026-12-15 12:00:00")
	store.AddRead(8, 2, "2026-12-15 12:00:00") // 广播 2 的已读，不被删（id 2 不在批内）
	cache := NewMemoryCache()
	svc := newService(store, cache, newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminBatchDelete(ctx(), []int64{1, 3, 4}, false)
	if err != nil {
		t.Fatalf("AdminBatchDelete(ids) = %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted = %d, want 3", deleted)
	}
	notifies, reads := store.Snapshot()
	if len(notifies) != 2 {
		t.Fatalf("notify rows after ids = %d, want 2 (ids 2 and 5 kept)", len(notifies))
	}
	ids := map[int64]bool{}
	for _, n := range notifies {
		ids[n.ID] = true
	}
	if !ids[2] || !ids[5] {
		t.Fatalf("kept rows = %v, want ids 2 and 5", notifies)
	}
	// 广播 1 的 notify_read 被级联删，广播 2 的保留。
	if len(reads) != 1 || reads[0].NotifyID != 2 || reads[0].UserID != 8 {
		t.Fatalf("notify_read after ids = %+v, want only (8,2) kept", reads)
	}
	// 定向 3(uid7)/4(uid9) 的缓存精确失效（uid7 虽有两行但只失效一次）。
	got := cache.Deleted()
	if len(got) != 2 {
		t.Fatalf("cache invalidation count = %d (%v), want 2 keys (uid 7, uid 9)", len(got), got)
	}
}

func TestAdminBatchDeleteIDsMissingRows(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Type: "system.broadcast", Title: "公告"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminBatchDelete(ctx(), []int64{1, 999}, false)
	if err != nil {
		t.Fatalf("AdminBatchDelete = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (999 missing)", deleted)
	}
}

func TestAdminBatchDeleteEmptyIDs(t *testing.T) {
	store := newSpyStore(Notify{ID: 1, UserID: 0, Title: "公告"})
	svc := newService(store, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete))

	deleted, err := svc.AdminBatchDelete(ctx(), nil, false)
	if err != nil {
		t.Fatalf("AdminBatchDelete(empty ids) = %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0", deleted)
	}
	if notifies, _ := store.Snapshot(); len(notifies) != 1 {
		t.Fatalf("empty ids deleted rows, want 1 kept")
	}
}

// --- 故障路径：store 错误必须上抛（映射 500），绝不吞错 ---

type failStore struct {
	*MemoryStore
	failListCount       error
	failListItems       error
	failFind            error
	failFindByIDs       error
	failDelete          error
	failDeleteByIDs     error
	failDeleteAllBC     error
	failDeleteReads     error
	failDeleteReadsMany error
	failDeleteAllReads  error
	failSetRead         error
}

func (f *failStore) ListCount(c context.Context, fl Filter) (int, error) {
	if f.failListCount != nil {
		return 0, f.failListCount
	}
	return f.MemoryStore.ListCount(c, fl)
}

func (f *failStore) ListItems(c context.Context, fl Filter, o, l int) ([]Notify, error) {
	if f.failListItems != nil {
		return nil, f.failListItems
	}
	return f.MemoryStore.ListItems(c, fl, o, l)
}

func (f *failStore) Find(c context.Context, id int64) (Notify, bool, error) {
	if f.failFind != nil {
		return Notify{}, false, f.failFind
	}
	return f.MemoryStore.Find(c, id)
}

func (f *failStore) FindByIDs(c context.Context, ids []int64) ([]Notify, error) {
	if f.failFindByIDs != nil {
		return nil, f.failFindByIDs
	}
	return f.MemoryStore.FindByIDs(c, ids)
}

func (f *failStore) Delete(c context.Context, id int64) (int64, error) {
	if f.failDelete != nil {
		return 0, f.failDelete
	}
	return f.MemoryStore.Delete(c, id)
}

func (f *failStore) DeleteByIDs(c context.Context, ids []int64) (int64, error) {
	if f.failDeleteByIDs != nil {
		return 0, f.failDeleteByIDs
	}
	return f.MemoryStore.DeleteByIDs(c, ids)
}

func (f *failStore) DeleteAllBroadcasts(c context.Context) (int64, error) {
	if f.failDeleteAllBC != nil {
		return 0, f.failDeleteAllBC
	}
	return f.MemoryStore.DeleteAllBroadcasts(c)
}

func (f *failStore) DeleteReadsByNotify(c context.Context, nid int64) error {
	if f.failDeleteReads != nil {
		return f.failDeleteReads
	}
	return f.MemoryStore.DeleteReadsByNotify(c, nid)
}

func (f *failStore) DeleteReadsByNotifies(c context.Context, nids []int64) error {
	if f.failDeleteReadsMany != nil {
		return f.failDeleteReadsMany
	}
	return f.MemoryStore.DeleteReadsByNotifies(c, nids)
}

func (f *failStore) DeleteAllReads(c context.Context) error {
	if f.failDeleteAllReads != nil {
		return f.failDeleteAllReads
	}
	return f.MemoryStore.DeleteAllReads(c)
}

func (f *failStore) SetRead(c context.Context, id int64, read bool) error {
	if f.failSetRead != nil {
		return f.failSetRead
	}
	return f.MemoryStore.SetRead(c, id, read)
}

func TestStoreErrorsPropagate(t *testing.T) {
	sentinel := errors.New("admin: synthetic store failure")

	t.Run("ListCount", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(), failListCount: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyRead)).AdminList(ctx(), AdminListQuery{}); !errors.Is(err, sentinel) {
			t.Fatalf("AdminList = %v, want sentinel", err)
		}
	})

	t.Run("ListItems", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1}), failListItems: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyRead)).AdminList(ctx(), AdminListQuery{}); !errors.Is(err, sentinel) {
			t.Fatalf("AdminList = %v, want sentinel", err)
		}
	})

	t.Run("FindDelete", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failFind: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminDelete(ctx(), 1); !errors.Is(err, sentinel) {
			t.Fatalf("AdminDelete = %v, want sentinel", err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failDelete: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminDelete(ctx(), 1); !errors.Is(err, sentinel) {
			t.Fatalf("AdminDelete = %v, want sentinel", err)
		}
	})

	t.Run("DeleteReadsByNotify", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failDeleteReads: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminDelete(ctx(), 1); !errors.Is(err, sentinel) {
			t.Fatalf("AdminDelete = %v, want sentinel", err)
		}
	})

	t.Run("SetRead", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failSetRead: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyUpdate)).AdminSetRead(ctx(), 1, true); !errors.Is(err, sentinel) {
			t.Fatalf("AdminSetRead = %v, want sentinel", err)
		}
	})

	t.Run("FindByIDs", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failFindByIDs: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminBatchDelete(ctx(), []int64{1}, false); !errors.Is(err, sentinel) {
			t.Fatalf("AdminBatchDelete = %v, want sentinel", err)
		}
	})

	t.Run("DeleteAllBroadcasts", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failDeleteAllBC: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminBatchDelete(ctx(), nil, true); !errors.Is(err, sentinel) {
			t.Fatalf("AdminBatchDelete = %v, want sentinel", err)
		}
	})

	t.Run("DeleteAllReads", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(Notify{ID: 1, UserID: 0}), failDeleteAllReads: sentinel}
		if _, err := newService(f, NewMemoryCache(), newStubAuthorizer(PermNotifyDelete)).AdminBatchDelete(ctx(), nil, true); !errors.Is(err, sentinel) {
			t.Fatalf("AdminBatchDelete = %v, want sentinel", err)
		}
	})
}

// --- nil cache 静默禁用缓存失效（v11 invalidateUnreadCache 忽略失败） ---

func TestNilCacheDisablesInvalidation(t *testing.T) {
	store := newSpyStore(Notify{ID: 5, UserID: 7, Type: "comment.reply", Title: "回复"})
	svc := newService(store, nil, newStubAuthorizer(PermNotifyDelete))

	if _, err := svc.AdminDelete(ctx(), 5); err != nil {
		t.Fatalf("AdminDelete with nil cache = %v, want nil", err)
	}
	if notifies, _ := store.Snapshot(); len(notifies) != 0 {
		t.Fatalf("row not deleted: %+v", notifies)
	}
}
