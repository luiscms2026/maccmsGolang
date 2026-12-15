package inbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
)

// at returns a deterministic v11 datetime string offset from a fixed base, so
// created_at ordering is explicit in tests.
func at(sec int) string {
	return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC).Add(time.Duration(sec) * time.Second).Format(readstate.TimeLayout)
}

func broadcast(id int64, sec int) SeedRow {
	return SeedRow{ID: id, UserID: 0, Type: "announce", Title: "b", IsRead: false, CreatedAt: at(sec)}
}

func targeted(id, userID int64, sec int) SeedRow {
	return SeedRow{ID: id, UserID: userID, Type: "system", Title: "t", IsRead: false, CreatedAt: at(sec)}
}

// markBroadcastRead records a notify_read row directly on the store (the same
// write the readstate slice performs), without touching any cache.
func markBroadcastRead(t *testing.T, store *MemoryStore, userID, id int64) {
	t.Helper()
	if err := store.UpsertRead(context.Background(), userID, id, at(0)); err != nil {
		t.Fatalf("UpsertRead: %v", err)
	}
}

func ids(items []Item) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

// countingStore wraps MemoryStore and counts how many times the unread-count
// store primitives are invoked, to prove the cache actually short-circuits the
// compute (i.e. readstate.UnreadCount is not re-run on a hit).
type countingStore struct {
	*MemoryStore
	countCalls int
}

func (c *countingStore) CountTargetedUnread(ctx context.Context, userID int64) (int, error) {
	c.countCalls++
	return c.MemoryStore.CountTargetedUnread(ctx, userID)
}

func (c *countingStore) CountBroadcastUnread(ctx context.Context, userID int64) (int, error) {
	c.countCalls++
	return c.MemoryStore.CountBroadcastUnread(ctx, userID)
}

// failingListStore embeds MemoryStore and fails the timeline count, to pin the
// List error-propagation contract.
type failingListStore struct {
	*MemoryStore
	err error
}

func (f *failingListStore) TargetedCount(context.Context, int64, bool, []string) (int, error) {
	return 0, f.err
}

