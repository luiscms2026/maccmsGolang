package share

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"
)

// spyCounter records every IncrShare call so tests can assert the exact set of
// (rid) deltas the service issued.
type spyCounter struct {
	mu    sync.Mutex
	calls []int32
	err   error
}

func (c *spyCounter) IncrShare(_ context.Context, rid int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, rid)
	return c.err
}

func (c *spyCounter) snapshot() []int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int32(nil), c.calls...)
}

// MemoryStore is an in-memory Store for tests and local dev only. It is not
// shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]*Row
	uniq map[shareKey]int64 // unique key -> row id
	next int64
}

// shareKey is the uk_user_content_day unique key (user_id, mid, rid, share_date).
type shareKey struct {
	userID    int64
	mid       int8
	rid       int32
	shareDate string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]*Row), uniq: make(map[shareKey]int64), next: 1}
}

func keyOf(r *Row) shareKey {
	return shareKey{userID: r.UserID, mid: r.MID, rid: r.RID, shareDate: r.ShareDate}
}

// UpsertShare implements Repository: a duplicate unique key is a no-op (created=
// false); a brand-new key inserts the row (created=true) and assigns the next
// id.
func (m *MemoryStore) UpsertShare(_ context.Context, row *Row) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	k := keyOf(row)
	if id, ok := m.uniq[k]; ok {
		row.ID = id
		return false, nil
	}
	cp := *row
	cp.ID = m.next
	m.next++
	m.rows[cp.ID] = &cp
	m.uniq[k] = cp.ID
	row.ID = cp.ID
	return true, nil
}

// List implements Repository: filters, then order created_at desc then id desc, then
// offset/limit. It also returns the total matching count before paging.
func (m *MemoryStore) List(_ context.Context, q ListQuery) ([]Row, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var matched []*Row
	for _, r := range m.rows {
		if !matchList(r, q) {
			continue
		}
		matched = append(matched, r)
	}
	total := len(matched)

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].CreatedAt != matched[j].CreatedAt {
			return matched[i].CreatedAt > matched[j].CreatedAt
		}
		return matched[i].ID > matched[j].ID
	})

	offset := (q.Page - 1) * q.PerPage
	if offset >= len(matched) {
		return nil, total, nil
	}
	end := offset + q.PerPage
	if end > len(matched) {
		end = len(matched)
	}
	out := make([]Row, 0, end-offset)
	for _, r := range matched[offset:end] {
		out = append(out, *r)
	}
	return out, total, nil
}

func matchList(r *Row, q ListQuery) bool {
	if q.MID != nil && r.MID != *q.MID {
		return false
	}
	if q.RID != nil && r.RID != *q.RID {
		return false
	}
	if q.UserID != nil && r.UserID != *q.UserID {
		return false
	}
	if q.Platform != nil && *q.Platform != "" && r.Platform != *q.Platform {
		return false
	}
	return true
}

// DeleteByIDs implements Repository: physical delete by ids.
func (m *MemoryStore) DeleteByIDs(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := 0
	for _, id := range ids {
		r, ok := m.rows[id]
		if !ok {
			continue
		}
		delete(m.rows, id)
		delete(m.uniq, keyOf(r))
		n++
	}
	return n, nil
}

// DeleteByFilters implements Repository: physical delete with id>0 guard (empty
// filters clear the whole table).
func (m *MemoryStore) DeleteByFilters(_ context.Context, f DeleteFilters) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := 0
	for id, r := range m.rows {
		if id <= 0 {
			continue
		}
		if f.MID != nil && r.MID != *f.MID {
			continue
		}
		if f.RID != nil && r.RID != *f.RID {
			continue
		}
		if f.UserID != nil && r.UserID != *f.UserID {
			continue
		}
		if f.Platform != nil && *f.Platform != "" && r.Platform != *f.Platform {
			continue
		}
		delete(m.rows, id)
		delete(m.uniq, keyOf(r))
		n++
	}
	return n, nil
}

// Snapshot returns a defensive copy of every stored row for assertions, in
// ascending id order.
func (m *MemoryStore) Snapshot() []Row {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// newTestService builds a Service over a MemoryStore with a fixed clock and the
// given counter.
func newTestService(counter Counter, now time.Time) (*Service, *MemoryStore, *spyCounter) {
	store := NewMemoryStore()
	spy, ok := counter.(*spyCounter)
	if !ok {
		spy = &spyCounter{}
		counter = spy
	}
	svc := New(store, counter)
	svc.now = func() time.Time { return now }
	return svc, store, spy
}

func fixedDay(y, m, d, hh, mm, ss int) time.Time {
	return time.Date(y, time.Month(m), d, hh, mm, ss, 0, time.UTC)
}

var member = &Viewer{ID: 42}

func TestStoreGuestRejected(t *testing.T) {
	svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))

	err := svc.Store(context.Background(), nil, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"})
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("guest share error = %v, want ErrUnauthenticated", err)
	}
	if Code(err) != CodeUnauthenticated {
		t.Fatalf("Code = %q, want %q", Code(err), CodeUnauthenticated)
	}
	if got := store.Snapshot(); len(got) != 0 {
		t.Fatalf("guest share wrote %d rows, want 0 (user_id=0 must not pollute the unique index)", len(got))
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("guest share issued %d counter deltas, want 0", len(got))
	}
}

