package resourcehub

import (
	"context"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
)

// Store is the resourcehub read boundary. It materializes the collect/custom
// source sets for sourcecheck.Resolve and the catalog enrichment lookups. A
// GORM adapter implements it in production (reusing the collect / ext_provider /
// resource_site_check tables); MemoryStore backs tests and local dev. Collect
// writes go through the reused collectcfg service, not this boundary.
type Store interface {
	// Collects returns the collect rows as sourcecheck entries (url/type/appid/
	// appkey/param) — the first tier of the eligibility match.
	Collects(ctx context.Context) ([]sourcecheck.Entry, error)
	// Customs returns the ext_provider custom sites in the unified Site shape —
	// the second tier of the eligibility match and the catalog "custom" group.
	Customs(ctx context.Context) ([]Site, error)
	// FindCollectByURL returns the collect row with the given URL, or nil.
	FindCollectByURL(ctx context.Context, url string) (*collectcfg.Row, error)
	// FindCollect returns the collect row with the given id, or nil.
	FindCollect(ctx context.Context, id int64) (*collectcfg.Row, error)
	// CollectIDsByURL returns url -> collect id for the catalog enrichment.
	CollectIDsByURL(ctx context.Context, urls []string) (map[string]int64, error)
	// HealthByURL returns url -> latest health for the catalog enrichment.
	HealthByURL(ctx context.Context, urls []string) (map[string]Health, error)
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu           sync.RWMutex
	collectByURL map[string]collectcfg.Row
	collectByID  map[int64]collectcfg.Row
	customs      []Site
	health       map[string]Health
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		collectByURL: make(map[string]collectcfg.Row),
		collectByID:  make(map[int64]collectcfg.Row),
		health:       make(map[string]Health),
	}
}

// SeedCollect registers a pre-existing collect row (source set + find-by-url/id).
func (m *MemoryStore) SeedCollect(row collectcfg.Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectByURL[row.URL] = row
	m.collectByID[row.ID] = row
}

// SeedCustom registers a pre-existing custom (ext_provider) site.
func (m *MemoryStore) SeedCustom(site Site) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.customs = append(m.customs, site)
}

// SeedHealth registers a health result for a URL.
func (m *MemoryStore) SeedHealth(url string, h Health) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.health[url] = h
}

// Collects implements Store.
func (m *MemoryStore) Collects(_ context.Context) ([]sourcecheck.Entry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]sourcecheck.Entry, 0, len(m.collectByURL))
	for _, row := range m.collectByURL {
		out = append(out, sourcecheck.Entry{URL: row.URL, Type: row.Type, AppID: row.AppID, AppKey: row.AppKey, Param: row.Param})
	}
	return out, nil
}

// Customs implements Store.
func (m *MemoryStore) Customs(_ context.Context) ([]Site, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Site(nil), m.customs...), nil
}

// FindCollectByURL implements Store.
func (m *MemoryStore) FindCollectByURL(_ context.Context, url string) (*collectcfg.Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.collectByURL[url]
	if !ok {
		return nil, nil
	}
	cp := row
	return &cp, nil
}

// FindCollect implements Store.
func (m *MemoryStore) FindCollect(_ context.Context, id int64) (*collectcfg.Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.collectByID[id]
	if !ok {
		return nil, nil
	}
	cp := row
	return &cp, nil
}

// CollectIDsByURL implements Store.
func (m *MemoryStore) CollectIDsByURL(_ context.Context, urls []string) (map[string]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]int64, len(urls))
	for _, u := range urls {
		if row, ok := m.collectByURL[u]; ok {
			out[u] = row.ID
		}
	}
	return out, nil
}

// HealthByURL implements Store.
func (m *MemoryStore) HealthByURL(_ context.Context, urls []string) (map[string]Health, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]Health, len(urls))
	for _, u := range urls {
		if h, ok := m.health[u]; ok {
			out[u] = h
		}
	}
	return out, nil
}
