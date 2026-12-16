package tree

import (
	"context"
	"sort"
	"sync"
)

// contentRow is the in-memory stand-in for one content-table row (vod/art/
// actor/website/manga) touched by the read model: its owning module (mid) and
// the minimal content identity (id/type_id/type_id_1/name/en/status). The mid
// disambiguates which table the row lives in, so ContentList for one module
// never sees rows seeded for another module.
type contentRow struct {
	mid  int8
	item ContentItem
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu      sync.RWMutex
	byID    map[int32]*Type
	content []contentRow
}

// NewMemoryStore returns an in-memory store seeded with the given types.
func NewMemoryStore(seed ...Type) *MemoryStore {
	m := &MemoryStore{byID: make(map[int32]*Type, len(seed))}
	for _, t := range seed {
		cp := t
		m.byID[cp.ID] = &cp
	}
	return m
}

// SeedContent adds a synthetic content row for the given mid. It is a test/dev
// helper standing in for a row in one of the v11 content tables; mid must be
// one of contentListMids.
func (m *MemoryStore) SeedContent(mid int8, item ContentItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := item
	m.content = append(m.content, contentRow{mid: mid, item: cp})
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context) ([]Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Type, 0, len(m.byID))
	for _, t := range m.byID {
		out = append(out, *t)
	}
	return out, nil
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Type, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.byID[id]
	if !ok {
		return nil, false, nil
	}
	cp := *t
	return &cp, true, nil
}

// ContentCounts implements Store. It aggregates the content rows by
// (type_id, type_id_1), summing counts across all mids/tables, mirroring v11
// countsByType. The result is ordered by (type_id, type_id_1) for determinism.
func (m *MemoryStore) ContentCounts(_ context.Context) ([]ContentCount, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	byKey := make(map[[2]int32]int64)
	for _, c := range m.content {
		byKey[[2]int32{c.item.TypeID, c.item.TypeID1}]++
	}

	out := make([]ContentCount, 0, len(byKey))
	for k, n := range byKey {
		if n == 0 {
			continue
		}
		out = append(out, ContentCount{TypeID: k[0], TypeID1: k[1], Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TypeID != out[j].TypeID {
			return out[i].TypeID < out[j].TypeID
		}
		return out[i].TypeID1 < out[j].TypeID1
	})
	return out, nil
}

// ListContent implements Store. It returns the content rows of the table
// mapped by mid whose type_id equals typeID, ordered by id ascending,
// paginated. total is the number of matching rows before pagination.
func (m *MemoryStore) ListContent(_ context.Context, mid int8, typeID int32, page, perPage int) ([]ContentItem, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var matches []ContentItem
	for _, c := range m.content {
		if c.mid != mid || c.item.TypeID != typeID {
			continue
		}
		matches = append(matches, c.item)
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].ID < matches[j].ID })

	total := int64(len(matches))
	start := (page - 1) * perPage
	if start >= len(matches) {
		return []ContentItem{}, total, nil
	}
	end := start + perPage
	if end > len(matches) {
		end = len(matches)
	}
	// Copy the page slice so callers can't mutate the store's backing rows.
	pageItems := make([]ContentItem, end-start)
	copy(pageItems, matches[start:end])
	return pageItems, total, nil
}