func TestStoreUnknownMidRejected(t *testing.T) {
	svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))

	err := svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 99, RID: 7, Platform: "weixin"})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown mid error = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code = %q, want %q", Code(err), CodeValidationFailed)
	}
	if got := store.Snapshot(); len(got) != 0 {
		t.Fatalf("unknown mid wrote %d rows, want 0", len(got))
	}
	if got := spy.snapshot(); len(got) != 0 {
		t.Fatalf("unknown mid issued %d counter deltas, want 0", len(got))
	}
}

func TestStoreVodNewShareCounts(t *testing.T) {
	svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))

	if err := svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"}); err != nil {
		t.Fatalf("store: %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].ShareDate != "2026-12-17" {
		t.Fatalf("share_date = %q, want 2026-12-17", rows[0].ShareDate)
	}
	if got := spy.snapshot(); !equal32(got, []int32{7}) {
		t.Fatalf("counter calls = %v, want [7]", got)
	}
}

func TestStoreDuplicateDoesNotRecount(t *testing.T) {
	svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
	req := Request{MID: 1, RID: 7, Platform: "weixin"}

	if err := svc.Store(context.Background(), member, "10.0.0.1", req); err != nil {
		t.Fatalf("first store: %v", err)
	}
	// Same member/mid/rid/day (platform and ip may differ): duplicate.
	if err := svc.Store(context.Background(), member, "10.0.0.2", Request{MID: 1, RID: 7, Platform: "qq"}); err != nil {
		t.Fatalf("second store: %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (duplicate must not add a row)", len(rows))
	}
	if got := spy.snapshot(); !equal32(got, []int32{7}) {
		t.Fatalf("counter calls = %v, want exactly one [7] (no recount)", got)
	}
}

func TestStoreNonVodDoesNotCount(t *testing.T) {
	for _, mid := range []int8{2, 3, 8, 9, 11, 12} {
		svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		if err := svc.Store(context.Background(), member, "10.0.0.1", Request{MID: mid, RID: 7, Platform: "weixin"}); err != nil {
			t.Fatalf("mid=%d store: %v", mid, err)
		}
		if len(store.Snapshot()) != 1 {
			t.Fatalf("mid=%d rows = %d, want 1 (row still recorded)", mid, len(store.Snapshot()))
		}
		if got := spy.snapshot(); len(got) != 0 {
			t.Fatalf("mid=%d counter calls = %v, want 0 (mid!=1 must not count)", mid, got)
		}
	}
}

func TestStoreNextDayCountsAgain(t *testing.T) {
	svc, store, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
	req := Request{MID: 1, RID: 7, Platform: "weixin"}

	if err := svc.Store(context.Background(), member, "10.0.0.1", req); err != nil {
		t.Fatalf("day1 store: %v", err)
	}
	// Advance the clock to the next calendar day.
	svc.now = func() time.Time { return fixedDay(2026, 12, 18, 10, 0, 0) }
	if err := svc.Store(context.Background(), member, "10.0.0.1", req); err != nil {
		t.Fatalf("day2 store: %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (new day is a new share)", len(rows))
	}
	if got := spy.snapshot(); !equal32(got, []int32{7, 7}) {
		t.Fatalf("counter calls = %v, want [7 7] (one per day)", got)
	}
}

func TestStoreDifferentRidOrUserCounts(t *testing.T) {
	t.Run("different rid", func(t *testing.T) {
		svc, _, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		_ = svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"})
		_ = svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 1, RID: 8, Platform: "weixin"})
		if got := spy.snapshot(); !equal32(got, []int32{7, 8}) {
			t.Fatalf("counter calls = %v, want [7 8]", got)
		}
	})
	t.Run("different user", func(t *testing.T) {
		svc, _, spy := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		_ = svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"})
		_ = svc.Store(context.Background(), &Viewer{ID: 43}, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"})
		if got := spy.snapshot(); !equal32(got, []int32{7, 7}) {
			t.Fatalf("counter calls = %v, want [7 7]", got)
		}
	})
}

func TestStoreCounterFailureSurfaces(t *testing.T) {
	spy := &spyCounter{err: errors.New("valkey down")}
	svc, store, _ := newTestService(spy, fixedDay(2026, 12, 17, 10, 0, 0))

	err := svc.Store(context.Background(), member, "10.0.0.1", Request{MID: 1, RID: 7, Platform: "weixin"})
	if err == nil || !errors.Is(err, spy.err) {
		t.Fatalf("store error = %v, want the counter failure surfaced", err)
	}
	// The share_log row is already committed; the counter failure is surfaced,
	// not swallowed, matching the Go vod/live counter contract.
	if got := store.Snapshot(); len(got) != 1 {
		t.Fatalf("rows = %d, want 1 (dedup row committed before counter)", len(got))
	}
}

