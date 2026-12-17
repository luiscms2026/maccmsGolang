package configpublish

import (
	"context"
	"sync"
)

// MemoryCache is a synthetic Cache for tests and local development. It holds a
// per-domain sequence counter (BumpSeq/BumpDomain, mirroring
// themedisplay.MemoryCache) and tag→keys sets (InvalidateTag, mirroring
// cachestore's tag contract). It is not shared across processes and must not be
// used for real data.
//
// Test observability: RegisterTag seeds a tag with synthetic member keys (as if
// pages had been cached under that domain), and the error-injection maps
// FailBumpDomain/FailInvalidateTag simulate a Valkey failure for the
// failure-path tests.
type MemoryCache struct {
	mu    sync.Mutex
	seq   map[string]int64
	tags  map[string]map[string]struct{}
	fails map[string]error // key "domain:<d>" or "tag:<t>" -> injected error
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{
		seq:   make(map[string]int64),
		tags:  make(map[string]map[string]struct{}),
		fails: make(map[string]error),
	}
}

// BumpSeq implements Cache.
func (c *MemoryCache) BumpSeq(_ context.Context, domain string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq[domain], nil
}

// BumpDomain implements Cache: it advances the domain's version by one and
// drops the domain's cached payload (the synthetic tag membership is unrelated
// to the domain version and is deliberately left alone, mirroring the two
// independent cache systems v11 keeps apart).
func (c *MemoryCache) BumpDomain(_ context.Context, domain string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err, ok := c.fails["domain:"+domain]; ok {
		return err
	}
	c.seq[domain]++
	return nil
}

// InvalidateTag implements Cache: it deletes every key registered under tag and
// returns the number deleted, then removes the tag set itself.
func (c *MemoryCache) InvalidateTag(_ context.Context, tag string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err, ok := c.fails["tag:"+tag]; ok {
		return 0, err
	}
	keys := c.tags[tag]
	n := len(keys)
	delete(c.tags, tag)
	return n, nil
}

// RegisterTag seeds tag with the given member keys, simulating pages already
// cached under that tag. It is a test helper only.
func (c *MemoryCache) RegisterTag(tag string, keys ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := c.tags[tag]
	if set == nil {
		set = make(map[string]struct{}, len(keys))
		c.tags[tag] = set
	}
	for _, k := range keys {
		set[k] = struct{}{}
	}
}

// FailBumpDomain makes BumpDomain return err for the given domain, simulating a
// Valkey failure on the version counter.
func (c *MemoryCache) FailBumpDomain(domain string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fails["domain:"+domain] = err
}

// FailInvalidateTag makes InvalidateTag return err for the given tag,
// simulating a Valkey failure on the page-cache invalidation.
func (c *MemoryCache) FailInvalidateTag(tag string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fails["tag:"+tag] = err
}
