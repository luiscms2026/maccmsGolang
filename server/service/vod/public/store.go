package public

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
)

// Store is the read-only persistence boundary for the public vod list/detail
// slice. The integrator implements it with GORM (pushing the visibility
// predicate, filters, sort and pagination into SQL where it matters); tests and
// local development use MemoryStore.
//
// List returns every main-table row — any status, recycled or not — so the
// service applies the public visibility predicate (status==1 AND recycled_at
// IS NULL) and the filter whitelist in Go (the same test-without-storage
// pattern as service/vod/query and service/vod/contentquality). A GORM adapter
// may narrow List, but must keep the visibility predicate out of it so the
// service's Visible gate stays the single source of truth.
type Store interface {
	// List returns every vod main-table row, in no particular order.
	List(ctx context.Context) ([]entity.Vod, error)

	// Parts returns the persons/plots/i18n split-table rows for the given vod
	// ids, batched (one query per table). The service uses them for the
	// wd/actor/director filters and the detail i18n/person enrichment.
	Parts(ctx context.Context, vodIDs []uint32) (*Parts, error)

	// Find returns one vod main-table row by id — any status, recycled or not —
	// or nil when it does not exist. The service applies the public visibility
	// gate (an invisible or missing row both yield ErrNotFound).
	Find(ctx context.Context, id uint32) (*entity.Vod, error)
}

// Parts bundles the three split tables the public read enriches, keyed by vod
// id. Maps hold nil for an id with no rows.
type Parts struct {
	Persons map[uint32][]entity.VodPerson
	Plots   map[uint32][]entity.VodPlot
	I18n    map[uint32][]entity.VodI18n
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu      sync.RWMutex
	vods    map[uint32]entity.Vod
	persons map[uint32][]entity.VodPerson
	plots   map[uint32][]entity.VodPlot
	i18n    map[uint32][]entity.VodI18n
	err     error
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		vods:    map[uint32]entity.Vod{},
		persons: map[uint32][]entity.VodPerson{},
		plots:   map[uint32][]entity.VodPlot{},
		i18n:    map[uint32][]entity.VodI18n{},
	}
}

// SeedVod upserts one vod main-table row.
func (m *MemoryStore) SeedVod(v entity.Vod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vods[v.ID] = v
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
		Persons: make(map[uint32][]entity.VodPerson, len(vodIDs)),
		Plots:   make(map[uint32][]entity.VodPlot, len(vodIDs)),
		I18n:    make(map[uint32][]entity.VodI18n, len(vodIDs)),
	}
	for _, id := range vodIDs {
		p.Persons[id] = copyPersons(m.persons[id])
		p.Plots[id] = copyPlots(m.plots[id])
		p.I18n[id] = copyI18n(m.i18n[id])
	}
	return p, nil
}

func copyPersons(in []entity.VodPerson) []entity.VodPerson {
	if len(in) == 0 {
		return nil
	}
	out := make([]entity.VodPerson, len(in))
	copy(out, in)
	return out
}

func copyPlots(in []entity.VodPlot) []entity.VodPlot {
	if len(in) == 0 {
		return nil
	}
	out := make([]entity.VodPlot, len(in))
	copy(out, in)
	return out
}

func copyI18n(in []entity.VodI18n) []entity.VodI18n {
	if len(in) == 0 {
		return nil
	}
	out := make([]entity.VodI18n, len(in))
	copy(out, in)
	return out
}
