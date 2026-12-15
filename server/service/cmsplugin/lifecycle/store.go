package lifecycle

import (
	"context"
	"sync"
	"time"
)

// Row is the minimal view of a `plugin` table row needed by the lifecycle
// state machine: identity (slug), the lifecycle status, the hooks snapshot and
// the two timestamps. The market-only columns (source/market_version/etc.) are
// out of scope for the built-in plugins this package manages.
type Row struct {
	ID          int64
	Slug        string
	Name        string
	Version     string
	Author      string
	Status      Status
	HooksJSON   string
	InstalledAt *time.Time
	UpdatedAt   *time.Time
}

// Store is the persistence boundary for the lifecycle state machine. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// FindBySlug returns the row for slug, or nil when it does not exist.
	FindBySlug(ctx context.Context, slug string) (*Row, error)
	// Save inserts a brand-new row or replaces the existing row with the same
	// slug, returning the persisted row. Implementations preserve the existing
	// row's ID on update.
	Save(ctx context.Context, row *Row) (*Row, error)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	bySlug map[string]*Row
	byID   map[int64]*Row
	next   int64
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Row) *MemoryStore {
	m := &MemoryStore{
		bySlug: make(map[string]*Row),
		byID:   make(map[int64]*Row),
		next:   1,
	}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r Row) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
	m.bySlug[cp.Slug] = &cp
}

// FindBySlug implements Store.
func (m *MemoryStore) FindBySlug(_ context.Context, slug string) (*Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r, ok := m.bySlug[slug]; ok {
		return cloneRow(r), nil
	}
	return nil, nil
}

// Save implements Store. A row with ID 0 is inserted with the next assigned id;
// a row whose slug already exists replaces it (preserving the existing id).
func (m *MemoryStore) Save(_ context.Context, row *Row) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *row
	if existing, ok := m.bySlug[row.Slug]; ok {
		cp.ID = existing.ID
		m.byID[cp.ID] = &cp
		m.bySlug[row.Slug] = &cp
		return cloneRow(&cp), nil
	}
	cp.ID = m.next
	m.next++
	m.byID[cp.ID] = &cp
	m.bySlug[row.Slug] = &cp
	return cloneRow(&cp), nil
}

func cloneRow(r *Row) *Row {
	cp := *r
	cp.InstalledAt = cloneTime(r.InstalledAt)
	cp.UpdatedAt = cloneTime(r.UpdatedAt)
	return &cp
}
