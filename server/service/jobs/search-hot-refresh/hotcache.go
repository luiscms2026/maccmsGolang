package searchhotrefresh

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
)

// hotDomain is the cache-version domain invalidated by search:hot-refresh (v11
// CacheKey::bumpDomain('search_hot')). The hot-words aggregate cache key is
// `search_hot:v<ver>:_:<limit>:<days>`; bumping this version makes the next
// hotWords() re-aggregate from the now-flushed search_query_log table.
const hotDomain = "search_hot"

// versionPrefix mirrors v11 CacheKey::VERSION_PREFIX ('cachever:'): the Valkey
// counter key is `cachever:<domain>`, prefixed by the caller's global key
// prefix.
const versionPrefix = "cachever:"

// Cache is the narrow Valkey surface the hot-cache invalidation needs: SETNX
// (establish the version baseline) and INCR (advance it). It is a fixed
// runtime signal key, not a content cache, and carries no DEL/FLUSH so a
// mis-wired invalidation cannot clear unrelated keys.
type Cache interface {
	SetNX(ctx context.Context, key, value string) error
	Incr(ctx context.Context, key string) (int64, error)
}

// SearchHotCache invalidates the search_hot cache domain, implementing
// querylog.HotCache. It mirrors CacheKey::bumpDomain('search_hot'): SETNX the
// version key to 1 (baseline, idempotent) then INCR, so a bump always yields a
// version >= 2 and can never equal the "missing = 1" default. A nil Cache is a
// no-op (no Valkey wired), matching the sites.WhitelistCache nil-cache
// convention.
type SearchHotCache struct {
	cache  Cache
	prefix string
}

// NewSearchHotCache returns a SearchHotCache. prefix is the global Valkey key
// prefix (v11's framework-level `cmsai:`); it may be empty.
func NewSearchHotCache(cache Cache, prefix string) *SearchHotCache {
	return &SearchHotCache{cache: cache, prefix: prefix}
}

func (c *SearchHotCache) versionKey() string {
	return c.prefix + versionPrefix + hotDomain
}

// Invalidate bumps the search_hot cache version (SETNX 1 + INCR). A nil cache
// is a no-op; a real failure is propagated (v11 bumpDomain is a write path that
// does not swallow errors — the querylog.Refresher is the layer that chooses to
// swallow the invalidation failure after a committed flush).
func (c *SearchHotCache) Invalidate(ctx context.Context) error {
	if c.cache == nil {
		return nil
	}
	if err := c.cache.SetNX(ctx, c.versionKey(), "1"); err != nil {
		return err
	}
	_, err := c.cache.Incr(ctx, c.versionKey())
	return err
}

// RedisCache adapts a go-redis command surface to Cache. It is the production
// adapter; tests use an in-memory fake.
type RedisCache struct {
	client redis.Cmdable
}

// NewRedisCache returns a Cache backed by a go-redis command surface. A nil
// command surface fails closed on first use (errNilRedisClient) rather than
// panicking.
func NewRedisCache(client redis.Cmdable) *RedisCache {
	return &RedisCache{client: client}
}

// errNilRedisClient is returned by RedisCache when it wraps a nil command
// surface (a mis-wired production adapter fails closed, never panics).
var errNilRedisClient = errors.New("search:hot-refresh: nil redis client")

// SetNX implements Cache. SetNX returning false (key already exists) is not an
// error for bumpDomain's purposes: the following INCR still advances the
// version.
func (c *RedisCache) SetNX(ctx context.Context, key, value string) error {
	if c.client == nil {
		return errNilRedisClient
	}
	_, err := c.client.SetNX(ctx, key, value, 0).Result()
	return err
}

// Incr implements Cache.
func (c *RedisCache) Incr(ctx context.Context, key string) (int64, error) {
	if c.client == nil {
		return 0, errNilRedisClient
	}
	return c.client.Incr(ctx, key).Result()
}
