package market

import (
	"context"
	"sort"
	"sync"
	"time"
)

// This file provides in-memory doubles for the service's boundaries. They are
// intended for tests and local development only; they are not shared across
// processes and must not be used to persist real data.

// StaticCatalogSource is an in-memory CatalogSource that returns a fixed raw
// catalog body (still unverified) or a fixed fetch error. It counts calls so
// tests can assert "no outbound request happened" on the disabled/mock paths.
type StaticCatalogSource struct {
	raw []byte
	err FetchError

	mu    sync.Mutex
	calls int
}

// NewStaticCatalogSource returns a source serving raw. Pass a non-OK err to
// simulate an unreachable/malformed catalog.
func NewStaticCatalogSource(raw []byte, err FetchError) *StaticCatalogSource {
	return &StaticCatalogSource{raw: raw, err: err}
}

// Fetch implements CatalogSource.
func (s *StaticCatalogSource) Fetch(context.Context, string) ([]byte, FetchError) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	if s.err != FetchOK {
		return nil, s.err
	}
	return s.raw, FetchOK
}

// Calls returns the number of Fetch invocations.
func (s *StaticCatalogSource) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// MemoryRateLimiter is an in-memory fixed-window rate limiter.
type MemoryRateLimiter struct {
	mu      sync.Mutex
	windows map[string]*rateWindow
	now     func() time.Time
}

type rateWindow struct {
	start time.Time
	count int
}

// NewMemoryRateLimiter returns an empty limiter. now defaults to time.Now and
// can be replaced for deterministic tests.
func NewMemoryRateLimiter(now func() time.Time) *MemoryRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &MemoryRateLimiter{windows: make(map[string]*rateWindow), now: now}
}

// Allow implements RateLimiter: one token per key per window; false once the
// limit is reached within the window.
func (m *MemoryRateLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	w, ok := m.windows[key]
	if !ok || now.Sub(w.start) >= window {
		m.windows[key] = &rateWindow{start: now, count: 1}
		return true, nil
	}
	if w.count >= limit {
		return false, nil
	}
	w.count++
	return true, nil
}

// MemoryVersionStore is an in-memory VersionStore seeded with rows, retained
// versions, manifests and provenance records.
type MemoryVersionStore struct {
	mu       sync.RWMutex
	rows     map[string]*PluginRow
	versions map[string]map[string]*storedVersion
	now      func() time.Time
}

type storedVersion struct {
	manifest   *VersionManifest
	provenance *Provenance
}

// NewMemoryVersionStore returns an empty store. now defaults to time.Now.
func NewMemoryVersionStore(now func() time.Time) *MemoryVersionStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryVersionStore{
		rows:     make(map[string]*PluginRow),
		versions: make(map[string]map[string]*storedVersion),
		now:      now,
	}
}

// SeedRow inserts or replaces a plugin row.
func (m *MemoryVersionStore) SeedRow(row PluginRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := row
	m.rows[row.Slug] = &cp
}

// SeedVersion inserts a retained version with its manifest and provenance.
func (m *MemoryVersionStore) SeedVersion(slug, version string, manifest *VersionManifest, provenance *Provenance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.versions[slug] == nil {
		m.versions[slug] = make(map[string]*storedVersion)
	}
	m.versions[slug][version] = &storedVersion{manifest: manifest, provenance: provenance}
}

// Row implements VersionStore.
func (m *MemoryVersionStore) Row(_ context.Context, slug string) (*PluginRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.rows[slug]
	if !ok {
		return nil, nil
	}
	cp := *row
	cp.PackageHash = cloneStrPtr(row.PackageHash)
	cp.EntryClass = cloneStrPtr(row.EntryClass)
	cp.CatalogItemID = cloneStrPtr(row.CatalogItemID)
	return &cp, nil
}

// MarketRows implements VersionStore.
func (m *MemoryVersionStore) MarketRows(context.Context) ([]PluginRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PluginRow, 0)
	for _, row := range m.rows {
		if row.Source != "market" {
			continue
		}
		cp := *row
		cp.PackageHash = cloneStrPtr(row.PackageHash)
		cp.EntryClass = cloneStrPtr(row.EntryClass)
		cp.CatalogItemID = cloneStrPtr(row.CatalogItemID)
		out = append(out, cp)
	}
	return out, nil
}

// StoredVersions implements VersionStore (newest first).
func (m *MemoryVersionStore) StoredVersions(_ context.Context, slug string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	set := m.versions[slug]
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

// Manifest implements VersionStore.
func (m *MemoryVersionStore) Manifest(_ context.Context, slug, version string) (*VersionManifest, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e := m.lookup(slug, version)
	if e == nil || e.manifest == nil {
		return nil, nil
	}
	cp := *e.manifest
	cp.Hooks = append([]string(nil), e.manifest.Hooks...)
	cp.Migrations = append([]string(nil), e.manifest.Migrations...)
	return &cp, nil
}

// Provenance implements VersionStore.
func (m *MemoryVersionStore) Provenance(_ context.Context, slug, version string) (*Provenance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e := m.lookup(slug, version)
	if e == nil || e.provenance == nil {
		return nil, nil
	}
	cp := *e.provenance
	cp.CatalogItemID = cloneStrPtr(e.provenance.CatalogItemID)
	return &cp, nil
}

// Switch implements VersionStore: it moves the row's market_version pointer and
// provenance columns to the target version.
func (m *MemoryVersionStore) Switch(_ context.Context, slug, version string, upd SwitchUpdate) (*PluginRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[slug]
	if !ok {
		return nil, ErrStoreUnavailable
	}
	row.MarketVersion = version
	row.Status = upd.Status
	row.Name = upd.Name
	row.Version = upd.Version
	row.Author = upd.Author
	row.HooksSnapshot = upd.HooksSnapshot
	row.PackageHash = strPtr(upd.PackageHash)
	row.EntryClass = strPtr(upd.EntryClass)
	row.SignatureVerified = upd.SignatureVerified
	row.CatalogItemID = upd.CatalogItemID
	now := m.now()
	row.UpdatedAt = &now
	cp := *row
	return &cp, nil
}

func (m *MemoryVersionStore) lookup(slug, version string) *storedVersion {
	if m.versions[slug] == nil {
		return nil
	}
	return m.versions[slug][version]
}

// MemoryHistory is an in-memory History that keeps the events per slug.
type MemoryHistory struct {
	mu     sync.Mutex
	events map[string][]Event
	now    func() time.Time
}

// NewMemoryHistory returns an empty history. now defaults to time.Now.
func NewMemoryHistory(now func() time.Time) *MemoryHistory {
	if now == nil {
		now = time.Now
	}
	return &MemoryHistory{events: make(map[string][]Event), now: now}
}

// Record implements History.
func (m *MemoryHistory) Record(_ context.Context, slug string, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.CreatedAt.IsZero() {
		e.CreatedAt = m.now()
	}
	m.events[slug] = append(m.events[slug], e)
	return nil
}

// Recent implements History: the most recent limit events, newest first.
func (m *MemoryHistory) Recent(_ context.Context, slug string, limit int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.events[slug]
	out := make([]Event, 0, limit)
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, all[i])
	}
	return out, nil
}

// BuiltinSet is an in-memory BuiltinRegistry over a set of slugs.
type BuiltinSet map[string]struct{}

// Has implements BuiltinRegistry.
func (b BuiltinSet) Has(slug string) bool {
	_, ok := b[slug]
	return ok
}

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func strPtr(s string) *string { return &s }
