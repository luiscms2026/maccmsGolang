package nonce

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore adapts a go-redis client to the Store contract. SetNXEX maps to
// redis.SetNX, which for a whole-second ttl emits a single atomic
// `SET key value NX EX <ttl>` (and `NX PX` for sub-second) — the set-if-absent
// and the expiry are applied atomically, satisfying spec §D's "Valkey SET NX
// EX 原子消费" rather than a read-then-write race.
type RedisStore struct {
	client redis.UniversalClient
}

// NewRedisStore returns a RedisStore over the given client. The caller wires
// global.GVA_REDIS (or a named Valkey connection) here.
func NewRedisStore(client redis.UniversalClient) *RedisStore {
	return &RedisStore{client: client}
}

// SetNXEX atomically sets key=value only if absent, expiring after ttl. The
// returned bool is false when the key already existed (replay).
func (s *RedisStore) SetNXEX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return s.client.SetNX(ctx, key, value, ttl).Result()
}
