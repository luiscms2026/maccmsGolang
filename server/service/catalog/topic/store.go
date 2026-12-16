package topic

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Names/keys are compared exactly (no MySQL collation), so
// case/accent equivalence is deliberately not emulated here.
type MemoryStore struct {
	mu        sync.RWMutex
	topics    map[int32]*Topic
	relations map[int32][]Relation // topicID -> relation rows (stored order)
	next      int32
}

// NewMemoryStore returns an in-memory store seeded with the given topics. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Topic) *MemoryStore {
	m := &MemoryStore{
		topics:    make(map[int32]*Topic, len(seed)),
		relations: make(map[int32][]Relation),
		next:      1,
	}
	for _, t := range seed {
		cp := cloneTopic(t)
		if cp.ID >= m.next {
			m.next = cp.ID + 1
		}
		m.topics[cp.ID] = &cp
	}
	return m
}

// SeedRelations records the relation rows owned by topicID with their
// explicit Sort values. It is a test/dev helper standing in for pre-existing
// content_relation rows.
func (m *MemoryStore) SeedRelations(topicID int32, rels ...Relation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]Relation, len(rels))
	copy(rows, rels)
	m.relations[topicID] = rows
}

// List implements Store: filter (recycle/status/wd), order updated_at DESC,
// id DESC, then paginate.
func (m *MemoryStore) List(_ context.Context, f Filter, page, perPage int) ([]ListItem, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	wd := strings.ToLower(strings.TrimSpace(f.Wd))
	var matches []*Topic
	for _, t := range m.topics {
		if t.Recycled() != f.Recycle {
			continue
		}
		if f.Status != nil && t.Status != *f.Status {
			continue
		}
		if wd != "" {
			hay := strings.ToLower(t.Name + "\x00" + t.Sub + "\x00" + t.En)
			if !strings.Contains(hay, wd) {
				continue
			}
		}
		matches = append(matches, t)
	}
	total := int64(len(matches))

	sort.Slice(matches, func(i, j int) bool {
		if !matches[i].UpdatedAt.Equal(matches[j].UpdatedAt) {
			return matches[i].UpdatedAt.After(matches[j].UpdatedAt)
		}
		return matches[i].ID > matches[j].ID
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
	for _, t := range matches[start:end] {
		items = append(items, listItemOf(*t))
	}
	return items, total, nil
}

// listItemOf projects a Topic to its ListItem view.
func listItemOf(t Topic) ListItem {
	return ListItem{
		ID:         t.ID,
		Name:       t.Name,
		En:         t.En,
		Status:     t.Status,
		Sort:       t.Sort,
		Level:      t.Level,
		Pic:        t.Pic,
		Hits:       t.Hits,
		HitsDay:    t.HitsDay,
		HitsWeek:   t.HitsWeek,
		HitsMonth:  t.HitsMonth,
		UpdatedAt:  t.UpdatedAt,
		RecycledAt: t.RecycledAt,
	}
}

// Find implements Store. It returns a defensive copy, or nil when the id does
// not exist.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Topic, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.topics[id]
	if !ok {
		return nil, nil
	}
	cp := cloneTopic(*t)
	return &cp, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, t *Topic) (*Topic, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneTopic(*t)
	cp.ID = m.next
	m.next++
	m.topics[cp.ID] = &cp
	ret := cloneTopic(cp)
	return &ret, nil
}

// Update implements Store. It rewrites the row identified by t.ID and returns
// (nil, nil) when the row does not exist; the service never reaches this
// because it loads the row via Find first.
func (m *MemoryStore) Update(_ context.Context, t *Topic) (*Topic, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.topics[t.ID]; !ok {
		return nil, nil
	}
	cp := cloneTopic(*t)
	m.topics[cp.ID] = &cp
	ret := cloneTopic(cp)
	return &ret, nil
}

// ReplaceRelations implements Store: delete all content_relation rows owned by
// the topic, then insert rels in order with sort assigned from the index.
func (m *MemoryStore) ReplaceRelations(_ context.Context, topicID int32, rels []Relation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]Relation, len(rels))
	for i, r := range rels {
		rows[i] = Relation{DstMid: r.DstMid, DstID: r.DstID, Sort: int16(i)}
	}
	if len(rows) == 0 {
		delete(m.relations, topicID)
		return nil
	}
	m.relations[topicID] = rows
	return nil
}

// Relations implements Store: return a copy of the topic's relation rows in
// stored order.
func (m *MemoryStore) Relations(_ context.Context, topicID int32) ([]Relation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := m.relations[topicID]
	return append([]Relation(nil), rows...), nil
}

// SetRecycled is a test/dev helper that sets recycled_at on the given ids so
// List can be exercised against recycled rows without going through T27.
func (m *MemoryStore) SetRecycled(ids ...int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if t, ok := m.topics[id]; ok && t.RecycledAt == nil {
			now := time.Now()
			t.RecycledAt = &now
		}
	}
}
