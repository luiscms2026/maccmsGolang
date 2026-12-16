package publiccategory

import (
	"context"
	"sync"
	"time"
)

// MemoryCache is an in-memory Cache for tests and local development only. It
// stores each (page, perPage) result for CacheTTL and expires entries lazily on
// Get, mirroring v11 CacheKey::put($key, $result, 300) + CacheKey::get. It is
// not shared across processes and must not be used for real cache data.
type MemoryCache struct {
	mu    sync.Mutex
	items map[listCacheKey]cacheEntry
	now   func() time.Time
}

// listCacheKey is the (page, perPage) pair that keys a cached page.
type listCacheKey struct {
	page    int
	perPage int
}

type cacheEntry struct {
	page      PublicCategoryPage
	expiresAt time.Time
}

// NewMemoryCache returns an empty cache whose expiry clock is now. A nil now
// defaults to time.Now.
func NewMemoryCache(now func() time.Time) *MemoryCache {
	if now == nil {
		now = time.Now
	}
	return &MemoryCache{items: make(map[listCacheKey]cacheEntry), now: now}
}

// Get implements Cache: the cached page and whether a not-yet-expired entry
// exists. An expired entry is dropped (found=false), so a cached empty page
// stays distinguishable from "not cached" until it expires.
func (c *MemoryCache) Get(_ context.Context, page, perPage int) (*PublicCategoryPage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := listCacheKey{page: page, perPage: perPage}
	e, ok := c.items[k]
	if !ok {
		return nil, false
	}
	if !c.now().Before(e.expiresAt) {
		delete(c.items, k)
		return nil, false
	}
	cp := e.page
	cp.Items = append([]PublicCategory(nil), e.page.Items...)
	return &cp, true
}

// Set implements Cache: store the page for CacheTTL.
func (c *MemoryCache) Set(_ context.Context, page, perPage int, value PublicCategoryPage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value.Items = append([]PublicCategory(nil), value.Items...)
	c.items[listCacheKey{page: page, perPage: perPage}] = cacheEntry{
		page:      value,
		expiresAt: c.now().Add(CacheTTL),
	}
}

// Len returns the number of live (not yet expired) cached entries. It is a test
// assertion helper.
func (c *MemoryCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for k, e := range c.items {
		if c.now().Before(e.expiresAt) {
			n++
		} else {
			delete(c.items, k)
		}
	}
	return n
}
