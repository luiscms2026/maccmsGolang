package classrecount

import (
	"context"
	"sort"
	"sync"
)

// refKey is one content_class row key: the (mid, rid, class_id) primary key of
// the v11 table (database/migrations/20260910000003_create_taxonomy_tables.php:82);
// the map value is that row's sort. Distinct (mid, rid) pairs may each
// reference the same class_id once, so the same class can accumulate a count
// greater than one.
type refKey struct {
	mid     int8
	rid     int32
	classID int32
}

// refHelperMid is the synthetic mid used by the Attach/AttachN test helpers; it
// never collides with a real content module mid (0/1/2/3/8/9/11/12).
const refHelperMid int8 = -1

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: CountReferences
// applies the GROUP BY class_id aggregate, and SetUseCounts zeroes every class
// before applying the counts (orphan ids ignored, mirroring v11 UPDATE
// affecting zero rows).
type MemoryStore struct {
	mu      sync.RWMutex
	classes map[int32]*Class
	refs    map[refKey]int16
	refSeq  int32
}

// Compile-time contract: MemoryStore backs Store.
var _ Store = (*MemoryStore)(nil)

// NewMemoryStore returns an in-memory store seeded with the given classes.
func NewMemoryStore(seed ...Class) *MemoryStore {
	m := &MemoryStore{
		classes: make(map[int32]*Class, len(seed)),
		refs:    make(map[refKey]int16),
	}
	for _, c := range seed {
		m.put(c)
	}
	return m
}

// put stores a defensive copy of c.
func (m *MemoryStore) put(c Class) {
	cp := c
	m.classes[cp.ID] = &cp
}

// Attach records that one content_class row references classID. It is a
// test/dev helper.
func (m *MemoryStore) Attach(classID int32) {
	m.AttachN(classID, 1)
}

// AttachN records n content_class rows referencing classID. It is a test/dev
// helper for shaping reference counts before Recount. Each synthetic row gets a
// fresh (refHelperMid, refSeq) key so it never collides with real rows.
func (m *MemoryStore) AttachN(classID int32, n int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := int32(0); i < n; i++ {
		m.refSeq++
		m.refs[refKey{mid: refHelperMid, rid: m.refSeq, classID: classID}] = 0
	}
}

// CountReferences implements Store.
func (m *MemoryStore) CountReferences(_ context.Context) (map[int32]int32, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[int32]int32)
	for k := range m.refs {
		out[k.classID]++
	}
	return out, nil
}

// SetUseCounts implements Store: zero every class's use_count, then apply
// counts. ids in counts that no longer exist are ignored (v11 UPDATE affects
// zero rows).
func (m *MemoryStore) SetUseCounts(_ context.Context, counts map[int32]int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.classes {
		c.UseCount = 0
	}
	for id, n := range counts {
		if c, ok := m.classes[id]; ok {
			c.UseCount = n
		}
	}
	return nil
}

// Snapshot returns a defensive copy of every stored class row (ascending id),
// for test assertions.
func (m *MemoryStore) Snapshot() []Class {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Class, 0, len(m.classes))
	for _, c := range m.classes {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ReferenceCount returns the number of content_class rows referencing classID,
// for test assertions (the GROUP BY result for a single id).
func (m *MemoryStore) ReferenceCount(classID int32) int32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var n int32
	for k := range m.refs {
		if k.classID == classID {
			n++
		}
	}
	return n
}
