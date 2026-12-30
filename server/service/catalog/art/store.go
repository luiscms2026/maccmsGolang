package art

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
)

// memoryLinks is the stored taxonomy/i18n/relations state for one art id.
type memoryLinks struct {
	tagIDs    []int32
	classIDs  []int32
	i18n      map[string]I18nRow
	relations []relations.Item
}

// MemoryStore is an in-memory Store (and ContentStore). It is intended for
// tests and local development only; it is not shared across processes and must
// not be used to persist real data. It also holds a small `type` registry so
// the TypeLookup hook can be built without a database.
type MemoryStore struct {
	mu    sync.RWMutex
	arts  map[int32]*Art
	types map[int32]TypeRef
	links map[int32]*memoryLinks
	next  int32
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Art) *MemoryStore {
	m := &MemoryStore{
		arts:  make(map[int32]*Art, len(seed)),
		types: make(map[int32]TypeRef),
		links: make(map[int32]*memoryLinks),
		next:  1,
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
func (m *MemoryStore) put(a Art) {
	cp := cloneArt(a)
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.arts[cp.ID] = &cp
}

// cloneArt returns a defensive copy of a (including a fresh RecycledAt and
// PicScreenshot) so callers cannot mutate stored state through a shared
// pointer.
func cloneArt(a Art) Art {
	cp := a
	if a.RecycledAt != nil {
		t := *a.RecycledAt
		cp.RecycledAt = &t
	}
	cp.PicScreenshot = append([]Screenshot(nil), a.PicScreenshot...)
	return cp
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Art, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if a, ok := m.arts[id]; ok {
		cp := cloneArt(*a)
		return &cp, nil
	}
	return nil, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, a *Art) (*Art, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneArt(*a)
	cp.ID = m.next
	m.next++
	m.arts[cp.ID] = &cp
	out := cloneArt(cp)
	return &out, nil
}

// Update implements Store. It rewrites the row identified by a.ID and keeps
// the recycled_at timestamp untouched (a recycle-bin row is never updated via
// this slice: the service guards it). A missing row yields (nil, nil).
func (m *MemoryStore) Update(_ context.Context, a *Art) (*Art, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.arts[a.ID]; !ok {
		return nil, nil
	}
	cp := cloneArt(*a)
	m.arts[cp.ID] = &cp
	out := cloneArt(cp)
	return &out, nil
}

// I18n implements ContentStore.
func (m *MemoryStore) I18n(_ context.Context, id int32) (map[string]I18nRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	l := m.links[id]
	if l == nil {
		return map[string]I18nRow{}, nil
	}
	out := make(map[string]I18nRow, len(l.i18n))
	for lang, r := range l.i18n {
		out[lang] = r
	}
	return out, nil
}

// Relations implements ContentStore.
func (m *MemoryStore) Relations(_ context.Context, id int32) ([]relations.Item, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	l := m.links[id]
	if l == nil {
		return []relations.Item{}, nil
	}
	return append([]relations.Item(nil), l.relations...), nil
}

// CreateWithLinks implements ContentStore: it assigns the next id, stores the
// main row and the taxonomy/i18n/relations atomically (one locked section).
func (m *MemoryStore) CreateWithLinks(_ context.Context, a *Art, links Links) (*Art, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneArt(*a)
	cp.ID = m.next
	m.next++
	m.arts[cp.ID] = &cp
	m.putLinks(cp.ID, links)
	out := cloneArt(cp)
	return &out, nil
}

// UpdateWithLinks implements ContentStore: it rewrites the main row and
// replaces its taxonomy/i18n/relations atomically. A missing row yields
// (nil, nil).
func (m *MemoryStore) UpdateWithLinks(_ context.Context, a *Art, links Links) (*Art, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.arts[a.ID]; !ok {
		return nil, nil
	}
	cp := cloneArt(*a)
	m.arts[cp.ID] = &cp
	m.putLinks(cp.ID, links)
	out := cloneArt(cp)
	return &out, nil
}

// putLinks stores the taxonomy/i18n/relations payload under id, replacing any
// prior rows (matching v11's full-replace semantics). A nil i18n/relations
// keeps the prior rows (present-replace / absent-keep).
func (m *MemoryStore) putLinks(id int32, links Links) {
	cur := m.links[id]
	if cur == nil {
		cur = &memoryLinks{i18n: map[string]I18nRow{}}
		m.links[id] = cur
	}
	if links.TagIDs != nil {
		cur.tagIDs = append([]int32(nil), links.TagIDs...)
	}
	if links.ClassIDs != nil {
		cur.classIDs = append([]int32(nil), links.ClassIDs...)
	}
	if links.I18n != nil {
		next := make(map[string]I18nRow, len(cur.i18n))
		for lang, r := range cur.i18n {
			next[lang] = r
		}
		for lang, r := range links.I18n {
			if r == nil {
				delete(next, lang)
			} else {
				next[lang] = *r
			}
		}
		cur.i18n = next
	}
	if links.Relations != nil {
		cur.relations = append([]relations.Item(nil), (*links.Relations)...)
	}
}

// List implements Store: it applies the recycle visibility, the filters, the
// ordering and the pagination, then computes PageCount from the content column
// only (mirroring v11's SQL expression).
func (m *MemoryStore) List(_ context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	m.mu.RLock()
	rows := make([]Art, 0, len(m.arts))
	for _, a := range m.arts {
		rows = append(rows, *a)
	}
	m.mu.RUnlock()

	rows = filterRows(rows, f)

	if q.Repeat {
		rows = keepRepeatedNames(rows)
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].Name != rows[j].Name {
				return rows[i].Name < rows[j].Name
			}
			return rows[i].ID < rows[j].ID
		})
	} else {
		sort.SliceStable(rows, func(i, j int) bool {
			return compareArt(rows[i], rows[j], q.Order) > 0
		})
	}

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

