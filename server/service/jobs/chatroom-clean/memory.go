package chatroomclean

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Message is the minimal chat_message row view the clean slice needs: the
// identity (id) and the retention timestamp (created_at). It mirrors the v11
// migration columns the command consults (database/migrations/
// 20260910000011_create_social_tables.php: biginteger id, datetime created_at).
type Message struct {
	ID        int64     // chat_message.id
	CreatedAt time.Time // chat_message.created_at (the retention timestamp)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: DeleteOlderThan
// removes every row whose CreatedAt is strictly before the threshold.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]Message
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(rows ...Message) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]Message, len(rows))}
	for _, r := range rows {
		m.rows[r.ID] = r
	}
	return m
}

// DeleteOlderThan implements Store.
func (m *MemoryStore) DeleteOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var deleted int64
	for id, r := range m.rows {
		if r.CreatedAt.Before(threshold) {
			delete(m.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

// Snapshot returns a defensive copy of every stored row (ascending id), for
// test assertions.
func (m *MemoryStore) Snapshot() []Message {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Message, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
