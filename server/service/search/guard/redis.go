package guard

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore adapts a go-redis client to the Store interface. It is the
// production Valkey wiring for the rate limit + dedupe Eval; the integrator
// constructs it over the shared client (e.g. global.GVA_REDIS) with the
// project/environment/site key prefix.
type RedisStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisStore returns a Store backed by client. prefix is prepended to every
// non-empty key (the project/environment/site namespace); an empty key stays
// empty so the Lua script's "skip this dimension" branch is preserved.
func NewRedisStore(client redis.UniversalClient, prefix string) *RedisStore {
	return &RedisStore{client: client, prefix: prefix}
}

func (store *RedisStore) AllowWebSearch(ctx context.Context, userID int64, ip string, seconds int) bool {
	if seconds <= 0 {
		return true
	}
	if store == nil || store.client == nil {
		return false
	}
	key := store.prefix + "search-web-cooldown:" + sha256Hex(identity(userID, ip))
	args := redis.SetArgs{Get: true, TTL: time.Duration(seconds) * time.Second}
	return store.client.SetArgs(ctx, key, "1", args).Err() == redis.Nil
}

// Eval implements Store by running rateLua through go-redis and decoding the
// two-element array result into []int64.
func (r *RedisStore) Eval(ctx context.Context, script string, keys []string, args ...any) ([]int64, error) {
	prefixed := make([]string, len(keys))
	for i, k := range keys {
		if k == "" {
			prefixed[i] = ""
			continue
		}
		prefixed[i] = r.prefix + k
	}
	res, err := r.client.Eval(ctx, script, prefixed, args...).Result()
	if err != nil {
		return nil, err
	}
	return decodeEvalArray(res)
}

// decodeEvalArray converts a Lua array result ([]any of int64/float64) into
// []int64, matching the {code, ttl} shape rateLua returns.
func decodeEvalArray(res any) ([]int64, error) {
	arr, ok := res.([]any)
	if !ok {
		return nil, fmt.Errorf("guard: valkey eval returned non-array %T", res)
	}
	out := make([]int64, len(arr))
	for i, v := range arr {
		switch n := v.(type) {
		case int64:
			out[i] = n
		case int:
			out[i] = int64(n)
		case float64:
			out[i] = int64(n)
		default:
			return nil, fmt.Errorf("guard: valkey eval element %d has type %T", i, v)
		}
	}
	return out, nil
}
