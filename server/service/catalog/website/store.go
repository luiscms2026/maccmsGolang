package website

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemRepo is an in-memory Repository. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Names/keys are compared exactly (no MySQL collation), so
// case/accent equivalence is deliberately not emulated here.
type MemRepo struct {
	mu       sync.RWMutex
	websites map[int32]*Website
	types    map[int32]*TypeRef
	tags     map[int32][]int32
	classes  map[int32][]int32
	i18n     map[int32]map[string]I18nRow
	next     int32
}

// NewMemRepo returns an in-memory repository seeded with the given websites.
// The next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemRepo(seed ...Website) *MemRepo {
	m := &MemRepo{
		websites: make(map[int32]*Website, len(seed)),
		types:    make(map[int32]*TypeRef),
		tags:     make(map[int32][]int32),
		classes:  make(map[int32][]int32),
		i18n:     make(map[int32]map[string]I18nRow),
		next:     1,
	}
	for _, w := range seed {
		cp := cloneWebsite(w)
		if cp.ID >= m.next {
			m.next = cp.ID + 1
		}
		m.websites[cp.ID] = &cp
	}
	return m
}

// SeedType records the `type` rows the type_id validation reads. It is a
// test/dev helper standing in for pre-existing `type` rows (mid and pid).
func (m *MemRepo) SeedType(refs ...TypeRef) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range refs {
		cp := r
		m.types[cp.ID] = &cp
	}
}

// SetRecycled is a test/dev helper that sets recycled_at on the given ids so
// List can be exercised against recycled rows without going through the
// recycle slice's Service.Recycle.
func (m *MemRepo) SetRecycled(at time.Time, ids ...int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if w, ok := m.websites[id]; ok && w.RecycledAt == nil {
			t := at
			w.RecycledAt = &t
		}
	}
}

// List implements Repository: filter (recycle/type/level/locked/audit/pic/wd),
// order by the given column DESC then id DESC, then paginate.
func (m *MemRepo) List(_ context.Context, f Filter, page, perPage int, order string) ([]ListItem, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	wd := strings.ToLower(strings.TrimSpace(f.Wd))
	var matches []*Website
	for _, w := range m.websites {
		if w.Recycled() != f.Recycle {
			continue
		}
		if f.TypeID != nil && w.TypeID != *f.TypeID && w.TypeID1 != *f.TypeID {
			continue
		}
		if f.Level != nil && w.Level != *f.Level {
			continue
		}
		if f.Locked != nil && w.IsLocked != *f.Locked {
			continue
		}
		if f.Audit != nil && w.Status != *f.Audit {
			continue
		}
		switch f.Pic {
		case "":
			// no filter
		case "empty":
			if w.Pic != "" {
				continue
			}
		case "external":
			if !strings.HasPrefix(w.Pic, "http://") && !strings.HasPrefix(w.Pic, "https://") {
				continue
			}
		case "sync_failed":
			// image_sync_failure lookup is not modelled; matches nothing.
			continue
		}
		if wd != "" {
			hay := strings.ToLower(w.Name + "\x00" + w.Sub)
			if !strings.Contains(hay, wd) {
				continue
			}
		}
		matches = append(matches, w)
	}
	total := int64(len(matches))

	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if orderValue(a, order) != orderValue(b, order) {
			return orderValue(a, order) > orderValue(b, order)
		}
		return a.ID > b.ID
	})

	start := (page - 1) * perPage
	if start > len(matches) {
		start = len(matches)
	}
	end := start + perPage
	if end > len(matches) {
		end = len(matches)
	}

	items := make([]ListItem, 0, end-start)
	for _, w := range matches[start:end] {
		items = append(items, listItemOf(*w))
	}
	return items, total, nil
}

// orderValue returns the numeric sort key for the given order column.
func orderValue(w *Website, order string) int64 {
	switch order {
	case "id":
		return int64(w.ID)
	case "hits":
		return w.Hits
	case "hits_day":
		return w.HitsDay
	case "hits_week":
		return w.HitsWeek
	case "hits_month":
		return w.HitsMonth
	default: // "updated_at"
		return w.UpdatedAt.UnixNano()
	}
}

