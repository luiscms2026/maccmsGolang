package roles

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory RoleStore. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Insert assigns monotonically increasing ids starting at 1;
// Update applies only the writable fields and updated_at, leaving read-only
// stats, created_at and recycled_at untouched.
type MemoryStore struct {
	mu     sync.RWMutex
	roles  map[uint32]*Role
	nextID uint32
}

// NewMemoryStore returns an in-memory store seeded with the given roles. Seed
// ids must be positive and unique; nextID starts past the highest seed id.
func NewMemoryStore(seed ...Role) *MemoryStore {
	m := &MemoryStore{roles: make(map[uint32]*Role, len(seed))}
	for _, r := range seed {
		m.put(r)
		if r.ID >= m.nextID {
			m.nextID = r.ID + 1
		}
	}
	return m
}

// put stores a defensive copy of r.
func (m *MemoryStore) put(r Role) {
	cp := cloneRole(r)
	m.roles[cp.ID] = &cp
}

// Find implements RoleStore.
func (m *MemoryStore) Find(_ context.Context, id uint32) (*Role, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.roles[id]
	if !ok {
		return nil, nil
	}
	cp := cloneRole(*r)
	return &cp, nil
}

// List implements RoleStore.
func (m *MemoryStore) List(_ context.Context, q ListQuery) ([]Role, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Role, 0, len(m.roles))
	for _, r := range m.roles {
		if r.Recycled() != q.Recycle {
			continue
		}
		if q.VodID != nil && r.VodID != *q.VodID {
			continue
		}
		if q.Status != nil && r.Status != uint32(*q.Status) {
			continue
		}
		if q.Level != nil && r.Level != uint32(*q.Level) {
			continue
		}
		out = append(out, cloneRole(*r))
	}

	if q.VodID != nil {
		sort.Slice(out, func(i, j int) bool {
			if out[i].Sort != out[j].Sort {
				return out[i].Sort < out[j].Sort
			}
			return out[i].ID < out[j].ID
		})
	} else {
		sort.Slice(out, func(i, j int) bool {
			if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
				return out[i].UpdatedAt.After(out[j].UpdatedAt)
			}
			return out[i].ID > out[j].ID
		})
	}
	return out, nil
}

// Insert implements RoleStore.
func (m *MemoryStore) Insert(_ context.Context, r Role) (uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	r.ID = m.nextID
	m.put(r)
	return r.ID, nil
}

// Update implements RoleStore.
func (m *MemoryStore) Update(_ context.Context, id uint32, r Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.roles[id]
	if !ok {
		return nil
	}
	// Apply only the writable fields and updated_at.
	existing.VodID = r.VodID
	existing.ActorID = r.ActorID
	existing.ActorName = r.ActorName
	existing.Name = r.Name
	existing.En = r.En
	existing.Letter = r.Letter
	existing.Color = r.Color
	existing.Remarks = r.Remarks
	existing.Pic = r.Pic
	existing.Sort = r.Sort
	existing.Level = r.Level
	existing.IsLocked = r.IsLocked
	existing.Status = r.Status
	existing.Tpl = r.Tpl
	existing.JumpURL = r.JumpURL
	existing.Content = r.Content
	existing.MadeAt = r.MadeAt
	existing.UpdatedAt = r.UpdatedAt
	return nil
}

// cloneRole returns a defensive copy of r, including the two nullable time
// pointers.
func cloneRole(r Role) Role {
	cp := r
	if r.MadeAt != nil {
		t := *r.MadeAt
		cp.MadeAt = &t
	}
	if r.HitsAt != nil {
		t := *r.HitsAt
		cp.HitsAt = &t
	}
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}
