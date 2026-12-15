package themedisplay

import (
	"context"
	"sync"
	"time"
)

// MemoryCache is an in-memory Cache for tests and local development. It mirrors
// the v11 CacheKey semantics this slice relies on: a per-domain sequence
// counter (BumpSeq) and a whole-domain invalidation (BumpDomain increments the
// sequence and drops the domain's cached payload). It is not shared across
// processes and must not be used for real data.
type MemoryCache struct {
	mu   sync.Mutex
	seq  map[string]int64
	data map[string][]byte
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{
		seq:  make(map[string]int64),
		data: make(map[string][]byte),
	}
}

// BumpSeq implements Cache.
func (c *MemoryCache) BumpSeq(_ context.Context, domain string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq[domain], nil
}

// BumpDomain implements Cache.
func (c *MemoryCache) BumpDomain(_ context.Context, domain string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq[domain]++
	delete(c.data, domain)
	return nil
}

// Get implements Cache.
func (c *MemoryCache) Get(_ context.Context, domain, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.data[domain]
	if !ok {
		return nil, false, nil
	}
	cp := make([]byte, len(v))
	copy(cp, v)
	return cp, true, nil
}

// Set implements Cache (TTL is ignored by the in-memory fake; a real Valkey
// adapter applies it).
func (c *MemoryCache) Set(_ context.Context, domain, key string, payload []byte, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make([]byte, len(payload))
	copy(cp, payload)
	c.data[domain] = cp
	return nil
}
