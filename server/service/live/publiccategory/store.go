package publiccategory

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[uint32]CategoryRow
}

// NewMemoryStore returns an in-memory store seeded with the given category
// rows. Rows are copied defensively.
func NewMemoryStore(rows []CategoryRow) *MemoryStore {
	m := &MemoryStore{rows: make(map[uint32]CategoryRow, len(rows))}
	for _, r := range rows {
		m.rows[r.ID] = r
	}
	return m
}

// Seed adds (or overwrites) one category row. It is a test/dev helper for
// shaping fixtures.
func (m *MemoryStore) Seed(r CategoryRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[r.ID] = r
}

// List implements Store. It returns every row ordered by id for a deterministic
// underlying collection; the business ordering and visibility filter are the
// Service's job, not the store's.
func (m *MemoryStore) List(_ context.Context) ([]CategoryRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]CategoryRow, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
