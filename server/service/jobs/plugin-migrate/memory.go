package pluginmigrate

import (
	"context"
	"sort"
	"sync"
)

// MemoryRegistry is a synthetic Registry for tests and local development.
type MemoryRegistry struct {
	known map[string]bool
}

// NewMemoryRegistry returns a registry that knows the given slugs.
func NewMemoryRegistry(slugs ...string) *MemoryRegistry {
	r := &MemoryRegistry{known: make(map[string]bool, len(slugs))}
	for _, s := range slugs {
		r.known[s] = true
	}
	return r
}

// Has implements Registry.
func (r *MemoryRegistry) Has(slug string) bool { return r.known[slug] }

// MemoryStore is an in-memory Store for tests. It tracks the installed built-in
// slugs and their installation state.
type MemoryStore struct {
	mu        sync.RWMutex
	installed map[string]bool
}

// NewMemoryStore returns a store with the given slugs marked installed.
func NewMemoryStore(installedSlugs ...string) *MemoryStore {
	s := &MemoryStore{installed: make(map[string]bool, len(installedSlugs))}
	for _, slug := range installedSlugs {
		s.installed[slug] = true
	}
	return s
}

// InstalledBuiltinSlugs implements Store: the installed slugs, sorted ascending.
func (s *MemoryStore) InstalledBuiltinSlugs(context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.installed))
	for slug, on := range s.installed {
		if on {
			out = append(out, slug)
		}
	}
	sort.Strings(out)
	return out, nil
}

// IsInstalled implements Store.
func (s *MemoryStore) IsInstalled(_ context.Context, slug string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.installed[slug], nil
}

// MemoryMigrator is an in-memory Migrator for tests. Each slug carries a list of
// "known" migration versions and an optional error to inject on MigrateUp /
// PendingVersions. MigrateUp records the applied versions so a re-run returns an
// empty list (idempotent), exactly like the real ledger-backed runner.
type MemoryMigrator struct {
	mu       sync.Mutex
	versions map[string][]int64
	applied  map[string]map[int64]bool
	failUp   map[string]error
	failPend map[string]error
}

// NewMemoryMigrator returns a migrator seeded with the given per-slug migration
// version lists.
func NewMemoryMigrator(versions map[string][]int64) *MemoryMigrator {
	m := &MemoryMigrator{
		versions: make(map[string][]int64, len(versions)),
		applied:  make(map[string]map[int64]bool),
		failUp:   map[string]error{},
		failPend: map[string]error{},
	}
	for slug, vs := range versions {
		m.versions[slug] = append([]int64(nil), vs...)
	}
	return m
}

// FailMigrateUp makes MigrateUp return err for slug.
func (m *MemoryMigrator) FailMigrateUp(slug string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failUp[slug] = err
}

// FailPending makes PendingVersions return err for slug.
func (m *MemoryMigrator) FailPending(slug string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPend[slug] = err
}

// Applied returns the versions recorded as applied for slug (ascending).
func (m *MemoryMigrator) Applied(slug string) []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.applied[slug]
	out := make([]int64, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// MigrateUp implements Migrator: applies the not-yet-applied versions (ascending)
// and returns them. It returns the injected failure when set.
func (m *MemoryMigrator) MigrateUp(_ context.Context, slug string) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failUp[slug]; err != nil {
		return nil, err
	}
	if m.applied[slug] == nil {
		m.applied[slug] = map[int64]bool{}
	}
	var done []int64
	for _, v := range m.versions[slug] {
		if m.applied[slug][v] {
			continue
		}
		m.applied[slug][v] = true
		done = append(done, v)
	}
	sort.Slice(done, func(i, j int) bool { return done[i] < done[j] })
	return done, nil
}

// PendingVersions implements Migrator: returns the not-yet-applied versions
// (ascending), read-only. It returns the injected failure when set.
func (m *MemoryMigrator) PendingVersions(_ context.Context, slug string) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failPend[slug]; err != nil {
		return nil, err
	}
	applied := m.applied[slug]
	var pending []int64
	for _, v := range m.versions[slug] {
		if !applied[v] {
			pending = append(pending, v)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i] < pending[j] })
	return pending, nil
}