func TestAdminListDefaultsAndOrdering(t *testing.T) {
	svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
	// Seed three rows out of order.
	for _, r := range []*Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 1, RID: 20, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
		{UserID: 3, MID: 1, RID: 30, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
	} {
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	page, err := svc.AdminList(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	if page.Total != 3 || page.Page != 1 || page.PerPage != 20 {
		t.Fatalf("page meta = total %d page %d per %d, want 3/1/20", page.Total, page.Page, page.PerPage)
	}
	// created_at desc: 12:00 (rid 20), 11:00 (rid 30), 10:00 (rid 10).
	if len(page.Items) != 3 || page.Items[0].RID != 20 || page.Items[1].RID != 30 || page.Items[2].RID != 10 {
		t.Fatalf("ordering wrong: %+v", page.Items)
	}
}

func TestAdminListFilters(t *testing.T) {
	svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
	seed := []*Row{
		{UserID: 1, MID: 1, RID: 10, Platform: "weixin", IP: "a", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 10:00:00"},
		{UserID: 2, MID: 2, RID: 10, Platform: "qq", IP: "b", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 11:00:00"},
		{UserID: 3, MID: 1, RID: 30, Platform: "weixin", IP: "c", ShareDate: "2026-12-17", CreatedAt: "2026-12-17 12:00:00"},
	}
	for _, r := range seed {
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	mid := int8(1)
	page, err := svc.AdminList(context.Background(), ListQuery{MID: &mid})
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("mid=1 total = %d, want 2", page.Total)
	}

	platform := "weixin"
	page, err = svc.AdminList(context.Background(), ListQuery{Platform: &platform})
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("platform=weixin total = %d, want 2", page.Total)
	}

	uid := int64(2)
	page, err = svc.AdminList(context.Background(), ListQuery{UserID: &uid})
	if err != nil {
		t.Fatalf("AdminList: %v", err)
	}
	if page.Total != 1 || page.Items[0].RID != 10 {
		t.Fatalf("user_id=2 result = %+v, want the single rid=10 row", page)
	}
}

func TestAdminDelete(t *testing.T) {
	t.Run("by ids dedup", func(t *testing.T) {
		svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		ids := seedRows(t, store, 3)
		n, err := svc.AdminDelete(context.Background(), []int64{ids[0], ids[0], ids[1]}, false, DeleteFilters{})
		if err != nil {
			t.Fatalf("AdminDelete: %v", err)
		}
		if n != 2 {
			t.Fatalf("deleted = %d, want 2 (dup id counted once)", n)
		}
		if got := store.Snapshot(); len(got) != 1 || got[0].ID != ids[2] {
			t.Fatalf("remaining rows = %+v, want only id %d", got, ids[2])
		}
	})

	t.Run("empty ids no-op", func(t *testing.T) {
		svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		seedRows(t, store, 2)
		n, err := svc.AdminDelete(context.Background(), nil, false, DeleteFilters{})
		if err != nil {
			t.Fatalf("AdminDelete: %v", err)
		}
		if n != 0 || len(store.Snapshot()) != 2 {
			t.Fatalf("empty ids deleted %d rows, want 0", n)
		}
	})

	t.Run("all with filter", func(t *testing.T) {
		svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		seedRows(t, store, 3)
		mid := int8(1)
		n, err := svc.AdminDelete(context.Background(), nil, true, DeleteFilters{MID: &mid})
		if err != nil {
			t.Fatalf("AdminDelete: %v", err)
		}
		if n != 3 {
			t.Fatalf("deleted = %d, want 3 (all rows are mid=1)", n)
		}
	})

	t.Run("all empty clears table", func(t *testing.T) {
		svc, store, _ := newTestService(nil, fixedDay(2026, 12, 17, 10, 0, 0))
		seedRows(t, store, 3)
		n, err := svc.AdminDelete(context.Background(), nil, true, DeleteFilters{})
		if err != nil {
			t.Fatalf("AdminDelete: %v", err)
		}
		if n != 3 || len(store.Snapshot()) != 0 {
			t.Fatalf("clear-all deleted %d, remaining %d, want 3 and 0", n, len(store.Snapshot()))
		}
	})
}

// seedRows inserts n distinct rows and returns their ids in insertion order.
func seedRows(t *testing.T, store *MemoryStore, n int) []int64 {
	t.Helper()
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		r := &Row{
			UserID:    int64(i + 1),
			MID:       1,
			RID:       int32(i + 1),
			Platform:  "weixin",
			IP:        "10.0.0.1",
			ShareDate: "2026-12-17",
			CreatedAt: "2026-12-17 10:00:00",
		}
		if _, err := store.UpsertShare(context.Background(), r); err != nil {
			t.Fatalf("seed: %v", err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

func equal32(a, b []int32) bool {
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