// listItemOf projects a Website to its ListItem view.
func listItemOf(w Website) ListItem {
	return ListItem{
		ID:         w.ID,
		TypeID:     w.TypeID,
		TypeID1:    w.TypeID1,
		Name:       w.Name,
		En:         w.En,
		Status:     w.Status,
		Sort:       w.Sort,
		Level:      w.Level,
		IsLocked:   w.IsLocked,
		JumpURL:    w.JumpURL,
		Pic:        w.Pic,
		Hits:       w.Hits,
		HitsDay:    w.HitsDay,
		HitsWeek:   w.HitsWeek,
		HitsMonth:  w.HitsMonth,
		UpdatedAt:  w.UpdatedAt,
		RecycledAt: w.RecycledAt,
	}
}

// Find implements Repository. It returns a defensive copy, or nil when the id
// does not exist.
func (m *MemRepo) Find(_ context.Context, id int32) (*Website, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	w, ok := m.websites[id]
	if !ok {
		return nil, nil
	}
	cp := cloneWebsite(*w)
	return &cp, nil
}

// FindType implements Repository. It returns a defensive copy, or nil when the
// type id does not exist.
func (m *MemRepo) FindType(_ context.Context, typeID int32) (*TypeRef, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.types[typeID]
	if !ok {
		return nil, nil
	}
	cp := *t
	return &cp, nil
}

// Create implements Repository. It assigns the next id and stores a defensive
// copy.
func (m *MemRepo) Create(_ context.Context, w *Website) (*Website, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneWebsite(*w)
	cp.ID = m.next
	m.next++
	m.websites[cp.ID] = &cp
	ret := cloneWebsite(cp)
	return &ret, nil
}

// Update implements Repository. It rewrites the row identified by w.ID and
// returns (nil, nil) when the row does not exist; the service never reaches
// this because it loads the row via Find first.
func (m *MemRepo) Update(_ context.Context, w *Website) (*Website, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.websites[w.ID]; !ok {
		return nil, nil
	}
	cp := cloneWebsite(*w)
	m.websites[cp.ID] = &cp
	ret := cloneWebsite(cp)
	return &ret, nil
}

// I18n implements ContentStore.
func (m *MemRepo) I18n(_ context.Context, id int32) (map[string]I18nRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.i18n[id]
	out := make(map[string]I18nRow, len(src))
	for lang, r := range src {
		out[lang] = r
	}
	return out, nil
}

// CreateWithContent implements ContentStore: inserts the main row plus its
// content_tag / content_class / website_i18n rows atomically (one locked
// section).
func (m *MemRepo) CreateWithContent(_ context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneWebsite(*w)
	cp.ID = m.next
	m.next++
	m.websites[cp.ID] = &cp
	m.putContent(cp.ID, tagIDs, classIDs, i18n)
	ret := cloneWebsite(cp)
	return &ret, nil
}

// UpdateWithContent implements ContentStore: rewrites the main row and
// replaces its content_tag / content_class / website_i18n rows atomically.
func (m *MemRepo) UpdateWithContent(_ context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.websites[w.ID]; !ok {
		return nil, nil
	}
	cp := cloneWebsite(*w)
	m.websites[cp.ID] = &cp
	m.putContent(cp.ID, tagIDs, classIDs, i18n)
	ret := cloneWebsite(cp)
	return &ret, nil
}

func (m *MemRepo) putContent(id int32, tagIDs, classIDs []int32, i18n map[string]*I18nRow) {
	if tagIDs != nil {
		m.tags[id] = append([]int32(nil), tagIDs...)
	}
	if classIDs != nil {
		m.classes[id] = append([]int32(nil), classIDs...)
	}
	if i18n != nil {
		cur := m.i18n[id]
		if cur == nil {
			cur = map[string]I18nRow{}
			m.i18n[id] = cur
		}
		for lang, r := range i18n {
			if r == nil {
				delete(cur, lang)
			} else {
				cur[lang] = *r
			}
		}
	}
}

// TagIDs / ClassIDs are test/dev helpers returning the stored ids.
func (m *MemRepo) TagIDs(id int32) []int32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]int32(nil), m.tags[id]...)
}

func (m *MemRepo) ClassIDs(id int32) []int32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]int32(nil), m.classes[id]...)
}
