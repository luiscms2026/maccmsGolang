package admin

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// readKey is the notify_read composite primary key (user_id, notify_id).
type readKey struct {
	userID   int64
	notifyID int64
}

// Read is one notify_read row: a member's read mark on a broadcast.
type Read struct {
	UserID   int64
	NotifyID int64
	ReadAt   string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: the list methods
// order created_at DESC, id DESC with offset/limit, the delete methods mirror
// the scoped deletes, and the notify_read cascade mirrors the composite-PK
// orphan cleanup.
type MemoryStore struct {
	mu       sync.RWMutex
	notifies map[int64]Notify
	reads    map[readKey]Read
}

// NewMemoryStore returns an in-memory store seeded with the given notify rows.
func NewMemoryStore(notifies ...Notify) *MemoryStore {
	m := &MemoryStore{
		notifies: make(map[int64]Notify, len(notifies)),
		reads:    make(map[readKey]Read),
	}
	for _, n := range notifies {
		m.notifies[n.ID] = n
	}
	return m
}

// AddRead records a notify_read row (test helper for seeding read marks).
func (m *MemoryStore) AddRead(userID, notifyID int64, readAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads[readKey{userID: userID, notifyID: notifyID}] = Read{UserID: userID, NotifyID: notifyID, ReadAt: readAt}
}

// ListCount implements Store.
func (m *MemoryStore) ListCount(_ context.Context, f Filter) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := 0
	for _, n := range m.notifies {
		if matchFilter(n, f) {
			c++
		}
	}
	return c, nil
}

// ListItems implements Store (created_at DESC, id DESC, offset/limit).
func (m *MemoryStore) ListItems(_ context.Context, f Filter, offset, limit int) ([]Notify, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		return []Notify{}, nil
	}
	rows := make([]Notify, 0)
	for _, n := range m.notifies {
		if !matchFilter(n, f) {
			continue
		}
		rows = append(rows, n)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt > rows[j].CreatedAt
		}
		return rows[i].ID > rows[j].ID
	})
	if offset < 0 {
		offset = 0
	}
	if offset >= len(rows) {
		return []Notify{}, nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end], nil
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int64) (Notify, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.notifies[id]
	if !ok {
		return Notify{}, false, nil
	}
	return n, true, nil
}

// FindByIDs implements Store (returns only the rows that exist).
func (m *MemoryStore) FindByIDs(_ context.Context, ids []int64) ([]Notify, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Notify, 0, len(ids))
	for _, id := range ids {
		if n, ok := m.notifies[id]; ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, id int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.notifies[id]; !ok {
		return 0, nil
	}
	delete(m.notifies, id)
	return 1, nil
}

// DeleteByIDs implements Store.
func (m *MemoryStore) DeleteByIDs(_ context.Context, ids []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, id := range ids {
		if _, ok := m.notifies[id]; ok {
			delete(m.notifies, id)
			n++
		}
	}
	return n, nil
}

// DeleteAllBroadcasts implements Store (user_id=0 only).
func (m *MemoryStore) DeleteAllBroadcasts(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, v := range m.notifies {
		if v.UserID == 0 {
			delete(m.notifies, id)
			n++
		}
	}
	return n, nil
}

// DeleteReadsByNotify implements Store.
func (m *MemoryStore) DeleteReadsByNotify(_ context.Context, notifyID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.reads {
		if k.notifyID == notifyID {
			delete(m.reads, k)
		}
	}
	return nil
}

// DeleteReadsByNotifies implements Store.
func (m *MemoryStore) DeleteReadsByNotifies(_ context.Context, notifyIDs []int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := make(map[int64]struct{}, len(notifyIDs))
	for _, id := range notifyIDs {
		set[id] = struct{}{}
	}
	for k := range m.reads {
		if _, ok := set[k.notifyID]; ok {
			delete(m.reads, k)
		}
	}
	return nil
}

// DeleteAllReads implements Store (orphan cleanup).
func (m *MemoryStore) DeleteAllReads(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads = make(map[readKey]Read)
	return nil
}

// SetRead implements Store (scoped UPDATE id=id).
func (m *MemoryStore) SetRead(_ context.Context, id int64, read bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.notifies[id]
	if !ok {
		return nil
	}
	n.IsRead = read
	m.notifies[id] = n
	return nil
}

// matchFilter reports whether n matches f. A nil UserID/IsRead means "no
// filter"; Type/Keyword are literal (empty = no filter).
func matchFilter(n Notify, f Filter) bool {
	if f.UserID != nil && n.UserID != *f.UserID {
		return false
	}
	if f.Type != "" && n.Type != f.Type {
		return false
	}
	if f.IsRead != nil && n.IsRead != *f.IsRead {
		return false
	}
	if f.Keyword != "" && !strings.Contains(n.Title, f.Keyword) {
		return false
	}
	return true
}

// Snapshot returns a defensive copy of every stored notify row (ascending id)
// and every notify_read row (ascending user_id, notify_id), for test
// assertions.
func (m *MemoryStore) Snapshot() ([]Notify, []Read) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ns := make([]Notify, 0, len(m.notifies))
	for _, n := range m.notifies {
		ns = append(ns, n)
	}
	sort.Slice(ns, func(i, j int) bool { return ns[i].ID < ns[j].ID })
	rs := make([]Read, 0, len(m.reads))
	for _, r := range m.reads {
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].UserID != rs[j].UserID {
			return rs[i].UserID < rs[j].UserID
		}
		return rs[i].NotifyID < rs[j].NotifyID
	})
	return ns, rs
}

// MemoryCache is an in-memory Cache that records every Delete call so tests can
// assert the precise cache invalidation (targeted delete/setRead) and its
// absence (broadcast delete/whole-site setRead).
type MemoryCache struct {
	mu      sync.Mutex
	deleted []string
}

// NewMemoryCache returns an empty MemoryCache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{}
}

// Delete implements Cache (records the key, never fails).
func (m *MemoryCache) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleted = append(m.deleted, key)
	return nil
}

// Deleted returns the recorded keys in deletion order (test helper).
func (m *MemoryCache) Deleted() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.deleted...)
}
