package prune

import (
	"context"
	"sort"
	"sync"
	"time"
)

// readKey is the notify_read composite primary key (user_id, notify_id).
type readKey struct {
	userID   int64
	notifyID int64
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: the expired
// broadcast selection applies `user_id=0 AND created_at < threshold`, the
// cascade delete removes every notify_read row for the given notify ids, and
// the notify delete removes every row strictly older than the threshold.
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

// AddRead seeds one notify_read row (test convenience: notify_read is only
// produced by the read-state slice, not by this package).
func (m *MemoryStore) AddRead(r Read) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads[readKey{userID: r.UserID, notifyID: r.NotifyID}] = r
}

// ExpiredBroadcastIDs implements Store (ascending by id).
func (m *MemoryStore) ExpiredBroadcastIDs(_ context.Context, threshold time.Time) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]int64, 0)
	for id, n := range m.notifies {
		if n.UserID != 0 || !n.CreatedAt.Before(threshold) {
			continue
		}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// DeleteReadsByNotifies implements Store.
func (m *MemoryStore) DeleteReadsByNotifies(_ context.Context, notifyIDs []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(notifyIDs) == 0 {
		return 0, nil
	}
	ids := make(map[int64]struct{}, len(notifyIDs))
	for _, id := range notifyIDs {
		ids[id] = struct{}{}
	}
	var deleted int64
	for k := range m.reads {
		if _, ok := ids[k.notifyID]; ok {
			delete(m.reads, k)
			deleted++
		}
	}
	return deleted, nil
}

// DeleteNotifyOlderThan implements Store.
func (m *MemoryStore) DeleteNotifyOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var deleted int64
	for id, n := range m.notifies {
		if n.CreatedAt.Before(threshold) {
			delete(m.notifies, id)
			deleted++
		}
	}
	return deleted, nil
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
