package unsubscribe

import (
	"context"
	"sort"
	"sync"
)

// subKey is the push_subscription composite natural key (user_id, endpoint).
type subKey struct {
	userID   int64
	endpoint string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the exact-match delete faithfully: the key is
// the full endpoint string, so two endpoints sharing a prefix never collide
// (the uk 191-byte prefix truncation is a storage-layer concern, not a delete
// concern).
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[subKey]Subscription
}

// NewMemoryStore returns an in-memory store seeded with the given
// subscriptions. Duplicate (userID, endpoint) pairs collapse to one row,
// mirroring the uk_user_endpoint unique index.
func NewMemoryStore(seed ...Subscription) *MemoryStore {
	m := &MemoryStore{rows: make(map[subKey]Subscription, len(seed))}
	for _, s := range seed {
		m.rows[subKey{userID: s.UserID, endpoint: s.Endpoint}] = s
	}
	return m
}

// Delete implements Store. It returns 1 when a row was removed and 0 when no
// row matched (a miss is not an error).
func (m *MemoryStore) Delete(_ context.Context, userID int64, endpoint string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := subKey{userID: userID, endpoint: endpoint}
	if _, ok := m.rows[k]; !ok {
		return 0, nil
	}
	delete(m.rows, k)
	return 1, nil
}

// Snapshot returns a defensive copy of every stored subscription, sorted by
// (user_id, endpoint), for test assertions.
func (m *MemoryStore) Snapshot() []Subscription {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Subscription, 0, len(m.rows))
	for _, s := range m.rows {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		return out[i].Endpoint < out[j].Endpoint
	})
	return out
}
