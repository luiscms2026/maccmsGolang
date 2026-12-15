package inbox

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
)

// readKey is the notify_read composite primary key (user_id, notify_id).
type readKey struct {
	userID   int64
	notifyID int64
}

// memoryNotify is the full notify row kept by MemoryStore. It carries the
// timeline columns (type/title/content/link/created_at) that readstate.Notify
// deliberately omits.
type memoryNotify struct {
	ID        int64
	UserID    int64
	Type      string
	Title     string
	Content   string
	Link      string
	IsRead    bool
	CreatedAt string
}

// SeedRow is one notify row used to seed MemoryStore in tests. It is test-only
// input; no database is involved.
type SeedRow struct {
	ID        int64
	UserID    int64 // 0 = broadcast, >0 = targeted to that member
	Type      string
	Title     string
	Content   string
	Link      string
	IsRead    bool
	CreatedAt string
}

// MemoryStore is an in-memory Store (and therefore readstate.Store). It models
// the v11 SQL semantics faithfully: FindAccessible applies the user_id IN
// (uid, 0) gate, the broadcast-unread queries apply the NOT EXISTS predicate,
// the read writes are idempotent under the composite PK, and the timeline
// methods keep the same filter/order/limit contract. It is intended for tests
// and local development only; it is not shared across processes and must not be
// used to persist real data.
type MemoryStore struct {
	mu       sync.RWMutex
	notifies map[int64]memoryNotify
	reads    map[readKey]readstate.Read
	nextID   int64
	now      func() time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed. now defaults to
// time.Now; tests may replace it for deterministic timestamps.
func NewMemoryStore(seed ...SeedRow) *MemoryStore {
	m := &MemoryStore{
		notifies: make(map[int64]memoryNotify, len(seed)),
		reads:    make(map[readKey]readstate.Read),
		nextID:   1,
		now:      time.Now,
	}
	for _, r := range seed {
		m.seed(r)
	}
	return m
}

func (m *MemoryStore) seed(r SeedRow) {
	n := memoryNotify{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      r.Type,
		Title:     r.Title,
		Content:   r.Content,
		Link:      r.Link,
		IsRead:    r.IsRead,
		CreatedAt: r.CreatedAt,
	}
	if n.ID >= m.nextID {
		m.nextID = n.ID + 1
	}
	m.notifies[n.ID] = n
}

// readAt returns the current timestamp in v11's datetime layout.
func (m *MemoryStore) readAt() string {
	return m.now().Format(readstate.TimeLayout)
}

// ---- readstate.Store ----

// FindAccessible implements readstate.Store (user_id IN (uid, 0) gate).
func (m *MemoryStore) FindAccessible(_ context.Context, userID, id int64) (*readstate.Notify, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.notifies[id]
	if !ok {
		return nil, false, nil
	}
	if n.UserID != userID && n.UserID != 0 {
		return nil, false, nil
	}
	return &readstate.Notify{ID: n.ID, UserID: n.UserID, IsRead: n.IsRead}, true, nil
}

// MarkTargetedRead implements readstate.Store (scoped UPDATE id=id AND
// user_id=userID; no-op when not the member's own targeted row).
func (m *MemoryStore) MarkTargetedRead(_ context.Context, userID, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.notifies[id]
	if !ok || n.UserID != userID {
		return nil
	}
	n.IsRead = true
	m.notifies[id] = n
	return nil
}

// MarkAllTargetedRead implements readstate.Store (user_id=userID AND is_read=0
// -> is_read=1).
func (m *MemoryStore) MarkAllTargetedRead(_ context.Context, userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, n := range m.notifies {
		if n.UserID == userID && !n.IsRead {
			n.IsRead = true
			m.notifies[id] = n
		}
	}
	return nil
}

// UpsertRead implements readstate.Store (idempotent, refreshes read_at).
func (m *MemoryStore) UpsertRead(_ context.Context, userID, id int64, readAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads[readKey{userID: userID, notifyID: id}] = readstate.Read{UserID: userID, NotifyID: id, ReadAt: readAt}
	return nil
}

// InsertReads implements readstate.Store (idempotent batch).
func (m *MemoryStore) InsertReads(_ context.Context, userID int64, ids []int64, readAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		m.reads[readKey{userID: userID, notifyID: id}] = readstate.Read{UserID: userID, NotifyID: id, ReadAt: readAt}
	}
	return nil
}

