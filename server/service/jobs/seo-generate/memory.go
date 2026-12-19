package seogenerate

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: ApprovedIDs
// returns the approved (status=1) ids for a mid ordered by id descending and
// truncated to limit.
type MemoryStore struct {
	mu  sync.RWMutex
	ids map[int64][]int64 // mid → approved ids (stored in any order)
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{ids: make(map[int64][]int64)}
}

// SeedApproved records the given ids as approved (status=1) rows for mid.
// Test/dev helper; it may be called multiple times to append.
func (m *MemoryStore) SeedApproved(mid int64, ids ...int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ids[mid] = append(m.ids[mid], ids...)
}

// ApprovedIDs implements Store: status=1 ids for mid, id descending, at most
// limit rows (limit already >= 1 per Run's clamping).
func (m *MemoryStore) ApprovedIDs(_ context.Context, mid int64, limit int) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := append([]int64(nil), m.ids[mid]...)
	sort.Slice(all, func(i, j int) bool { return all[i] > all[j] })
	if limit < 1 {
		limit = 1
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}
