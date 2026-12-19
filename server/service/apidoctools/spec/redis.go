package spec

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore adapts a go-redis client to the Cache interface for the two
// document caches. The document is stored as JSON (the same bytes the HTTP
// adapter emits), so the cached value round-trips cleanly and is ready to be
// served verbatim. The integrator constructs it over the shared client
// (e.g. global.GVA_REDIS). It performs no key prefixing: the caller passes the
// fully-qualified key (openapi:spec:v1 / apidoc:spec:{md5(baseURL)}).
type RedisStore struct {
	client redis.UniversalClient
}

// NewRedisStore returns a Cache backed by client.
func NewRedisStore(client redis.UniversalClient) *RedisStore {
	return &RedisStore{client: client}
}

// Get implements Cache: GET with an absent key folded to a miss, any other
// error reported so the service degrades to a fresh parse. A corrupt entry
// (undecodable JSON) is folded to a miss — not an error — so the next build
// overwrites it immediately rather than leaving the corrupt value to linger
// until TTL expiry (v11 `Cache::get` returns null on an undecodable value and
// the service re-parses + writes back).
func (s *RedisStore) Get(ctx context.Context, key string) (map[string]any, bool, error) {
	raw, err := s.client.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		// Corrupt entry: treat as a miss so the next Put overwrites it.
		return nil, false, nil
	}
	return doc, true, nil
}

// Put implements Cache: SET key value EX ttl.
func (s *RedisStore) Put(ctx context.Context, key string, doc map[string]any, ttl time.Duration) error {
	raw, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("apidoctools/spec: encode document for %q: %w", key, err)
	}
	return s.client.Set(ctx, key, raw, ttl).Err()
}
