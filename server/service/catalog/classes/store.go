package classes

import (
	"context"
	"sort"
	"sync"
)

// nameKey is the composite unique key (mid, name) of the class table.
type nameKey struct {
	mid  Mid
	name string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Names are compared exactly (no collation), so case/accent
// equivalence is deliberately not emulated here.
type MemoryStore struct {
	mu      sync.RWMutex
	classes map[int32]*Class
	byName  map[nameKey]int32
	refs    map[int32]bool
	nextID  int32
}

// NewMemoryStore returns an in-memory store seeded with the given classes. The
// next assigned id is one past the largest seed id.
func NewMemoryStore(seed ...Class) *MemoryStore {
	m := &MemoryStore{
		classes: make(map[int32]*Class, len(seed)),
		byName:  make(map[nameKey]int32, len(seed)),
		refs:    make(map[int32]bool),
	}
	for _, c := range seed {
		if c.ID > m.nextID {
			m.nextID = c.ID
		}
		m.put(c)
	}
	return m
}

// put stores a defensive copy of c and rebuilds its index entry.
func (m *MemoryStore) put(c Class) {
	cp := c
	m.classes[cp.ID] = &cp
	m.byName[nameKey{mid: cp.Mid, name: cp.Name}] = cp.ID
}

// Attach records that a content_class row references classID, simulating the
// in-use condition Delete and Update must reject. It is a test/dev helper.
func (m *MemoryStore) Attach(classID int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refs[classID] = true
}

// FindByName implements Store.
func (m *MemoryStore) FindByName(_ context.Context, mid Mid, name string) (*Class, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.byName[nameKey{mid: mid, name: name}]
	if !ok {
		return nil, false, nil
	}
	return copyClass(m.classes[id]), true, nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int32) (*Class, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.classes[id]
	if !ok {
		return nil, false, nil
	}
	return copyClass(c), true, nil
}

// List implements Store, returning all classes ordered by id ascending,
// optionally narrowed to a single mid.
func (m *MemoryStore) List(_ context.Context, mid *Mid) ([]Class, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Class, 0, len(m.classes))
	for _, c := range m.classes {
		if mid != nil && c.Mid != *mid {
			continue
		}
		out = append(out, *copyClass(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Insert implements Store, enforcing the (mid, name) uniqueness under a single
// lock so the check-and-insert is atomic.
func (m *MemoryStore) Insert(_ context.Context, name string, mid Mid) (*Class, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byName[nameKey{mid: mid, name: name}]; ok {
		return nil, ErrNameConflict
	}
	m.nextID++
	c := &Class{ID: m.nextID, Name: name, Mid: mid}
	m.classes[c.ID] = c
	m.byName[nameKey{mid: mid, name: name}] = c.ID
	return copyClass(c), nil
}

// Update implements Store, enforcing the (mid, name) uniqueness excluding the
// row being updated.
func (m *MemoryStore) Update(_ context.Context, id int32, name string, mid Mid) (*Class, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.classes[id]
	if !ok {
		return nil, ErrNotFound
	}
	if other, ok := m.byName[nameKey{mid: mid, name: name}]; ok && other != id {
		return nil, ErrNameConflict
	}
	delete(m.byName, nameKey{mid: c.Mid, name: c.Name})
	c.Name = name
	c.Mid = mid
	m.byName[nameKey{mid: mid, name: name}] = id
	return copyClass(c), nil
}

// Referenced implements Store.
func (m *MemoryStore) Referenced(_ context.Context, ids []int32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, id := range ids {
		if m.refs[id] {
			return true, nil
		}
	}
	return false, nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, ids []int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		c, ok := m.classes[id]
		if !ok {
			continue
		}
		delete(m.classes, id)
		delete(m.byName, nameKey{mid: c.Mid, name: c.Name})
	}
	return nil
}

func copyClass(c *Class) *Class {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}
