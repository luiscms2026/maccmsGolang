package meilichecktasks

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// RedisCursorStore adapts a go-redis client to the CursorStore interface. It is
// the production Valkey wiring for the last-seen task uid cursor; the
// integrator constructs it over the shared client (e.g. global.GVA_REDIS) with
// the project/environment/site key prefix.
type RedisCursorStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisCursorStore returns a CursorStore backed by client. prefix is
// prepended to the cursor key (the project/environment/site namespace).
func NewRedisCursorStore(client redis.UniversalClient, prefix string) *RedisCursorStore {
	return &RedisCursorStore{client: client, prefix: prefix}
}

func (r *RedisCursorStore) key(k string) string { return r.prefix + k }

// Get implements CursorStore with GET; an absent key returns 0 (redis.Nil,
// matching v11 `?? 0`). A stored value that is not a base-10 integer is a
// wiring/corruption error, not silently 0.
func (r *RedisCursorStore) Get(ctx context.Context, key string) (int64, error) {
	s, err := r.client.Get(ctx, r.key(key)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, nil
		}
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("meili:check-tasks: cursor value %q is not an integer: %w", s, err)
	}
	return n, nil
}

// Set implements CursorStore with SET and no TTL (v11 Cache::set keeps the
// cursor indefinitely).
func (r *RedisCursorStore) Set(ctx context.Context, key string, value int64) error {
	return r.client.Set(ctx, r.key(key), strconv.FormatInt(value, 10), 0).Err()
}
