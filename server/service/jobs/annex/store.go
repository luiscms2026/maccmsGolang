package annex

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int64]*Record
	next int64
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Record) *MemoryStore {
	m := &MemoryStore{byID: make(map[int64]*Record), next: 1}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r Record) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int64) (*Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r, ok := m.byID[id]; ok {
		return cloneRecord(r), nil
	}
	return nil, nil
}

// Create implements Store. A row with ID 0 is inserted with the next assigned
// id.
func (m *MemoryStore) Create(_ context.Context, rec *Record) (*Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *rec
	cp.ID = m.next
	m.next++
	m.byID[cp.ID] = &cp
	return cloneRecord(&cp), nil
}

// UpdateObject implements Store.
func (m *MemoryStore) UpdateObject(_ context.Context, id int64, path, hash string, size int64, mime, ext string) (*Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	r.Path = path
	r.Hash = hash
	r.Size = size
	r.MIME = mime
	r.Ext = ext
	return cloneRecord(r), nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID, id)
	return nil
}

// ListUnreferenced implements Store.
func (m *MemoryStore) ListUnreferenced(_ context.Context, before time.Time) ([]Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Record
	for _, r := range m.byID {
		if r.MID == MidNone && r.CreatedAt.Before(before) {
			out = append(out, *cloneRecord(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RowCount returns the number of rows currently held. It is a test helper.
func (m *MemoryStore) RowCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byID)
}

// IDs returns the held row ids in ascending order. It is a test helper.
func (m *MemoryStore) IDs() []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]int64, 0, len(m.byID))
	for id := range m.byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func cloneRecord(r *Record) *Record {
	cp := *r
	return &cp
}
