package public

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[uint32]LiveRow
	urls map[uint32][]PublicLiveURL
}

// NewMemoryStore returns an in-memory store seeded with the given live rows and
// their per-channel urls. A nil urls map is treated as empty. Rows and urls are
// copied defensively.
func NewMemoryStore(rows []LiveRow, urls map[uint32][]PublicLiveURL) *MemoryStore {
	m := &MemoryStore{
		rows: make(map[uint32]LiveRow, len(rows)),
		urls: make(map[uint32][]PublicLiveURL, len(urls)),
	}
	for _, r := range rows {
		m.rows[r.ID] = r
	}
	for id, us := range urls {
		m.urls[id] = append([]PublicLiveURL(nil), us...)
	}
	return m
}

// Seed adds (or overwrites) one live row and, optionally, its urls. It is a
// test/dev helper for shaping fixtures.
func (m *MemoryStore) Seed(r LiveRow, urls []PublicLiveURL) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[r.ID] = r
	if urls != nil {
		m.urls[r.ID] = append([]PublicLiveURL(nil), urls...)
	}
}

// List implements Store. It returns every row matching the optional category
// filter, ordered by id for a deterministic underlying collection; the business
// ordering and visibility filter are the Service's job, not the store's.
func (m *MemoryStore) List(_ context.Context, cateID *uint32) ([]LiveRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]LiveRow, 0, len(m.rows))
	for _, r := range m.rows {
		if cateID != nil && r.CateID != *cateID {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Detail implements Store. It returns a copy of the row, or (nil, nil) when the
// id does not exist. No visibility filter is applied.
func (m *MemoryStore) Detail(_ context.Context, id uint32) (*LiveRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r, ok := m.rows[id]; ok {
		cp := r
		return &cp, nil
	}
	return nil, nil
}

// URLs implements Store. It returns a copy of the persisted urls (sort values
// as-is); the Service orders them by sort ASC.
func (m *MemoryStore) URLs(_ context.Context, id uint32) ([]PublicLiveURL, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if us, ok := m.urls[id]; ok {
		return append([]PublicLiveURL(nil), us...), nil
	}
	return []PublicLiveURL{}, nil
}
