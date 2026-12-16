package recommendflow

import (
	"context"
	"encoding/json"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
	"github.com/redis/go-redis/v9"
)

// RedisCache adapts a go-redis client to the Cache interface (v11
// CacheKey::get/put over Valkey). Items are stored as a JSON array of
// recommend.Item; a redis.Nil / unmarshal failure is reported as a miss
// (found=false) so the orchestrator degrades to a direct compute. The
// integrator constructs it over the shared client with the
// project/environment/site key prefix.
type RedisCache struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisCache returns a Cache backed by client; prefix is prepended to every
// key (the project/environment/site namespace) and may be empty.
func NewRedisCache(client redis.UniversalClient, prefix string) *RedisCache {
	return &RedisCache{client: client, prefix: prefix}
}

// Get implements Cache: it reads key and decodes the JSON item array. A miss
// (redis.Nil), a decode failure, or a connection failure are all reported as
// found=false so the caller recomputes (v11 get() "未命中→查库").
func (r *RedisCache) Get(ctx context.Context, key string) ([]recommend.Item, bool, error) {
	raw, err := r.client.Get(ctx, r.prefix+key).Result()
	if err != nil {
		// redis.Nil (absent) and any failure both mean "miss" to the caller;
		// the error is still surfaced so callers CAN distinguish a degraded
		// miss, but the orchestrator treats both identically.
		return nil, false, err
	}
	var items []recommend.Item
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, false, nil
	}
	return items, true, nil
}

// Set implements Cache: it writes the JSON item array with the given TTL.
func (r *RedisCache) Set(ctx context.Context, key string, items []recommend.Item, ttl time.Duration) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return r.client.Set(ctx, r.prefix+key, raw, ttl).Err()
}

// RedisVersion adapts a go-redis client to the Version interface (v11
// CacheKey::currentVersion). The version key is "cachever:<domain>"; a missing
// or non-numeric value reads as the safe baseline 1.
type RedisVersion struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisVersion returns a Version backed by client; prefix is prepended to
// every version key (the project/environment/site namespace).
func NewRedisVersion(client redis.UniversalClient, prefix string) *RedisVersion {
	return &RedisVersion{client: client, prefix: prefix}
}

// Version implements Version: it GETs the domain version counter, returning 1
// for a missing key, a non-numeric value, or any read failure (v11
// currentVersion safe baseline; the read path never writes back).
func (r *RedisVersion) Version(ctx context.Context, domain string) (int64, error) {
	raw, err := r.client.Get(ctx, r.prefix+"cachever:"+domain).Result()
	if err != nil {
		return 1, nil
	}
	return parseVersion(raw), nil
}

// parseVersion decodes the version string, returning 1 for an empty or
// non-numeric value (v11 `is_numeric($value) ? (int) $value : 1`).
func parseVersion(raw string) int64 {
	if raw == "" {
		return 1
	}
	var ver int64
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < '0' || c > '9' {
			return 1
		}
		ver = ver*10 + int64(c-'0')
	}
	return ver
}

// RedisRateStore adapts a go-redis client to the RateStore interface (v11
// SocialRateLimiter INCR+EXPIRE Lua + TTL).
type RedisRateStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisRateStore returns a RateStore backed by client; prefix is prepended
// to every counter key (the project/environment/site namespace).
func NewRedisRateStore(client redis.UniversalClient, prefix string) *RedisRateStore {
	return &RedisRateStore{client: client, prefix: prefix}
}

// incrementFixedWindowLua mirrors v11 SocialRateLimiter::INCR_FIXED_WINDOW_LUA:
// INCR the key; on the first increment set EXPIRE window; return the count.
const incrementFixedWindowLua = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count
`

// IncrementFixedWindow implements RateStore: it runs the INCR+EXPIRE Lua and
// returns the new count.
func (r *RedisRateStore) IncrementFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	return r.client.Eval(ctx, incrementFixedWindowLua, []string{r.prefix + key}, int64(window/time.Second)).Int64()
}

// TTL implements RateStore: it returns the key's remaining TTL, falling back to
// the full window when the key is absent (redis.Nil) or the read fails (v11
// SocialRateLimiter::ttl).
func (r *RedisRateStore) TTL(ctx context.Context, key string, window time.Duration) time.Duration {
	d, err := r.client.TTL(ctx, r.prefix+key).Result()
	if err != nil || d <= 0 {
		return window
	}
	return d
}
