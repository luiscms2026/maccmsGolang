package spec

import (
	"context"
	"sync"
	"time"
)

// Cache is the document-cache boundary consumed by both services. The two
// public documents are derived from a single embedded contract and only change
// when the release changes, so they are cached in Valkey with a fixed TTL (v11
// OpenApiSpecService::CACHE_TTL_SECONDS = 3600) and need no precise
// invalidation — neither document has a write path.
//
// The contract mirroring v11:
//   - A read failure is treated as a miss: the service re-parses the embedded
//     source and serves the fresh document WITHOUT write-back (v11 阶段 19V-2
//     降级: 公开文档端点不能因为缓存基础设施故障而 500，且缓存已知不可用故不
//     回写).
//   - A genuine miss is parsed and written back (normal caching path).
//   - A write failure is non-fatal: the document is correct, just not cached.
type Cache interface {
	// Get returns the cached document and whether it was present. A non-nil
	// error (e.g. Valkey unavailable) is reported separately from ok=false so
	// the service can distinguish "miss" (write back after build) from
	// "failure" (build and serve, but do not write back).
	Get(ctx context.Context, key string) (map[string]any, bool, error)
	// Put stores the document for ttl. A non-nil error is non-fatal for the
	// caller; the service drops the write and returns the fresh document.
	Put(ctx context.Context, key string, doc map[string]any, ttl time.Duration) error
}

// noopCache is the nil-Cache fallback: always a miss, never caches. It keeps
// both services correct (always re-parse) without any cache.
type noopCache struct{}

func (noopCache) Get(context.Context, string) (map[string]any, bool, error) {
	return nil, false, nil
}

func (noopCache) Put(context.Context, string, map[string]any, time.Duration) error {
	return nil
}

// MemoryCache is an in-memory Cache for tests and local development. It is not
// shared across processes and must not be used to cache real documents. It
// deliberately ignores TTL (entries stay fresh until overwritten), which is the
// correct test-helper semantics; the production RedisStore enforces the TTL via
// SET … EX. The stored map is returned by reference; treat the returned
// document as read-only (both services already do — the document is immutable
// within a release).
type MemoryCache struct {
	mu    sync.RWMutex
	byKey map[string]entry
}

type entry struct {
	doc map[string]any
	ttl time.Duration
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{byKey: make(map[string]entry)}
}

// Get implements Cache.
func (m *MemoryCache) Get(_ context.Context, key string) (map[string]any, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.byKey[key]
	if !ok {
		return nil, false, nil
	}
	return e.doc, true, nil
}

// Put implements Cache.
func (m *MemoryCache) Put(_ context.Context, key string, doc map[string]any, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byKey[key] = entry{doc: doc, ttl: ttl}
	return nil
}

// Len returns the number of cached entries (test/debug helper).
func (m *MemoryCache) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byKey)
}
