package taxonomy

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
	// vodParentByType records the last parent id synced to vod.type_id_1 for
	// a mid=1 type, standing in for the `vod` table side effect.
	vodParentByType map[int32]int32
	next            int32
}

// NewMemoryStore returns an in-memory store seeded with the given types. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Type) *MemoryStore {
	m := &MemoryStore{
		byID:            make(map[int32]*Type),
		byEn:            make(map[string]*Type),
		vodParentByType: make(map[int32]int32),
		next:            1,
	}
	for _, t := range seed {
		m.insert(t)
	}
	return m
}

// insert stores a defensive copy of t and advances the id counter.
func (m *MemoryStore) insert(t Type) {
	cp := t
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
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

// HasChildren implements Store.
func (m *MemoryStore) HasChildren(_ context.Context, id int32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.byID {
		if t.Pid == id {
			return true, nil
		}
	}
	return false, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, t *Type) (*Type, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *t
	cp.ID = m.next
	m.next++
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
	return &cp, nil
}

// SyncVodParent implements Store. It records the derived parent for the vod
// rows whose type_id equals typeID.
func (m *MemoryStore) SyncVodParent(_ context.Context, typeID, parentID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vodParentByType[typeID] = parentID
	return nil
}

// VodParent reports the synced vod.type_id_1 value recorded for typeID, if
// SyncVodParent has been called for it (test/dev helper).
func (m *MemoryStore) VodParent(typeID int32) (int32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pid, ok := m.vodParentByType[typeID]
	return pid, ok
}

// Update implements Store. It rewrites the row and keeps the byEn index in
// sync. It returns (nil, nil) when the row does not exist; the service never
// reaches this because it loads the row via Find first.
func (m *MemoryStore) Update(_ context.Context, t *Type) (*Type, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.byID[t.ID]
	if !ok {
		return nil, nil
	}
	delete(m.byEn, strings.ToLower(existing.En))
	cp := *t
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
	return &cp, nil
}
