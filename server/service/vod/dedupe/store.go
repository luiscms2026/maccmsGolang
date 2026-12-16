package dedupe

import (
	"context"
	"sort"
	"sync"
)

// ActiveRow is the minimal vod shape the dedupe decision needs: the primary id
// and the name used for grouping. It is the non-recycled projection of
// service/vod/entity.Vod (vod.id is integer unsigned, so uint32 matches the
// entity model).
type ActiveRow struct {
	ID   uint32
	Name string
}

// Store is the persistence boundary for the dedupe slice. A GORM adapter
// implements it in production over the vod table and its split tables, reusing
// the service/vod/entity models; MemoryStore backs tests and local dev.
type Store interface {
	// ActiveRows returns the non-recycled vod rows (recycled_at IS NULL). The
	// recycled rows never participate in grouping and must be excluded here.
	ActiveRows(ctx context.Context) ([]ActiveRow, error)

	// DeleteCascade physically deletes the given vod ids and their split-table
	// children, returning the number of main-table rows actually deleted.
	// Unknown ids match no row and are ignored. The children must be removed in
	// deletecascade's fixed order (vod_play_url → vod_play_source →
	// vod_down_url → vod_down_source → vod_person → vod_plot → vod_i18n) before
	// the main row, exactly as the D02 physical-delete cascade does.
	DeleteCascade(ctx context.Context, ids []uint32) (int, error)
}

// Seed is one synthetic vod row handed to NewMemoryStore: its id, name, recycle
// state and how many split-table rows it carries.
type Seed struct {
	ID       uint32
	Name     string
	Recycled bool
	// Children is the aggregate split-table row count across the seven cascade
	// tables. It lets a test prove the cascade clears the children of a deleted
	// row while leaving a retained row's children untouched.
	Children int
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// models the vod main rows (id, name, recycled flag) and a per-row aggregate
// split-table child count; DeleteCascade clears both, mirroring the net effect
// of the production cascade.
type MemoryStore struct {
	mu      sync.RWMutex
	vods    map[uint32]*memVod
	failDel error // test hook: when non-nil, DeleteCascade returns it
}

type memVod struct {
	id       uint32
	name     string
	recycled bool
	children int
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...Seed) *MemoryStore {
	m := &MemoryStore{vods: make(map[uint32]*memVod)}
	for _, s := range seed {
		m.vods[s.ID] = &memVod{id: s.ID, name: s.Name, recycled: s.Recycled, children: s.Children}
	}
	return m
}

// FailDeleteCascade makes DeleteCascade return err until cleared with err == nil.
// It is the fault-injection hook proving the service propagates a cascade
// failure instead of swallowing it.
func (m *MemoryStore) FailDeleteCascade(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDel = err
}

// ActiveRows implements Store: returns the non-recycled rows ordered by id
// ascending.
func (m *MemoryStore) ActiveRows(_ context.Context) ([]ActiveRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]ActiveRow, 0, len(m.vods))
	for _, v := range m.vods {
		if !v.recycled {
			out = append(out, ActiveRow{ID: v.id, Name: v.name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DeleteCascade implements Store: removes each existing vod row and its
// children, returning the number of main rows actually deleted. Unknown ids are
// ignored.
func (m *MemoryStore) DeleteCascade(_ context.Context, ids []uint32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failDel != nil {
		return 0, m.failDel
	}

	deleted := 0
	for _, id := range ids {
		if _, ok := m.vods[id]; ok {
			delete(m.vods, id)
			deleted++
		}
	}
	return deleted, nil
}

// Count reports whether the main row with id still exists (1) or not (0).
func (m *MemoryStore) Count(id uint32) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.vods[id]; ok {
		return 1
	}
	return 0
}

// Children returns the aggregate split-table row count for id, or -1 when the
// main row is gone.
func (m *MemoryStore) Children(id uint32) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.vods[id]
	if !ok {
		return -1
	}
	return v.children
}

// ActiveIDs returns the ids of the non-recycled rows, id-ascending (test/local
// dev helper).
func (m *MemoryStore) ActiveIDs() []uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var ids []uint32
	for _, v := range m.vods {
		if !v.recycled {
			ids = append(ids, v.id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