func TestListMergedTimelineOrder(t *testing.T) {
	store := NewMemoryStore(
		targeted(1, 7, 10),
		broadcast(2, 30),
		targeted(3, 7, 20),
		broadcast(4, 5),
	)
	svc := New(store, NewMemoryCache(), Config{})

	res, err := svc.List(context.Background(), 7, ListQuery{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 4 {
		t.Fatalf("Total = %d, want 4", res.Total)
	}
	want := []int64{2, 3, 1, 4} // created_at DESC, id DESC across both sources
	if got := ids(res.Items); !equalIDs(got, want) {
		t.Fatalf("merged order = %v, want %v", got, want)
	}
	for _, it := range res.Items {
		if it.IsBroadcast != (it.ID%2 == 0) {
			t.Fatalf("item %d IsBroadcast = %v, want %v", it.ID, it.IsBroadcast, it.ID%2 == 0)
		}
	}
}

func TestListUnreadOnly(t *testing.T) {
	store := NewMemoryStore(
		targeted(1, 7, 10), // unread targeted -> include
		targeted(2, 7, 20), // read targeted -> exclude
		broadcast(3, 30),   // unread broadcast -> include
		broadcast(4, 40),   // broadcast with member's notify_read -> exclude
		broadcast(5, 50),   // admin whole-site read -> exclude
		targeted(6, 8, 60), // someone else's targeted -> exclude
	)
	// Make id=2 (targeted) read, id=4 (broadcast) read by member 7, and id=5
	// whole-site read.
	if err := store.MarkTargetedRead(context.Background(), 7, 2); err != nil {
		t.Fatalf("MarkTargetedRead: %v", err)
	}
	markBroadcastRead(t, store, 7, 4)
	store.mu.Lock()
	n := store.notifies[5]
	n.IsRead = true
	store.notifies[5] = n
	store.mu.Unlock()

	svc := New(store, NewMemoryCache(), Config{})
	res, err := svc.List(context.Background(), 7, ListQuery{Page: 1, PerPage: 10, UnreadOnly: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("Total = %d, want 2 (targeted unread 1 + broadcast unread 3)", res.Total)
	}
	if got := ids(res.Items); !equalIDs(got, []int64{3, 1}) {
		t.Fatalf("unread items = %v, want [3 1]", got)
	}
}

// TestListUnreadOnlyPushdown reproduces the v11 独立审核 10A 返工 P1-1
// regression: 15 broadcasts, the recent 10 read and the earliest 5 unread.
// ?unread=1&per_page=10 must return the 5 unread broadcasts, not an empty page.
// This only holds because the unread filter is pushed down to the Store (SQL),
// never applied as a post-fetch skip over the page*perPage created_at window.
func TestListUnreadOnlyPushdown(t *testing.T) {
	rows := make([]SeedRow, 0, 15)
	for i := int64(1); i <= 15; i++ {
		rows = append(rows, broadcast(i, int(i)))
	}
	store := NewMemoryStore(rows...)
	// Recent 10 (ids 6..15) read, earliest 5 (ids 1..5) unread.
	for i := int64(6); i <= 15; i++ {
		markBroadcastRead(t, store, 7, i)
	}

	svc := New(store, NewMemoryCache(), Config{})
	res, err := svc.List(context.Background(), 7, ListQuery{Page: 1, PerPage: 10, UnreadOnly: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 5 {
		t.Fatalf("Total = %d, want 5", res.Total)
	}
	if got := ids(res.Items); !equalIDs(got, []int64{5, 4, 3, 2, 1}) {
		t.Fatalf("unread items = %v, want [5 4 3 2 1] (earliest 5, not empty)", got)
	}
}

func TestListPagination(t *testing.T) {
	rows := make([]SeedRow, 0, 10)
	for i := int64(1); i <= 5; i++ {
		rows = append(rows, broadcast(i, int(i)))
		rows = append(rows, targeted(10+i, 7, int(10+i)))
	}
	store := NewMemoryStore(rows...)
	svc := New(store, NewMemoryCache(), Config{})

	res, err := svc.List(context.Background(), 7, ListQuery{Page: 2, PerPage: 3})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 10 || res.Page != 2 || res.PerPage != 3 {
		t.Fatalf("meta = total %d page %d per_page %d, want 10/2/3", res.Total, res.Page, res.PerPage)
	}
	if len(res.Items) != 3 {
		t.Fatalf("page 2 items = %d, want 3", len(res.Items))
	}
	// Full merged order (created_at DESC, id DESC): targeted 15..11
	// (sec 15..11) then broadcast 5..1 (sec 5..1) =>
	// [15 14 13 12 11 5 4 3 2 1]. Page 2 (offset 3) is positions 3..5.
	want := []int64{12, 11, 5}
	if got := ids(res.Items); !equalIDs(got, want) {
		t.Fatalf("page 2 items = %v, want %v", got, want)
	}
}

func TestListNormalizesPerPage(t *testing.T) {
	store := NewMemoryStore(broadcast(1, 1), broadcast(2, 2))
	svc := New(store, NewMemoryCache(), Config{})

	if res, err := svc.List(context.Background(), 7, ListQuery{PerPage: 0}); err != nil || res.PerPage != DefaultPageSize {
		t.Fatalf("per_page 0 -> %d (%v), want default %d", res.PerPage, err, DefaultPageSize)
	}
	if res, err := svc.List(context.Background(), 7, ListQuery{PerPage: 1000}); err != nil || res.PerPage != MaxPageSize {
		t.Fatalf("per_page 1000 -> %d (%v), want cap %d", res.PerPage, err, MaxPageSize)
	}
}

func TestListTypeFilter(t *testing.T) {
	store := NewMemoryStore(
		SeedRow{ID: 1, UserID: 7, Type: "system", IsRead: false, CreatedAt: at(1)},
		SeedRow{ID: 2, UserID: 7, Type: "comment", IsRead: false, CreatedAt: at(2)},
		broadcast(3, 3), // type announce
	)
	svc := New(store, NewMemoryCache(), Config{})

	res, err := svc.List(context.Background(), 7, ListQuery{Type: "system"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("type=system -> total %d items %v, want 1/[1]", res.Total, ids(res.Items))
	}
}

func TestUnreadCountCachesAndMarkReadInvalidates(t *testing.T) {
	store := NewMemoryStore(targeted(1, 7, 1), broadcast(2, 2))
	count := &countingStore{MemoryStore: store}
	cache := NewMemoryCache()
	svc := New(count, cache, Config{UnreadCacheTTL: 60 * time.Second})

	ctx := context.Background()
	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 2 {
		t.Fatalf("UnreadCount(1) = %d, %v; want 2", n, err)
	}
	if count.countCalls != 2 {
		t.Fatalf("first UnreadCount should compute once (2 store count calls), got %d", count.countCalls)
	}

	// Second read hits the cache: the compute is not re-run.
	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 2 {
		t.Fatalf("UnreadCount(2) = %d, %v; want 2 (cached)", n, err)
	}
	if count.countCalls != 2 {
		t.Fatalf("cache hit must not re-run the count, store count calls = %d", count.countCalls)
	}

	// MarkRead (targeted) precisely invalidates without waiting for TTL.
	if err := svc.MarkRead(ctx, 7, 1); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if n, err := svc.UnreadCount(ctx, 7); err != nil || n != 1 {
		t.Fatalf("after MarkRead UnreadCount = %d, %v; want 1 (immediate invalidation)", n, err)
	}
	if count.countCalls != 4 {
		t.Fatalf("post-invalidation UnreadCount must recompute, store count calls = %d", count.countCalls)
	}
}

// TestG01FiftyMembers is the D12 exit criterion: one broadcast (a single
// notify row, user_id=0) is visible to all 50 members, and marking it read for
// one member changes only that member's unread count — the other 49 stay 1.
func TestG01FiftyMembers(t *testing.T) {
	store := NewMemoryStore(broadcast(100, 1))
	svc := New(store, NewMemoryCache(), Config{})
	ctx := context.Background()

	ns, _ := store.Snapshot()
	if len(ns) != 1 || ns[0].UserID != 0 {
		t.Fatalf("broadcast must be a single user_id=0 row, got %d rows", len(ns))
	}

	for uid := int64(1); uid <= 50; uid++ {
		if n, err := svc.UnreadCount(ctx, uid); err != nil || n != 1 {
			t.Fatalf("member %d UnreadCount = %d, %v; want 1", uid, n, err)
		}
		res, err := svc.List(ctx, uid, ListQuery{Page: 1, PerPage: 20})
		if err != nil {
			t.Fatalf("member %d List: %v", uid, err)
		}
		if res.Total != 1 || len(res.Items) != 1 || res.Items[0].ID != 100 || res.Items[0].IsRead {
			t.Fatalf("member %d must see the single unread broadcast, got %+v", uid, res.Items)
		}
	}

	if err := svc.MarkRead(ctx, 1, 100); err != nil {
		t.Fatalf("MarkRead member 1: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, 1); n != 0 {
		t.Fatalf("member 1 UnreadCount after mark = %d, want 0", n)
	}
	for uid := int64(2); uid <= 50; uid++ {
		if n, _ := svc.UnreadCount(ctx, uid); n != 1 {
			t.Fatalf("member %d UnreadCount changed to %d, want 1 (must stay unchanged)", uid, n)
		}
	}
}

// TestBroadcastAddDoesNotInvalidateCache reproduces the documented v11
// limitation: the write slice adds a broadcast without invalidating the
// whole-site unread cache, so a cached count stays stale for the full TTL and
// only converges once the entry expires.
func TestBroadcastAddDoesNotInvalidateCache(t *testing.T) {
	store := NewMemoryStore(broadcast(1, 1))
	cache := NewMemoryCache()
	svc := New(store, cache, Config{UnreadCacheTTL: 60 * time.Second})
	ctx := context.Background()

	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("UnreadCount = %d, want 1", n)
	}

	// Simulate the write slice adding a broadcast (no cache invalidation).
	store.mu.Lock()
	store.notifies[2] = memoryNotify{ID: 2, UserID: 0, Type: "announce", IsRead: false, CreatedAt: at(2)}
	store.mu.Unlock()

	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("UnreadCount right after broadcast add = %d, want 1 (stale for full TTL)", n)
	}

	cache.advance(60*time.Second + time.Second)
	if n, _ := svc.UnreadCount(ctx, 7); n != 2 {
		t.Fatalf("UnreadCount after TTL expiry = %d, want 2", n)
	}
}

// TestBroadcastDeleteDoesNotInvalidateCache is the delete-side counterpart of
// the same documented limitation.
func TestBroadcastDeleteDoesNotInvalidateCache(t *testing.T) {
	store := NewMemoryStore(broadcast(1, 1), broadcast(2, 2))
	cache := NewMemoryCache()
	svc := New(store, cache, Config{UnreadCacheTTL: 60 * time.Second})
	ctx := context.Background()

	if n, _ := svc.UnreadCount(ctx, 7); n != 2 {
		t.Fatalf("UnreadCount = %d, want 2", n)
	}

	// Simulate adminDelete of broadcast 2 (remove the row + cascade notify_read),
	// with no whole-site cache invalidation.
	store.mu.Lock()
	delete(store.notifies, 2)
	for k := range store.reads {
		if k.notifyID == 2 {
			delete(store.reads, k)
		}
	}
	store.mu.Unlock()

	if n, _ := svc.UnreadCount(ctx, 7); n != 2 {
		t.Fatalf("UnreadCount right after broadcast delete = %d, want 2 (stale for full TTL)", n)
	}

	cache.advance(60*time.Second + time.Second)
	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("UnreadCount after TTL expiry = %d, want 1", n)
	}
}

func TestMarkReadNotFoundLeavesCache(t *testing.T) {
	store := NewMemoryStore(broadcast(1, 1))
	svc := New(store, NewMemoryCache(), Config{})
	ctx := context.Background()

	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("UnreadCount = %d, want 1", n)
	}

	if err := svc.MarkRead(ctx, 7, 999); readstate.Code(err) != readstate.CodeNotFound {
		t.Fatalf("MarkRead(missing) err = %v, want code not_found", err)
	}
	// A failed mark changes nothing, so the cached count is still valid.
	if n, _ := svc.UnreadCount(ctx, 7); n != 1 {
		t.Fatalf("UnreadCount after failed mark = %d, want 1 (cache untouched)", n)
	}
}

func TestListStoreErrorPropagates(t *testing.T) {
	boom := errors.New("store unavailable")
	store := NewMemoryStore(broadcast(1, 1))
	svc := New(&failingListStore{MemoryStore: store, err: boom}, NewMemoryCache(), Config{})

	if _, err := svc.List(context.Background(), 7, ListQuery{}); err != boom {
		t.Fatalf("List store error = %v, want the raw error", err)
	}
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
