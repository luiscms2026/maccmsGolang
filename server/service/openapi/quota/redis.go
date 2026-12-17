package quota

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// incrFixedWindowLua is the single INCR + first-hit EXPIRE fixed-window script
// (v11 SocialRateLimiter::INCR_FIXED_WINDOW_LUA verbatim). It returns the
// post-INCR count so the caller compares against the threshold in-process; the
// first hit of a window sets the key TTL. The same script serves the rate-limit
// counter and the two quota counters — only the domain and TTL differ.
//
// It is intentionally the same script the social/ratelimit package keeps
// unexported; exporting that primitive for shared reuse is a later refactor
// (the delivery record's P2 note), not done here because this slice may only
// write under service/openapi/quota.
const incrFixedWindowLua = `local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count`

// RedisStore adapts a go-redis client to the Store contract. IncrementFixedWindow
// maps to a single Eval of incrFixedWindowLua, which emits one atomic
// INCR + first-hit EXPIRE (no read-then-write race) — satisfying spec §A3's
// "单条 Lua INCR + 首次 EXPIRE 固定窗口". Peek is GET with an absent key folded
// to 0; TTL is the key's remaining TTL (0 for an absent key).
type RedisStore struct {
	client redis.UniversalClient
}

// NewRedisStore returns a RedisStore over the given client. The caller wires
// global.GVA_REDIS (or a named Valkey connection) here.
func NewRedisStore(client redis.UniversalClient) *RedisStore {
	return &RedisStore{client: client}
}

// IncrementFixedWindow implements Store: one Eval of the INCR + first-hit
// EXPIRE Lua script.
func (s *RedisStore) IncrementFixedWindow(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	return s.eval(ctx, key, int(ttl/time.Second))
}

// Peek implements Store: GET with an absent key folded to 0 (v11 peek's `?? 0`).
func (s *RedisStore) Peek(ctx context.Context, key string) (int64, error) {
	n, err := s.client.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

// TTL implements Store: the key's remaining TTL, or 0 when absent/persistent.
func (s *RedisStore) TTL(ctx context.Context, key string) (time.Duration, error) {
	d, err := s.client.TTL(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, nil
	}
	return d, nil
}

// eval runs the INCR Lua script and decodes the integer result. go-redis returns
// a Lua integer as int64; the string/int fallbacks mirror the social/ratelimit
// adapter's defensive decoding.
func (s *RedisStore) eval(ctx context.Context, key string, ttlSec int) (int64, error) {
	res, err := s.client.Eval(ctx, incrFixedWindowLua, []string{key}, ttlSec).Result()
	if err != nil {
		return 0, err
	}
	switch n := res.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case string:
		v, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("openapi/quota: eval returned non-integer %q", n)
		}
		return v, nil
	default:
		return 0, fmt.Errorf("openapi/quota: eval returned %T (%v), want integer", res, res)
	}
}
