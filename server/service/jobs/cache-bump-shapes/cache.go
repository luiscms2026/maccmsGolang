package cachebumpshapes

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/redis/go-redis/v9"
)

// errNilRedisClient is returned by the RedisCache adapter when it is asked to
// operate on a nil go-redis client (fail-closed, never panic).
var errNilRedisClient = errors.New("cachebumpshapes: nil redis client")

// versionKey returns the physical Valkey key for a domain's version counter:
// <prefix>cachever:<domain>. prefix is the project/environment/site namespace
// (v11's framework-level `cmsai:`); it may be empty.
func versionKey(prefix, domain string) string {
	return prefix + "cachever:" + domain
}

// RedisCache adapts a go-redis UniversalClient to Cache. It is the production
// adapter; the integrator constructs it over the shared client (e.g.
// global.GVA_REDIS) with the same key prefix used by the content caches, so a
// bump here advances the very counter those caches read.
type RedisCache struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisCache returns a Cache backed by a go-redis UniversalClient. prefix is
// prepended to every version key and may be empty.
func NewRedisCache(client redis.UniversalClient, prefix string) *RedisCache {
	return &RedisCache{client: client, prefix: prefix}
}

// SetNX implements Cache. A nil client fails closed (returns an error), never
// panics.
func (c *RedisCache) SetNX(ctx context.Context, domain, value string) error {
	if c.client == nil {
		return errNilRedisClient
	}
	// SetNX returning false (key already exists) is not an error for
	// bumpDomain's purposes: the following Incr still advances the version
	// (v11 CacheKey::bumpDomain). Only a transport error is surfaced.
	_, err := c.client.SetNX(ctx, versionKey(c.prefix, domain), value, 0).Result()
	return err
}

// Incr implements Cache. A nil client fails closed (returns an error), never
// panics.
func (c *RedisCache) Incr(ctx context.Context, domain string) (int64, error) {
	if c.client == nil {
		return 0, errNilRedisClient
	}
	return c.client.Incr(ctx, versionKey(c.prefix, domain)).Result()
}

// MemoryCache is an in-memory Cache for tests and local development. It models
// the v11 bumpDomain write semantics faithfully: SetNX establishes 1 only when
// the domain is absent, Incr advances the counter (a missing key first reads as
// 0 then becomes 1, mirroring Valkey INCR on an absent key). It is not shared
// across processes and must not be used to persist real data.
type MemoryCache struct {
	mu  sync.Mutex
	seq map[string]int64
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{seq: make(map[string]int64)}
}

// SetNX implements Cache: it writes value (parsed as an integer) only when
// domain is absent. A present domain is left untouched and no error is
// returned (the v11 "already exists is not an error" rule).
func (c *MemoryCache) SetNX(_ context.Context, domain, value string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.seq[domain]; ok {
		return nil
	}
	v, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return err
	}
	c.seq[domain] = v
	return nil
}

// Incr implements Cache: it increments the domain counter and returns the new
// value (a missing key reads as 0 and becomes 1, mirroring Valkey INCR).
func (c *MemoryCache) Incr(_ context.Context, domain string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq[domain]++
	return c.seq[domain], nil
}

// Version returns the domain's current counter, or 0 when it was never written.
// It is a test/observation convenience (the command body never reads).
func (c *MemoryCache) Version(domain string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq[domain]
}
