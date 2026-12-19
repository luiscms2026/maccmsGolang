package imagefetch

import (
	"context"
	"sync"
)

// MemoryContentStore is an in-memory ContentStore for tests and local dev. It
// holds one pic value per (table, id) and applies the conditional write-back
// (only when the current value still equals from). It must not be used to
// persist real data.
type MemoryContentStore struct {
	mu   sync.RWMutex
	rows map[string]map[int64]string // table -> id -> pic
}

// NewMemoryContentStore returns an empty in-memory content store.
func NewMemoryContentStore() *MemoryContentStore {
	return &MemoryContentStore{rows: make(map[string]map[int64]string)}
}

// Seed inserts (or overwrites) the pic value for (table, id) (test helper).
func (m *MemoryContentStore) Seed(table string, id int64, pic string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tm := m.rows[table]
	if tm == nil {
		tm = make(map[int64]string)
		m.rows[table] = tm
	}
	tm[id] = pic
}

// UpdatePic implements ContentStore: rewrite pic from→to on row id only while
// it still holds from.
func (m *MemoryContentStore) UpdatePic(_ context.Context, table string, id int64, from, to string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tm := m.rows[table]
	if tm == nil {
		return false, nil
	}
	if tm[id] != from {
		return false, nil
	}
	tm[id] = to
	return true, nil
}

// Pic returns the current pic value for (table, id) and whether it exists
// (test helper).
func (m *MemoryContentStore) Pic(table string, id int64) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm := m.rows[table]
	if tm == nil {
		return "", false
	}
	v, ok := tm[id]
	return v, ok
}
