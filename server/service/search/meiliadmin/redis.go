package meiliadmin

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore adapts a go-redis client to the LockStore interface. It is the
// production Valkey wiring for MeiliOperationLock; the integrator constructs it
// over the shared client (e.g. global.GVA_REDIS) with the project/environment/
// site key prefix, mirroring the guard/singleflight adapters.
type RedisStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisStore returns a LockStore backed by client. prefix is prepended to
// the lock key (the project/environment/site namespace).
func NewRedisStore(client redis.UniversalClient, prefix string) *RedisStore {
	return &RedisStore{client: client, prefix: prefix}
}

func (r *RedisStore) key(k string) string { return r.prefix + k }

// SetNX implements LockStore with SET key value NX EX ttl.
func (r *RedisStore) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return r.client.SetNX(ctx, r.key(key), value, ttl).Result()
}

// CompareAndDelete implements LockStore with the release Lua compare-and-delete.
func (r *RedisStore) CompareAndDelete(ctx context.Context, key, expected string) (bool, error) {
	n, err := r.client.Eval(ctx, releaseLua, []string{r.key(key)}, expected).Int64()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Exists implements LockStore with EXISTS.
func (r *RedisStore) Exists(ctx context.Context, key string) (bool, error) {
	n, err := r.client.Exists(ctx, r.key(key)).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