// UnreadBroadcastIDs implements readstate.Store (user_id=0 AND is_read=0 AND
// no notify_read row, ascending id).
func (m *MemoryStore) UnreadBroadcastIDs(_ context.Context, userID int64) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]int64, 0)
	for id, n := range m.notifies {
		if n.UserID != 0 || n.IsRead {
			continue
		}
		if _, read := m.reads[readKey{userID: userID, notifyID: id}]; read {
			continue
		}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// CountTargetedUnread implements readstate.Store (user_id=userID AND is_read=0).
func (m *MemoryStore) CountTargetedUnread(_ context.Context, userID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := 0
	for _, n := range m.notifies {
		if n.UserID == userID && !n.IsRead {
			c++
		}
	}
	return c, nil
}

// CountBroadcastUnread implements readstate.Store (user_id=0 AND is_read=0 AND
// no notify_read row).
func (m *MemoryStore) CountBroadcastUnread(_ context.Context, userID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := 0
	for _, n := range m.notifies {
		if n.UserID != 0 || n.IsRead {
			continue
		}
		if _, read := m.reads[readKey{userID: userID, notifyID: n.ID}]; read {
			continue
		}
		c++
	}
	return c, nil
}

// ---- inbox.Store timeline ----

// TargetedItems implements Store (user_id=userID, ordered created_at DESC,
// id DESC, limited).
func (m *MemoryStore) TargetedItems(_ context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		return []Row{}, nil
	}
	rows := make([]Row, 0)
	for _, n := range m.notifies {
		if n.UserID != userID {
			continue
		}
		if unreadOnly && n.IsRead {
			continue
		}
		if !matchesType(n.Type, types) {
			continue
		}
		rows = append(rows, m.toRow(n, false))
	}
	sortRowsDesc(rows)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// TargetedCount implements Store.
func (m *MemoryStore) TargetedCount(_ context.Context, userID int64, unreadOnly bool, types []string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := 0
	for _, n := range m.notifies {
		if n.UserID != userID {
			continue
		}
		if unreadOnly && n.IsRead {
			continue
		}
		if !matchesType(n.Type, types) {
			continue
		}
		c++
	}
	return c, nil
}

// BroadcastItems implements Store (user_id=0, ordered created_at DESC, id DESC,
// limited). unreadOnly applies the NOT EXISTS predicate; HasReadRow is always
// populated so the service can merge the member-relative read state.
func (m *MemoryStore) BroadcastItems(_ context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		return []Row{}, nil
	}
	rows := make([]Row, 0)
	for _, n := range m.notifies {
		if n.UserID != 0 {
			continue
		}
		_, hasRow := m.reads[readKey{userID: userID, notifyID: n.ID}]
		if unreadOnly && (n.IsRead || hasRow) {
			continue
		}
		if !matchesType(n.Type, types) {
			continue
		}
		rows = append(rows, m.toRow(n, hasRow))
	}
	sortRowsDesc(rows)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// BroadcastCount implements Store.
func (m *MemoryStore) BroadcastCount(_ context.Context, userID int64, unreadOnly bool, types []string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := 0
	for _, n := range m.notifies {
		if n.UserID != 0 {
			continue
		}
		_, hasRow := m.reads[readKey{userID: userID, notifyID: n.ID}]
		if unreadOnly && (n.IsRead || hasRow) {
			continue
		}
		if !matchesType(n.Type, types) {
			continue
		}
		c++
	}
	return c, nil
}

func (m *MemoryStore) toRow(n memoryNotify, hasReadRow bool) Row {
	return Row{
		ID:         n.ID,
		UserID:     n.UserID,
		Type:       n.Type,
		Title:      n.Title,
		Content:    n.Content,
		Link:       n.Link,
		IsRead:     n.IsRead,
		HasReadRow: hasReadRow,
		CreatedAt:  n.CreatedAt,
	}
}

// Snapshot returns a defensive copy of every stored notify row (ascending id)
// and every notify_read row (ascending user_id, notify_id), for test
// assertions.
func (m *MemoryStore) Snapshot() ([]SeedRow, []readstate.Read) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ns := make([]SeedRow, 0, len(m.notifies))
	for _, n := range m.notifies {
		ns = append(ns, SeedRow{
			ID:        n.ID,
			UserID:    n.UserID,
			Type:      n.Type,
			Title:     n.Title,
			Content:   n.Content,
			Link:      n.Link,
			IsRead:    n.IsRead,
			CreatedAt: n.CreatedAt,
		})
	}
	sort.Slice(ns, func(i, j int) bool { return ns[i].ID < ns[j].ID })
	rs := make([]readstate.Read, 0, len(m.reads))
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

// matchesType reports whether t passes the optional type filter.
func matchesType(t string, types []string) bool {
	if len(types) == 0 {
		return true
	}
	for _, tt := range types {
		if t == tt {
			return true
		}
	}
	return false
}

// sortRowsDesc orders rows by created_at DESC, id DESC (fixed-width datetime
// layout => lexicographic == chronological).
func sortRowsDesc(rows []Row) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt > rows[j].CreatedAt
		}
		return rows[i].ID > rows[j].ID
	})
}

// cacheEntry is one MemoryCache entry.
type cacheEntry struct {
	value     string
	expiresAt time.Time
}

// MemoryCache is an in-memory Cache. It models TTL expiry with an internal
// clock that tests can advance via advance(), so staleness is asserted
// deterministically without sleeping. It is intended for tests and local
// development only; it is not shared across processes.
type MemoryCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	clock   time.Time
}

// NewMemoryCache returns an empty MemoryCache with a real-time clock.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{entries: make(map[string]cacheEntry), clock: time.Now()}
}

// Get implements Cache. A missing or expired entry is a miss (the expired entry
// is evicted). It never returns an error.
func (m *MemoryCache) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[key]
	if !ok {
		return "", false, nil
	}
	if !m.clock.Before(e.expiresAt) {
		delete(m.entries, key)
		return "", false, nil
	}
	return e.value, true, nil
}

// Set implements Cache with TTL expiry. It never returns an error.
func (m *MemoryCache) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = cacheEntry{value: value, expiresAt: m.clock.Add(ttl)}
	return nil
}

// Delete implements Cache. It never returns an error.
func (m *MemoryCache) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, key)
	return nil
}

// advance shifts the internal clock forward by d, expiring entries whose TTL
// has elapsed (test helper).
func (m *MemoryCache) advance(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clock = m.clock.Add(d)
}
