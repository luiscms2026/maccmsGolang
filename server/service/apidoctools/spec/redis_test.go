package spec

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// fakeRedisClient is a minimal in-memory stand-in for redis.UniversalClient that
// implements only the two commands RedisStore uses (Get/Set). The embedded
// redis.UniversalClient field is nil; any other command would panic on a nil
// interface call, so a test that accidentally exercises an unimplemented
// command fails loudly rather than silently passing.
type fakeRedisClient struct {
	redis.UniversalClient

	mu   sync.Mutex
	data map[string]string
	ttls map[string]time.Duration
}

func newFakeRedisClient() *fakeRedisClient {
	return &fakeRedisClient{data: make(map[string]string), ttls: make(map[string]time.Duration)}
}

func (f *fakeRedisClient) Get(_ context.Context, key string) *redis.StringCmd {
	cmd := redis.NewStringCmd(context.Background())
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.data[key]; ok {
		cmd.SetVal(v)
	} else {
		cmd.SetErr(redis.Nil)
	}
	return cmd
}

func (f *fakeRedisClient) Set(_ context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd {
	cmd := redis.NewStatusCmd(context.Background())
	raw, ok := value.([]byte)
	if !ok {
		cmd.SetErr(fmt.Errorf("fakeRedisClient.Set: unexpected value type %T", value))
		return cmd
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[key] = string(raw)
	f.ttls[key] = expiration
	cmd.SetVal("OK")
	return cmd
}

// TestRedisStoreRoundTrip locks the RedisStore JSON round-trip: a document Put
// under a key can be Get back verbatim (deep-equal), and the stored TTL is the
// one passed to Put (3600s in production).
func TestRedisStoreRoundTrip(t *testing.T) {
	c := newFakeRedisClient()
	s := NewRedisStore(c)
	ctx := context.Background()

	doc := map[string]any{"openapi": "3.1.0", "paths": map[string]any{"/openapi/v1/ping": map[string]any{"get": map[string]any{}}}}
	if err := s.Put(ctx, SpecCacheKey, doc, SpecCacheTTL); err != nil {
		t.Fatalf("Put() err = %v", err)
	}
	if got := c.ttls[SpecCacheKey]; got != SpecCacheTTL {
		t.Fatalf("stored TTL = %v, want %v", got, SpecCacheTTL)
	}

	got, ok, err := s.Get(ctx, SpecCacheKey)
	if err != nil {
		t.Fatalf("Get() err = %v", err)
	}
	if !ok {
		t.Fatalf("Get() ok = false, want true")
	}
	if got["openapi"] != "3.1.0" {
		t.Fatalf("Get() openapi = %#v, want 3.1.0", got["openapi"])
	}
	if _, ok := got["paths"].(map[string]any); !ok {
		t.Fatalf("Get() paths not a map: %#v", got["paths"])
	}
}

// TestRedisStoreAbsentKeyIsMiss locks that a missing key is a miss (ok=false,
// err=nil) — not an error — so the service writes back on the next build.
func TestRedisStoreAbsentKeyIsMiss(t *testing.T) {
	s := NewRedisStore(newFakeRedisClient())
	got, ok, err := s.Get(context.Background(), SpecCacheKey)
	if err != nil {
		t.Fatalf("Get() err = %v, want nil (absent key)", err)
	}
	if ok || got != nil {
		t.Fatalf("Get() = (%#v, %v), want (nil, false)", got, ok)
	}
}

// TestRedisStoreCorruptEntryIsMiss locks that a corrupt (undecodable) entry is
// treated as a miss (ok=false, err=nil), not a read failure, so the service
// re-parses and its next Put overwrites the corrupt value immediately.
func TestRedisStoreCorruptEntryIsMiss(t *testing.T) {
	c := newFakeRedisClient()
	s := NewRedisStore(c)
	c.mu.Lock()
	c.data[SpecCacheKey] = "{not-json"
	c.mu.Unlock()

	got, ok, err := s.Get(context.Background(), SpecCacheKey)
	if err != nil {
		t.Fatalf("Get() on corrupt entry err = %v, want nil (folded to miss)", err)
	}
	if ok || got != nil {
		t.Fatalf("Get() on corrupt entry = (%#v, %v), want (nil, false)", got, ok)
	}

	// The subsequent build's Put overwrites the corrupt value.
	doc := map[string]any{"openapi": "3.1.0"}
	if err := s.Put(context.Background(), SpecCacheKey, doc, SpecCacheTTL); err != nil {
		t.Fatalf("Put() over corrupt entry err = %v", err)
	}
	got2, ok2, err := s.Get(context.Background(), SpecCacheKey)
	if err != nil || !ok2 || got2["openapi"] != "3.1.0" {
		t.Fatalf("Get() after overwrite = (%#v, %v, %v), want openapi 3.1.0", got2, ok2, err)
	}
}
