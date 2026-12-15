package counter

import (
	"context"
	"sync"
	"time"
)

// MemoryCache is an in-memory VisibilityCache for tests and local development
// only. It stores each id's visibility for VisibleCacheTTL and expires entries
// lazily on Get, mirroring v11 CacheKey::put($key, $visible, 300) +
// CacheKey::get. It is not shared across processes and must not be used for
// real cache data.
type MemoryCache struct {
	mu    sync.Mutex
	items map[uint32]cacheEntry
	now   func() time.Time
}

type cacheEntry struct {
	visible   bool
	expiresAt time.Time
}

// NewMemoryCache returns an empty cache whose expiry clock is now.
func NewMemoryCache(now func() time.Time) *MemoryCache {
	return &MemoryCache{items: make(map[uint32]cacheEntry), now: now}
}

// Get implements VisibilityCache: the cached visibility and whether a
// not-yet-expired entry exists. An expired entry is dropped (found=false), so
// a cached "false" stays distinguishable from "not cached" until it expires.
func (c *MemoryCache) Get(_ context.Context, id uint32) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[id]
	if !ok {
		return false, false
	}
	if !c.now().Before(e.expiresAt) {
		delete(c.items, id)
		return false, false
	}
	return e.visible, true
}

// Set implements VisibilityCache: store id's visibility for VisibleCacheTTL.
func (c *MemoryCache) Set(_ context.Context, id uint32, visible bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[id] = cacheEntry{visible: visible, expiresAt: c.now().Add(VisibleCacheTTL)}
}
