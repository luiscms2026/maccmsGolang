package readstate

import (
	"context"
	"sort"
	"sync"
)

// readKey is the notify_read composite primary key (user_id, notify_id).
type readKey struct {
	userID   int64
	notifyID int64
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: FindAccessible
// applies the user_id IN (uid, 0) gate, the broadcast-unread queries apply the
// NOT EXISTS predicate, and the read writes are idempotent under the composite
// PK.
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

// FindAccessible implements Store.
func (m *MemoryStore) FindAccessible(_ context.Context, userID, id int64) (*Notify, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.notifies[id]
	if !ok {
		return nil, false, nil
	}
	if n.UserID != userID && n.UserID != 0 {
		return nil, false, nil
	}
	cp := n
	return &cp, true, nil
}

// MarkTargetedRead implements Store.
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

// MarkAllTargetedRead implements Store.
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

// UpsertRead implements Store (idempotent, refreshes read_at).
func (m *MemoryStore) UpsertRead(_ context.Context, userID, id int64, readAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads[readKey{userID: userID, notifyID: id}] = Read{UserID: userID, NotifyID: id, ReadAt: readAt}
	return nil
}

// InsertReads implements Store (idempotent batch, refreshes read_at on
// duplicate, mirroring duplicate(['read_at'])->insertAll()).
func (m *MemoryStore) InsertReads(_ context.Context, userID int64, ids []int64, readAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		m.reads[readKey{userID: userID, notifyID: id}] = Read{UserID: userID, NotifyID: id, ReadAt: readAt}
	}
	return nil
}

// UnreadBroadcastIDs implements Store (ascending by id).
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

// CountTargetedUnread implements Store.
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

// CountBroadcastUnread implements Store.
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

// Snapshot returns a defensive copy of every stored notify row (ascending id)
// and every notify_read row, for test assertions.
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
