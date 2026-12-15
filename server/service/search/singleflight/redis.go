package singleflight

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// releaseLua mirrors v11 SingleFlight::RELEASE_LUA (and MeiliOperationLock's):
// delete the key only when its current value equals the caller's token, so a
// late release after a TTL-expiry re-acquire cannot delete a new holder's lock.
const releaseLua = `if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0`

// RedisStore adapts a go-redis client to the Store interface. It is the
// production Valkey wiring for Lock/Flight; the integrator constructs it over
// the shared client (e.g. global.GVA_REDIS). It performs no key prefixing: the
// caller passes fully-prefixed keys (project/environment/site).
type RedisStore struct {
	client redis.UniversalClient
}

// NewRedisStore returns a Store backed by client.
func NewRedisStore(client redis.UniversalClient) *RedisStore {
	return &RedisStore{client: client}
}

func (r *RedisStore) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return r.client.SetNX(ctx, key, value, ttl).Result()
}

func (r *RedisStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return r.client.Set(ctx, key, value, ttl).Err()
}

func (r *RedisStore) Get(ctx context.Context, key string) (string, bool, error) {
	v, err := r.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (r *RedisStore) Exists(ctx context.Context, key string) (bool, error) {
	n, err := r.client.Exists(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *RedisStore) Type(ctx context.Context, key string) (string, error) {
	return r.client.Type(ctx, key).Result()
}

func (r *RedisStore) CompareAndDelete(ctx context.Context, key, expected string) (bool, error) {
	n, err := r.client.Eval(ctx, releaseLua, []string{key}, expected).Int64()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *RedisStore) Del(ctx context.Context, keys ...string) (int64, error) {
	return r.client.Del(ctx, keys...).Result()
}
