package budget

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// The two Lua scripts are the single-server-command atomic counters (v11
// AiBudgetGuard::INCR_FIXED_WINDOW_LUA / INCRBY_FIXED_WINDOW_LUA): increment
// the counter and, only on the very first hit (count == the increment, i.e. a
// fresh key), set the TTL. Redis executes a script atomically, so concurrent
// calls can never overshoot the ceiling — no read-then-write race.
const (
	// incrFixedWindowLua is used when delta == 1 (INCR; EXPIRE on count == 1).
	incrFixedWindowLua = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count
`
	// incrByFixedWindowLua is used when delta != 1 (INCRBY; EXPIRE on
	// count == delta, i.e. the key was fresh before this write).
	incrByFixedWindowLua = `
local count = redis.call('INCRBY', KEYS[1], ARGV[2])
if count == tonumber(ARGV[2]) then
    redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count
`
)

// ValkeyStore is the production Store adapter over a go-redis UniversalClient
// (single node, cluster or failover). IncrBy runs the Lua script atomically on
// the server; Get reads without mutating. A Redis nil (missing key) maps to
// (0, false, nil); any other error propagates so the Service fails closed.
type ValkeyStore struct {
	client redis.UniversalClient
}

// NewValkeyStore returns a ValkeyStore over client.
func NewValkeyStore(client redis.UniversalClient) *ValkeyStore {
	return &ValkeyStore{client: client}
}

// IncrBy implements Store.
func (v *ValkeyStore) IncrBy(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	script := incrByFixedWindowLua
	if delta == 1 {
		script = incrFixedWindowLua
	}

	ttlSeconds := int64(ttl / time.Second)
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}

	// ARGV[1] = ttl seconds, ARGV[2] = delta. The INCR script ignores ARGV[2].
	return v.client.Eval(ctx, script, []string{key}, ttlSeconds, delta).Int64()
}

// Get implements Store.
func (v *ValkeyStore) Get(ctx context.Context, key string) (int64, bool, error) {
	val, err := v.client.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return val, true, nil
}
