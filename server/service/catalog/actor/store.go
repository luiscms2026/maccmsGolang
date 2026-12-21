package actor

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It also holds a small `type` registry so the TypeLookup
// hook can be built without a database.
type MemoryStore struct {
	mu     sync.RWMutex
	actors map[int32]*Actor
	types  map[int32]TypeRef
	next   int32
}

// NewMemoryStore returns an in-memory store seeded with the given actors. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Actor) *MemoryStore {
	m := &MemoryStore{
		actors: make(map[int32]*Actor, len(seed)),
		types:  make(map[int32]TypeRef),
		next:   1,
	}
	for _, a := range seed {
		m.put(a)
	}
	return m
}

// SeedType registers a `type` row for the TypeLookup hook (test/dev helper).
func (m *MemoryStore) SeedType(t TypeRef) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.types[t.ID] = t
}

// LookupType returns the seeded type row, or nil when absent. It is a
// test/dev helper standing in for the `type` table.
func (m *MemoryStore) LookupType(_ context.Context, id int32) (*TypeRef, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.types[id]; ok {
		cp := t
		return &cp, nil
	}
	return nil, nil
}

// put stores a defensive copy of a and advances the id counter.
func (m *MemoryStore) put(a Actor) {
	cp := cloneActor(a)
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.actors[cp.ID] = &cp
}

// cloneActor returns a defensive copy of a (including fresh time pointers) so
// callers cannot mutate stored state through a shared pointer.
func cloneActor(a Actor) Actor {
	cp := a
	cp.MadeAt = cloneTime(a.MadeAt)
	cp.HitsAt = cloneTime(a.HitsAt)
	cp.RecycledAt = cloneTime(a.RecycledAt)
	return cp
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Actor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if a, ok := m.actors[id]; ok {
		cp := cloneActor(*a)
		return &cp, nil
	}
	return nil, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, a *Actor) (*Actor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneActor(*a)
	cp.ID = m.next
	m.next++
	m.actors[cp.ID] = &cp
	out := cloneActor(cp)
	return &out, nil
}

// Update implements Store. It rewrites the writable fields of the row
// identified by a.ID and keeps created_at and recycled_at untouched (the
// service never updates a recycled row). A missing row yields (nil, nil).
func (m *MemoryStore) Update(_ context.Context, a *Actor) (*Actor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.actors[a.ID]
	if !ok {
		return nil, nil
	}
	cp := cloneActor(*a)
	cp.CreatedAt = existing.CreatedAt
	cp.RecycledAt = cloneTime(existing.RecycledAt)
	// Read-only stats are never written by this slice; carry them from the
	// stored row.
	cp.Hits = existing.Hits
	cp.HitsDay = existing.HitsDay
	cp.HitsWeek = existing.HitsWeek
	cp.HitsMonth = existing.HitsMonth
	cp.Score = existing.Score
	cp.ScoreAll = existing.ScoreAll
	cp.ScoreNum = existing.ScoreNum
	cp.Up = existing.Up
	cp.Down = existing.Down
	cp.HitsAt = cloneTime(existing.HitsAt)
	m.actors[cp.ID] = &cp
	out := cloneActor(cp)
	return &out, nil
}

// List implements Store: it applies the recycle visibility, the filters, the
// ordering and the pagination, mirroring v11 ActorService::list /
// applyFilter (type_id matches type_id OR type_id_1; wd is a case-insensitive
// substring over name/en/alias; pic only supports "empty").
func (m *MemoryStore) List(_ context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	m.mu.RLock()
	rows := make([]Actor, 0, len(m.actors))
	for _, a := range m.actors {
		rows = append(rows, cloneActor(*a))
	}
	m.mu.RUnlock()

	rows = filterRows(rows, f)

	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].UpdatedAt.Equal(rows[j].UpdatedAt) {
			return rows[i].UpdatedAt.After(rows[j].UpdatedAt)
		}
		return rows[i].ID > rows[j].ID
	})

	total := int64(len(rows))
	page, perPage := normalizePage(q.Page, q.PerPage)
	start := (page - 1) * perPage
	if start > len(rows) {
		start = len(rows)
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	items := make([]ListItem, 0, end-start)
	for _, a := range rows[start:end] {
		items = append(items, listItem(a))
	}
	return items, total, nil
}

// filterRows applies the recycle visibility and the per-field filters.
func filterRows(rows []Actor, f Filter) []Actor {
	out := make([]Actor, 0, len(rows))
	for _, a := range rows {
		if a.Recycled() != f.Recycle {
			continue
		}
		if f.TypeID != nil && a.TypeID != *f.TypeID && a.TypeID1 != *f.TypeID {
			continue
		}
		if f.Status != nil && a.Status != *f.Status {
			continue
		}
		if f.Level != nil && a.Level != *f.Level {
			continue
		}
		if f.Pic != nil {
			if *f.Pic == "empty" && a.Pic != "" {
				continue
			}
		}
		if f.Wd != nil && *f.Wd != "" {
			w := strings.ToLower(*f.Wd)
			if !strings.Contains(strings.ToLower(a.Name), w) &&
				!strings.Contains(strings.ToLower(a.En), w) &&
				!strings.Contains(strings.ToLower(a.Alias), w) {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

func listItem(a Actor) ListItem {
	return ListItem{
		ID:         a.ID,
		TypeID:     a.TypeID,
		TypeID1:    a.TypeID1,
		Name:       a.Name,
		En:         a.En,
		Status:     a.Status,
		Level:      a.Level,
		IsLocked:   a.IsLocked,
		Pic:        a.Pic,
		Hits:       a.Hits,
		HitsDay:    a.HitsDay,
		HitsWeek:   a.HitsWeek,
		HitsMonth:  a.HitsMonth,
		UpdatedAt:  a.UpdatedAt,
		RecycledAt: cloneTime(a.RecycledAt),
	}
}

// normalizePage clamps page/perPage to valid bounds, mirroring the
// ActorListValidate ranges (page >= 1, per_page 1..100).
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}
