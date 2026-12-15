package channelwrite

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
)

// Seed is one pre-existing live channel for shaping the store before a test:
// its row, its live_url rows and its live_i18n rows.
type Seed struct {
	Channel Channel
	URLs    []URL
	I18n    []I18nEntry
}

// liveRow is one live channel with its dependent rows. urls is keyed by sort
// (the (live_id,sort) unique key) and i18n by lang (the (live_id,lang) PK).
type liveRow struct {
	ch   Channel
	urls map[int]channels.URL
	i18n map[string]I18nEntry
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// models the four tables (live_category existence + live/live_url/live_i18n)
// over synthetic values.
type MemoryStore struct {
	mu         sync.RWMutex
	categories map[uint32]struct{}
	lives      map[uint32]*liveRow
	nextID     uint32
}

// NewMemoryStore returns an in-memory store seeded with the given category ids
// and live channels. The next assigned live id is max(seed ids)+1 (or 1 for an
// empty seed).
func NewMemoryStore(categoryIDs []uint32, seeds []Seed) *MemoryStore {
	m := &MemoryStore{
		categories: make(map[uint32]struct{}, len(categoryIDs)),
		lives:      make(map[uint32]*liveRow, len(seeds)),
		nextID:     1,
	}
	for _, id := range categoryIDs {
		m.categories[id] = struct{}{}
	}
	for _, s := range seeds {
		m.seedLive(s)
	}
	return m
}

func (m *MemoryStore) seedLive(s Seed) {
	if s.Channel.ID >= m.nextID {
		m.nextID = s.Channel.ID + 1
	}
	row := &liveRow{
		ch:   s.Channel,
		urls: make(map[int]channels.URL, len(s.URLs)),
		i18n: make(map[string]I18nEntry, len(s.I18n)),
	}
	for _, u := range s.URLs {
		row.urls[u.Sort] = u
	}
	for _, e := range s.I18n {
		if !e.Delete {
			row.i18n[e.Lang] = e
		}
	}
	m.lives[s.Channel.ID] = row
}

// SeedCategory adds a live_category id (for shaping cate_id existence). It is a
// test/dev helper.
func (m *MemoryStore) SeedCategory(id uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.categories[id] = struct{}{}
}

// SeedLive adds (or overwrites) a live channel; a test/dev helper for shaping
// rows before a delete/batch/update assertion.
func (m *MemoryStore) SeedLive(s Seed) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seedLive(s)
}

// Live returns the live row for id, for test assertions.
func (m *MemoryStore) Live(id uint32) (Channel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return Channel{}, false
	}
	return row.ch, true
}

// URLs returns the live_url rows for id ordered by sort ASC (v11 detail order).
func (m *MemoryStore) URLs(id uint32) []channels.URL {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return nil
	}
	out := make([]channels.URL, 0, len(row.urls))
	for _, u := range row.urls {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sort < out[j].Sort })
	return out
}

// URLCount returns the number of live_url rows for id.
func (m *MemoryStore) URLCount(id uint32) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return 0
	}
	return len(row.urls)
}

// I18n returns the live_i18n rows for id ordered by lang ASC.
func (m *MemoryStore) I18n(id uint32) []I18nEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return nil
	}
	out := make([]I18nEntry, 0, len(row.i18n))
	for _, e := range row.i18n {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lang < out[j].Lang })
	return out
}

// I18nCount returns the number of live_i18n rows for id.
func (m *MemoryStore) I18nCount(id uint32) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return 0
	}
	return len(row.i18n)
}

// FindLive implements Store.
func (m *MemoryStore) FindLive(_ context.Context, id uint32) (*Channel, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lives[id]
	if !ok {
		return nil, nil
	}
	cp := row.ch
	return &cp, nil
}

// CategoryExists implements Store.
func (m *MemoryStore) CategoryExists(_ context.Context, id uint32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.categories[id]
	return ok, nil
}

// Save implements Store. It creates (ch.ID==0) or updates the channel and, in
// one lock (v11 transaction), replaces its urls (delete-then-insert) and applies
// its i18n changes (upsert/delete only the listed languages, keep the rest).
func (m *MemoryStore) Save(_ context.Context, ch *Channel, urls []URL, i18n []I18nEntry) (*Detail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := ch.ID
	if id == 0 {
		id = m.nextID
		m.nextID++
	}

	row := &liveRow{
		ch:   *ch,
		urls: make(map[int]channels.URL, len(urls)),
		i18n: make(map[string]I18nEntry),
	}
	row.ch.ID = id

	// urls full replace: delete all, then insert the normalized rows keyed by
	// sort (the (live_id,sort) UK).
	for _, u := range urls {
		row.urls[u.Sort] = u
	}

	// i18n keep-if-absent: start from the previous rows, then apply the listed
	// upserts/deletes. A create has no previous rows.
	if prev, ok := m.lives[id]; ok {
		for lang, e := range prev.i18n {
			row.i18n[lang] = e
		}
	}
	for _, e := range i18n {
		if e.Delete {
			delete(row.i18n, e.Lang)
		} else {
			row.i18n[e.Lang] = e
		}
	}

	m.lives[id] = row
	return detailOf(row), nil
}

// Delete implements Store. It physically deletes the channels whose ids exist
// and (by removing the whole row) all their live_url/live_i18n rows, returning
// the number of deleted channels. Missing ids are ignored; duplicate ids count
// once (v11 whereIn).
func (m *MemoryStore) Delete(_ context.Context, ids []uint32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := 0
	for _, id := range ids {
		if _, ok := m.lives[id]; ok {
			delete(m.lives, id)
			deleted++
		}
	}
	return deleted, nil
}

// BatchUpdate implements Store. It applies the batch columns to the channels
// whose ids exist (missing ids ignored), mirroring v11 UPDATE ... WHERE id IN.
func (m *MemoryStore) BatchUpdate(_ context.Context, ids []uint32, set BatchSet) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		row, ok := m.lives[id]
		if !ok {
			continue
		}
		if set.Status != nil {
			row.ch.Status = *set.Status
		}
		if set.IsLocked != nil {
			row.ch.IsLocked = *set.IsLocked
		}
		if set.Sort != nil {
			row.ch.Sort = *set.Sort
		}
		if set.CateID != nil {
			row.ch.CateID = *set.CateID
		}
	}
	return nil
}

// detailOf assembles the persisted detail: the row plus urls sorted by sort ASC
// and i18n sorted by lang ASC (matching v11 LiveService::detail).
func detailOf(row *liveRow) *Detail {
	d := &Detail{Channel: row.ch}
	d.URLs = make([]URL, 0, len(row.urls))
	for _, u := range row.urls {
		d.URLs = append(d.URLs, u)
	}
	sort.Slice(d.URLs, func(i, j int) bool { return d.URLs[i].Sort < d.URLs[j].Sort })

	d.I18n = make([]I18nEntry, 0, len(row.i18n))
	for _, e := range row.i18n {
		d.I18n = append(d.I18n, e)
	}
	sort.Slice(d.I18n, func(i, j int) bool { return d.I18n[i].Lang < d.I18n[j].Lang })
	return d
}
