package webpush

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: Create assigns a
// fresh auto-increment id and persists the row verbatim, List orders by id DESC
// and applies offset/limit, Find returns a defensive copy.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]*Queue
	next int64
	now  func() time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed. now defaults to
// time.Now; tests may replace it for deterministic timestamps.
func NewMemoryStore(seed ...Queue) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]*Queue, len(seed)), next: 1, now: time.Now}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r Queue) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.rows[cp.ID] = &cp
}

// Create implements Store: it assigns a fresh id and persists the row verbatim
// (status, counts, cursor and timestamps are exactly what the service passed).
func (m *MemoryStore) Create(_ context.Context, q Queue) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := q
	cp.ID = m.next
	m.next++
	m.rows[cp.ID] = &cp
	return cp.ID, nil
}

// List implements Store: id DESC order with offset/limit and the total count
// before pagination.
func (m *MemoryStore) List(_ context.Context, offset, limit int) ([]Queue, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ids := make([]int64, 0, len(m.rows))
	for id := range m.rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] }) // id DESC

	total := int64(len(m.rows))
	if offset < 0 {
		offset = 0
	}
	if offset >= len(ids) {
		return []Queue{}, total, nil
	}
	end := offset + limit
	if end > len(ids) {
		end = len(ids)
	}
	out := make([]Queue, 0, end-offset)
	for _, id := range ids[offset:end] {
		out = append(out, *m.rows[id])
	}
	return out, total, nil
}

// Find implements Store: returns a defensive copy of the row by id, or
// found=false.
func (m *MemoryStore) Find(_ context.Context, id int64) (*Queue, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	cp := *q
	return &cp, true, nil
}

// Snapshot returns a defensive copy of every stored row, sorted by id
// ascending, for test assertions.
func (m *MemoryStore) Snapshot() []Queue {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Queue, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
