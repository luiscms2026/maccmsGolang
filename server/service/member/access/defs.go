package access

import (
	"context"
	"sync"
)

// MemoryDefinitions is an in-memory Definitions store intended for tests and
// local development only; it is not shared across processes and must not be
// used to persist real data. It models the `user_group` definition rows
// (status/type_rules/popedom) just enough for the access decision.
type MemoryDefinitions struct {
	mu     sync.RWMutex
	groups map[uint16]Group
}

// NewMemoryDefinitions returns an empty in-memory definitions store.
func NewMemoryDefinitions() *MemoryDefinitions {
	return &MemoryDefinitions{groups: make(map[uint16]Group)}
}

// Set records (or replaces) a group definition. Set a Group with Status 0 to
// model a disabled group.
func (m *MemoryDefinitions) Set(g Group) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.groups[g.ID] = g
}

// Get implements Definitions: it returns only the requested ids, absent for
// unknown ids.
func (m *MemoryDefinitions) Get(_ context.Context, ids []uint16) (map[uint16]Group, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint16]Group, len(ids))
	for _, id := range ids {
		if g, ok := m.groups[id]; ok {
			out[id] = g
		}
	}
	return out, nil
}
