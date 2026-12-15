package category

import (
	"context"
	"sort"
	"sync"
)

// Channel is the minimal live-channel row needed for the delete-migration rule:
// its id and its owning category (cate_id). The full live row (name, urls,
// status, ...) is out of scope for this slice.
type Channel struct {
	ID     uint32
	CateID uint32
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu        sync.RWMutex
	byID      map[uint32]*Category
	channels  map[uint32]*Channel
	nextCatID uint32
	nextChID  uint32
}

// NewMemoryStore returns an in-memory store seeded with the given categories
// and channels. The next assigned category id is max(seed ids)+1 (or 1 for an
// empty seed); channel ids are assigned independently.
func NewMemoryStore(categories []Category, channels []Channel) *MemoryStore {
	m := &MemoryStore{
		byID:      make(map[uint32]*Category, len(categories)),
		channels:  make(map[uint32]*Channel, len(channels)),
		nextCatID: 1,
		nextChID:  1,
	}
	for _, c := range categories {
		if c.ID >= m.nextCatID {
			m.nextCatID = c.ID + 1
		}
		m.byID[c.ID] = cloneCategory(c)
	}
	for _, ch := range channels {
		if ch.ID >= m.nextChID {
			m.nextChID = ch.ID + 1
		}
		m.channels[ch.ID] = cloneChannel(ch)
	}
	return m
}

// SeedChannel adds (or overwrites) a channel row; it is a test/dev helper for
// shaping the cate_id references before a delete.
func (m *MemoryStore) SeedChannel(ch Channel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ch.ID >= m.nextChID {
		m.nextChID = ch.ID + 1
	}
	m.channels[ch.ID] = cloneChannel(ch)
}

// Channel returns the channel with the given id, for test assertions.
func (m *MemoryStore) Channel(id uint32) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ch, ok := m.channels[id]
	if !ok {
		return Channel{}, false
	}
	return *ch, true
}

// Channels returns all channels sorted by id, for test assertions.
func (m *MemoryStore) Channels() []Channel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Channel, 0, len(m.channels))
	for _, ch := range m.channels {
		out = append(out, *ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id uint32) (*Category, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if c, ok := m.byID[id]; ok {
		return cloneCategory(*c), nil
	}
	return nil, nil
}

// Create implements Store. It assigns the next category id and stores a
// defensive copy.
func (m *MemoryStore) Create(_ context.Context, c *Category) (*Category, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *c
	cp.ID = m.nextCatID
	m.nextCatID++
	m.byID[cp.ID] = &cp
	return cloneCategory(cp), nil
}

// Update implements Store. It rewrites the row and returns (nil, nil) when the
// row does not exist (the service loads the row via Find first).
func (m *MemoryStore) Update(_ context.Context, c *Category) (*Category, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[c.ID]; !ok {
		return nil, nil
	}
	cp := *c
	m.byID[cp.ID] = &cp
	return cloneCategory(cp), nil
}

// DeleteMigratesChannels implements Store. It mirrors v11
// LiveCategoryService::delete atomically under a single lock: find the category
// (found=false when missing), move every channel with cate_id == id to 0, then
// delete the category row, returning the moved count.
func (m *MemoryStore) DeleteMigratesChannels(_ context.Context, id uint32) (int, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[id]; !ok {
		return 0, false, nil
	}
	moved := 0
	for _, ch := range m.channels {
		if ch.CateID == id {
			ch.CateID = 0
			moved++
		}
	}
	delete(m.byID, id)
	return moved, true, nil
}

// List implements Store. It returns the page of categories ordered by sort
// ASC, id ASC, plus the total count (v11 `order('sort','asc')->order('id',
// 'asc')`). page is 1-based; page < 1 is treated as 1 and perPage < 1 yields an
// empty page (bounds are validated at the HTTP layer).
func (m *MemoryStore) List(_ context.Context, page, perPage int) ([]Category, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]*Category, 0, len(m.byID))
	for _, c := range m.byID {
		all = append(all, c)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Sort != all[j].Sort {
			return all[i].Sort < all[j].Sort
		}
		return all[i].ID < all[j].ID
	})
	total := len(all)
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return nil, total, nil
	}
	start := (page - 1) * perPage
	if start >= total {
		return []Category{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	items := make([]Category, 0, end-start)
	for _, c := range all[start:end] {
		items = append(items, *c)
	}
	return items, total, nil
}

func cloneCategory(c Category) *Category {
	cp := c
	return &cp
}

func cloneChannel(ch Channel) *Channel {
	cp := ch
	return &cp
}