// filterRows applies the recycle visibility and the per-field filters,
// mirroring v11 ArtService::applyFilter.
func filterRows(rows []Art, f Filter) []Art {
	out := make([]Art, 0, len(rows))
	for _, a := range rows {
		if a.Recycled() != f.Recycle {
			continue
		}
		if f.TypeID != nil && a.TypeID != *f.TypeID && a.TypeID1 != *f.TypeID {
			continue
		}
		if f.Level != nil && a.Level != *f.Level {
			continue
		}
		if f.Status != nil && a.Status != *f.Status {
			continue
		}
		if f.IsLocked != nil && a.IsLocked != *f.IsLocked {
			continue
		}
		if f.HasPoints != nil {
			if *f.HasPoints == 1 {
				if a.Points <= 0 && a.PointsDetail <= 0 {
					continue
				}
			} else if a.Points != 0 || a.PointsDetail != 0 {
				continue
			}
		}
		if f.Pic != nil {
			if *f.Pic == "empty" && a.Pic != "" {
				continue
			}
		}
		if f.Wd != nil && *f.Wd != "" {
			w := *f.Wd
			if !strings.Contains(a.Name, w) && !strings.Contains(a.Sub, w) && !strings.Contains(a.Author, w) {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// keepRepeatedNames keeps only rows whose name appears more than once in the
// (already visibility-filtered) set, mirroring v11's repeat HAVING clause.
func keepRepeatedNames(rows []Art) []Art {
	counts := make(map[string]int, len(rows))
	for _, a := range rows {
		counts[a.Name]++
	}
	out := make([]Art, 0, len(rows))
	for _, a := range rows {
		if counts[a.Name] > 1 {
			out = append(out, a)
		}
	}
	return out
}

// compareArt returns >0 when a should sort before b, mirroring v11's
// `ORDER BY <column> DESC, id DESC`.
func compareArt(a, b Art, order string) int {
	switch order {
	case "id":
		if a.ID != b.ID {
			if a.ID > b.ID {
				return 1
			}
			return -1
		}
	case "hits":
		if a.Hits != b.Hits {
			if a.Hits > b.Hits {
				return 1
			}
			return -1
		}
	case "hits_day":
		if a.HitsDay != b.HitsDay {
			if a.HitsDay > b.HitsDay {
				return 1
			}
			return -1
		}
	case "hits_week":
		if a.HitsWeek != b.HitsWeek {
			if a.HitsWeek > b.HitsWeek {
				return 1
			}
			return -1
		}
	case "hits_month":
		if a.HitsMonth != b.HitsMonth {
			if a.HitsMonth > b.HitsMonth {
				return 1
			}
			return -1
		}
	default: // updated_at
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return 1
			}
			return -1
		}
	}
	// id DESC tiebreak
	if a.ID > b.ID {
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	return 0
}

func listItem(a Art) ListItem {
	return ListItem{
		ID:         a.ID,
		TypeID:     a.TypeID,
		TypeID1:    a.TypeID1,
		Name:       a.Name,
		Sub:        a.Sub,
		Status:     a.Status,
		Level:      a.Level,
		IsLocked:   a.IsLocked,
		Pic:        a.Pic,
		Author:     a.Author,
		Hits:       a.Hits,
		HitsDay:    a.HitsDay,
		HitsWeek:   a.HitsWeek,
		HitsMonth:  a.HitsMonth,
		Score:      a.Score,
		PageCount:  PageCount(a.Content),
		UpdatedAt:  a.UpdatedAt,
		RecycledAt: cloneTime(a.RecycledAt),
	}
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// normalizePage clamps page/perPage to valid bounds, mirroring the
// ArtListValidate ranges (page >= 1, per_page 1..100).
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
