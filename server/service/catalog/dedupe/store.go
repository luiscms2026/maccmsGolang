package dedupe

import (
	"context"
	"sort"
	"sync"
)

// RelatedCounts is the aggregate related-row counts a synthetic row carries, so
// tests can prove the cascade clears content_tag / content_class / *_i18n (and,
// for manga, manga_chapter) without a database. The production GORM adapter
// removes the real rows instead; these counts stand in for them.
type RelatedCounts struct {
	// I18n is the number of *_i18n rows (art_i18n / manga_i18n).
	I18n int
	// Tags is the number of content_tag rows for (mid, rid).
	Tags int
	// Classes is the number of content_class rows for (mid, rid).
	Classes int
	// Relations is the number of content_relation rows where the row is the
	// source or the destination (both directions are cascaded).
	Relations int
	// Chapters is the number of manga_chapter rows (manga only; ignored for
	// art by the memory model, cleared by the production adapter).
	Chapters int
}

// Seed is one synthetic content row handed to NewMemoryStore: its id, name,
// recycle state and how many related rows it carries.
type Seed struct {
	ID       int32
	Name     string
	Recycled bool
	Related  RelatedCounts
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// models the art/manga main rows (id, name, recycled flag) and a per-row
// aggregate of related-row counts; PurgeCascade clears both, mirroring the net
// effect of the production content RecycleBin delete cascade. Names are
// compared exactly (no MySQL collation), so case/accent equivalence is
// deliberately not emulated here.
type MemoryStore struct {
	mu      sync.RWMutex
	rows    map[int32]*memRow
	failDel error // test hook: when non-nil, PurgeCascade returns it
}

type memRow struct {
	id       int32
	name     string
	recycled bool
	related  RelatedCounts
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...Seed) *MemoryStore {
	m := &MemoryStore{rows: make(map[int32]*memRow)}
	for _, s := range seed {
		m.rows[s.ID] = &memRow{id: s.ID, name: s.Name, recycled: s.Recycled, related: s.Related}
	}
	return m
}

// FailPurgeCascade makes PurgeCascade return err until cleared with err == nil.
// It is the fault-injection hook proving the service propagates a cascade
// failure instead of swallowing it.
func (m *MemoryStore) FailPurgeCascade(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDel = err
}

// ActiveRows implements Store: returns the non-recycled rows ordered by id
// ascending.
func (m *MemoryStore) ActiveRows(_ context.Context, _ Entity) ([]Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Row, 0, len(m.rows))
	for _, r := range m.rows {
		if !r.recycled {
			out = append(out, Row{ID: r.id, Name: r.name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// PurgeCascade implements Store: removes each existing row and its related
// rows, returning the number of main rows actually deleted. Unknown ids are
// ignored.
func (m *MemoryStore) PurgeCascade(_ context.Context, _ Entity, ids []int32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failDel != nil {
		return 0, m.failDel
	}

	deleted := 0
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

// Exists reports whether the main row with id still exists.
func (m *MemoryStore) Exists(id int32) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.rows[id]
	return ok
}

// Recycled reports whether the row with id exists and is recycled, or false
// when the row is gone (test/local dev helper).
func (m *MemoryStore) Recycled(id int32) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return false
	}
	return r.recycled
}

// Related returns the related-row counts for id, or the zero value when the
// main row is gone (its related rows were cascaded away with it).
func (m *MemoryStore) Related(id int32) RelatedCounts {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return RelatedCounts{}
	}
	return r.related
}

// ActiveIDs returns the ids of the non-recycled rows, id-ascending (test/local
// dev helper).
func (m *MemoryStore) ActiveIDs() []int32 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var ids []int32
	for _, r := range m.rows {
		if !r.recycled {
			ids = append(ids, r.id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
