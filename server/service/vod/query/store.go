package query

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
)

// Store is the read-only persistence boundary for the admin film list/detail/
// posters slice. The integrator implements it with GORM (pushing the filter,
// sort and pagination into SQL where it matters); tests and local development
// use MemoryStore.
//
// List returns every main-table row — recycled and not — so the service can
// apply the recycle scope and the filter whitelist in Go (the same
// test-without-storage pattern as service/vod/contentquality). A GORM adapter
// may narrow List, but must keep the recycle scope out of it so recycle=true
// can still read recycle-bin rows.
type Store interface {
	// List returns every vod main-table row, in no particular order.
	List(ctx context.Context) ([]entity.Vod, error)

	// Parts returns the split-table rows for the given vod ids, batched (one
	// query per table). The service uses it for the cross-table filters
	// (has_play/player/downer/server/url/wd), the list play_flags, and the
	// detail assembly.
	Parts(ctx context.Context, vodIDs []uint32) (*Parts, error)

	// Find returns one vod main-table row by id — including recycled rows (the
	// v11 detail read must see recycle-bin rows) — or nil when it does not
	// exist.
	Find(ctx context.Context, id uint32) (*entity.Vod, error)
}

// Parts bundles the seven split tables keyed by vod id. Maps hold nil for an id
// with no rows.
type Parts struct {
	PlaySources map[uint32][]entity.VodPlaySource
	PlayURLs    map[uint32][]entity.VodPlayURL
	DownSources map[uint32][]entity.VodDownSource
	DownURLs    map[uint32][]entity.VodDownURL
	Persons     map[uint32][]entity.VodPerson
	Plots       map[uint32][]entity.VodPlot
	I18n        map[uint32][]entity.VodI18n
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu          sync.RWMutex
	vods        map[uint32]entity.Vod
	playSources map[uint32][]entity.VodPlaySource
	playURLs    map[uint32][]entity.VodPlayURL
	downSources map[uint32][]entity.VodDownSource
	downURLs    map[uint32][]entity.VodDownURL
	persons     map[uint32][]entity.VodPerson
	plots       map[uint32][]entity.VodPlot
	i18n        map[uint32][]entity.VodI18n
	err         error
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		vods:        map[uint32]entity.Vod{},
		playSources: map[uint32][]entity.VodPlaySource{},
		playURLs:    map[uint32][]entity.VodPlayURL{},
		downSources: map[uint32][]entity.VodDownSource{},
		downURLs:    map[uint32][]entity.VodDownURL{},
		persons:     map[uint32][]entity.VodPerson{},
		plots:       map[uint32][]entity.VodPlot{},
		i18n:        map[uint32][]entity.VodI18n{},
	}
}

// SeedVod upserts one vod main-table row.
func (m *MemoryStore) SeedVod(v entity.Vod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vods[v.ID] = v
}

// SeedPlaySource appends one vod_play_source row.
func (m *MemoryStore) SeedPlaySource(v entity.VodPlaySource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playSources[v.VodID] = append(m.playSources[v.VodID], v)
}

// SeedPlayURL appends one vod_play_url row.
func (m *MemoryStore) SeedPlayURL(v entity.VodPlayURL) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playURLs[v.VodID] = append(m.playURLs[v.VodID], v)
}

// SeedDownSource appends one vod_down_source row.
func (m *MemoryStore) SeedDownSource(v entity.VodDownSource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downSources[v.VodID] = append(m.downSources[v.VodID], v)
}

// SeedDownURL appends one vod_down_url row.
func (m *MemoryStore) SeedDownURL(v entity.VodDownURL) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downURLs[v.VodID] = append(m.downURLs[v.VodID], v)
}

// SeedPerson appends one vod_person row.
func (m *MemoryStore) SeedPerson(v entity.VodPerson) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.persons[v.VodID] = append(m.persons[v.VodID], v)
}

// SeedPlot appends one vod_plot row.
func (m *MemoryStore) SeedPlot(v entity.VodPlot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plots[v.VodID] = append(m.plots[v.VodID], v)
}

// SeedI18n appends one vod_i18n row.
func (m *MemoryStore) SeedI18n(v entity.VodI18n) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.i18n[v.VodID] = append(m.i18n[v.VodID], v)
}

// SetError makes every subsequent read return err. Pass nil to clear.
func (m *MemoryStore) SetError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

// List implements Store: every vod row, sorted by id for determinism.
func (m *MemoryStore) List(_ context.Context) ([]entity.Vod, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	out := make([]entity.Vod, 0, len(m.vods))
	for _, v := range m.vods {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id uint32) (*entity.Vod, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	if v, ok := m.vods[id]; ok {
		cp := v
		return &cp, nil
	}
	return nil, nil
}

// Parts implements Store. It returns the split-table rows for exactly the
// requested ids (a requested id with no rows yields an empty, present slice).
func (m *MemoryStore) Parts(_ context.Context, vodIDs []uint32) (*Parts, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	p := &Parts{
		PlaySources: make(map[uint32][]entity.VodPlaySource, len(vodIDs)),
		PlayURLs:    make(map[uint32][]entity.VodPlayURL, len(vodIDs)),
		DownSources: make(map[uint32][]entity.VodDownSource, len(vodIDs)),
		DownURLs:    make(map[uint32][]entity.VodDownURL, len(vodIDs)),
		Persons:     make(map[uint32][]entity.VodPerson, len(vodIDs)),
		Plots:       make(map[uint32][]entity.VodPlot, len(vodIDs)),
		I18n:        make(map[uint32][]entity.VodI18n, len(vodIDs)),
	}
	for _, id := range vodIDs {
		p.PlaySources[id] = copySlice(m.playSources[id])
		p.PlayURLs[id] = copySlice(m.playURLs[id])
		p.DownSources[id] = copySlice(m.downSources[id])
		p.DownURLs[id] = copySlice(m.downURLs[id])
		p.Persons[id] = copySlice(m.persons[id])
		p.Plots[id] = copySlice(m.plots[id])
		p.I18n[id] = copySlice(m.i18n[id])
	}
	return p, nil
}

func copySlice[T any](in []T) []T {
	if len(in) == 0 {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}
