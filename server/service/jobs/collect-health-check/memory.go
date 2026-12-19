package collecthealthcheck

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: a row whose
// checked_at is nil is "never checked" (selected first), and the selection is
// ordered checked_at ascending with nil first, ties broken by id ascending for
// deterministic output (the v11 ORDER BY checked_at ASC, with MySQL's NULLs
// first).
type MemoryStore struct {
	mu        sync.RWMutex
	checkedAt map[int64]*string // id -> checked_at (nil = never checked)
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{checkedAt: make(map[int64]*string)}
}

// Seed registers a collect row's checked_at (nil = never checked). ids are
// unique; a repeated Seed for the same id overwrites its checked_at.
func (m *MemoryStore) Seed(id int64, checkedAt *string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if checkedAt != nil {
		v := *checkedAt
		m.checkedAt[id] = &v
		return
	}
	m.checkedAt[id] = nil
}

// DueIDs implements Store: returns ids with checked_at nil or strictly older
// than threshold, ordered nil-first then by checked_at ascending then by id
// ascending.
func (m *MemoryStore) DueIDs(_ context.Context, threshold string) ([]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	type due struct {
		id        int64
		checkedAt *string
	}
	var never []int64
	var stale []due
	for id, ca := range m.checkedAt {
		if ca == nil {
			never = append(never, id)
			continue
		}
		if *ca < threshold {
			stale = append(stale, due{id: id, checkedAt: ca})
		}
	}
	sort.Slice(never, func(i, j int) bool { return never[i] < never[j] })
	sort.Slice(stale, func(i, j int) bool {
		if *stale[i].checkedAt != *stale[j].checkedAt {
			return *stale[i].checkedAt < *stale[j].checkedAt
		}
		return stale[i].id < stale[j].id
	})

	out := make([]int64, 0, len(never)+len(stale))
	out = append(out, never...)
	for _, d := range stale {
		out = append(out, d.id)
	}
	return out, nil
}

// Compile-time assertion that MemoryStore satisfies Store.
var _ Store = (*MemoryStore)(nil)
