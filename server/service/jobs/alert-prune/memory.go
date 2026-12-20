package alertprune

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: the delete
// removes every row whose created_at is strictly older than the threshold
// (`created_at < threshold`), and a row exactly at the threshold survives.
type MemoryStore struct {
	mu     sync.RWMutex
	events map[int64]Event
}

// NewMemoryStore returns an in-memory store seeded with the given alert_event
// rows.
func NewMemoryStore(events ...Event) *MemoryStore {
	m := &MemoryStore{events: make(map[int64]Event, len(events))}
	for _, e := range events {
		m.events[e.ID] = e
	}
	return m
}

// DeleteEventsOlderThan implements Store: removes every row whose CreatedAt is
// strictly before threshold.
func (m *MemoryStore) DeleteEventsOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var deleted int64
	for id, e := range m.events {
		if e.CreatedAt.Before(threshold) {
			delete(m.events, id)
			deleted++
		}
	}
	return deleted, nil
}

// Snapshot returns a defensive copy of every stored event row ordered by id
// ascending (test helper).
func (m *MemoryStore) Snapshot() []Event {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Event, 0, len(m.events))
	for _, e := range m.events {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RowCount returns the number of rows currently held (test helper).
func (m *MemoryStore) RowCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.events)
}
