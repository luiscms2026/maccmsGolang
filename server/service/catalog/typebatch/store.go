package typebatch

import (
	"context"
	"strings"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int32]*Type
	// byEn is keyed by strings.ToLower(en), mirroring the case-insensitive
	// `utf8mb4_0900_ai_ci` collation of the `type.en` column.
	byEn map[string]*Type
}

// NewMemoryStore returns an in-memory store seeded with the given types.
func NewMemoryStore(seed ...Type) *MemoryStore {
	m := &MemoryStore{
		byID: make(map[int32]*Type, len(seed)),
		byEn: make(map[string]*Type, len(seed)),
	}
	for _, t := range seed {
		cp := t
		m.byID[cp.ID] = &cp
		m.byEn[strings.ToLower(cp.En)] = &cp
	}
	return m
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byID[id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// FindByEn implements Store.
func (m *MemoryStore) FindByEn(_ context.Context, en string) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byEn[strings.ToLower(en)]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// ChildrenOf implements Store.
func (m *MemoryStore) ChildrenOf(_ context.Context, ids []int32) ([]Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	idSet := make(map[int32]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	out := make([]Type, 0)
	for _, t := range m.byID {
		if _, ok := idSet[t.Pid]; ok {
			cp := *t
			out = append(out, cp)
		}
	}
	return out, nil
}

// BatchUpdate implements Store: it applies every update under one lock so the
// batch is atomic (all-or-nothing). Name and En are always written (the en
// index is kept in sync); the optional Sort/Tpl/TplList/TplDetail pointers keep
// the existing value when nil. A missing id fails with ErrNotFound and leaves
// every row untouched.
func (m *MemoryStore) BatchUpdate(_ context.Context, updates []BatchUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Validate existence of every id up-front so a missing id aborts before any
	// row is touched (the in-memory analogue of v11's single transaction).
	for _, u := range updates {
		if _, ok := m.byID[u.ID]; !ok {
			return ErrNotFound
		}
	}

	for _, u := range updates {
		t := m.byID[u.ID]
		delete(m.byEn, strings.ToLower(t.En))
		t.Name = u.Name
		t.En = u.En
		if u.Sort != nil {
			t.Sort = *u.Sort
		}
		if u.Tpl != nil {
			t.Tpl = *u.Tpl
		}
		if u.TplList != nil {
			t.TplList = *u.TplList
		}
		if u.TplDetail != nil {
			t.TplDetail = *u.TplDetail
		}
		m.byEn[strings.ToLower(t.En)] = t
	}
	return nil
}

// BatchStatus implements Store: it sets status on every id under one lock. A
// missing id fails with ErrNotFound and leaves every row untouched.
func (m *MemoryStore) BatchStatus(_ context.Context, ids []int32, status int8) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, id := range ids {
		if _, ok := m.byID[id]; !ok {
			return ErrNotFound
		}
	}
	for _, id := range ids {
		m.byID[id].Status = status
	}
	return nil
}

// Get returns the current row for id (test/dev helper).
func (m *MemoryStore) Get(id int32) (*Type, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.byID[id]
	if !ok {
		return nil, false
	}
	cp := *t
	return &cp, true
}

// Compile-time guarantee that MemoryStore satisfies Store.
var _ Store = (*MemoryStore)(nil)
