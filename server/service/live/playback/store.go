package playback

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// Source is one resolved upstream live_url line, for server-side use only. It
// carries the upstream URL, which is why it never crosses the player boundary:
// PlaybackSource (the player-facing shape) has no URL field.
type Source struct {
	Sort     int
	Quality  string
	Protocol string
	URL      string
}

// Seed is one live channel for shaping the store before a test: its
// visibility status and its live_url lines. Lines are keyed by Sort.
type Seed struct {
	LiveID uint32
	Status visibility.Status
	URLs   []Source
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// also satisfies visibility.Store (FindStatus) so one fixture can back both the
// injected visibility.Service and this package's Service.
type MemoryStore struct {
	mu    sync.RWMutex
	lines map[uint32]*memoryLine
}

type memoryLine struct {
	status visibility.Status
	urls   map[int]Source
}

// NewMemoryStore returns an in-memory store seeded with the given channels. A
// nil seed yields an empty store.
func NewMemoryStore(seeds []Seed) *MemoryStore {
	m := &MemoryStore{lines: make(map[uint32]*memoryLine, len(seeds))}
	for _, s := range seeds {
		m.seed(s)
	}
	return m
}

func (m *MemoryStore) seed(s Seed) {
	row := &memoryLine{
		status: s.Status,
		urls:   make(map[int]Source, len(s.URLs)),
	}
	for _, u := range s.URLs {
		row.urls[u.Sort] = u
	}
	m.lines[s.LiveID] = row
}

// Seed adds (or overwrites) one channel; a test/dev helper for shaping rows.
func (m *MemoryStore) Seed(s Seed) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seed(s)
}

// FindStatus implements visibility.Store: it returns the channel's status and
// whether a row with that id exists.
func (m *MemoryStore) FindStatus(_ context.Context, id uint32) (visibility.Status, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lines[id]
	if !ok {
		return visibility.StatusDisabled, false, nil
	}
	return row.status, true, nil
}

// ResolveSource implements Store: it returns the live_url line for
// (liveID, sort), or (nil, nil) when the channel or the sort has no line.
func (m *MemoryStore) ResolveSource(_ context.Context, liveID uint32, sortVal int) (*Source, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lines[liveID]
	if !ok {
		return nil, nil
	}
	src, ok := row.urls[sortVal]
	if !ok {
		return nil, nil
	}
	cp := src
	return &cp, nil
}

// Lines returns the channel's lines ordered by sort ASC (for test assertions).
func (m *MemoryStore) Lines(liveID uint32) []Source {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.lines[liveID]
	if !ok {
		return nil
	}
	out := make([]Source, 0, len(row.urls))
	for _, u := range row.urls {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sort < out[j].Sort })
	return out
}
