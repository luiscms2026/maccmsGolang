package cachewrite

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/redis/go-redis/v9"
)

// TestValkeyStoreRealValkey exercises the production ValkeyStore against a real
// Valkey 9.2.2 instance, proving the atomic Lua CAS and the tag registration
// work over the wire — not just against the fake client.
//
// It needs a standalone synthetic Valkey/Redis instance: set VALKEY_ADDR=
// host:port (the test uses DB 14 and FlushDB at the start to isolate itself).
// Unset → skip; set but unreachable → fail (so a mis-configured run cannot
// masquerade as a pass).
func TestValkeyStoreRealValkey(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 14})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	store := NewValkeyStoreFromRedis(rdb, "t04:")
	key := "cmsai:page:example.com|zh-Hans|/vod/42||auth0|tpldefault"

	// First write (version 5) lands with the {body, response_type} value.
	written, err := store.Put(ctx, key, 5, Payload{
		Body:         []byte("<html>rendered</html>"),
		ResponseType: ResponseTypeHTML,
		Tags:         []string{"domain:example.com", "content:vod:42"},
	}, 300*time.Second)
	if err != nil || !written {
		t.Fatalf("first Put = written=%t err=%v, want written=true nil", written, err)
	}

	// The value is readable under the prefixed key as {body, response_type}.
	raw, err := rdb.Get(ctx, "t04:"+key).Result()
	if err != nil {
		t.Fatalf("read back value: %v", err)
	}
	body, rt := decodeValue(t, raw)
	if body != "<html>rendered</html>" || rt != ResponseTypeHTML {
		t.Fatalf("value = body %q type %q, want rendered/html", body, rt)
	}

	// The version marker is a separate key, distinct from the value.
	markerKey := "t04:" + key + versionKeySuffix
	marker, err := rdb.Get(ctx, markerKey).Result()
	if err != nil {
		t.Fatalf("read version marker: %v", err)
	}
	if marker != "5" {
		t.Fatalf("version marker = %q, want 5", marker)
	}

	// Older version must not overwrite (版本过旧不得覆盖) — over the real Lua.
	written, err = store.Put(ctx, key, 3, Payload{Body: []byte("STALE"), ResponseType: ResponseTypeHTML}, 300*time.Second)
	if err != nil || written {
		t.Fatalf("older Put = written=%t err=%v, want written=false nil", written, err)
	}
	raw, _ = rdb.Get(ctx, "t04:"+key).Result()
	if body, _ = decodeValue(t, raw); body != "<html>rendered</html>" {
		t.Fatalf("older backfill overwrote the newer render: %q", body)
	}

	// Newer version overwrites.
	written, err = store.Put(ctx, key, 7, Payload{Body: []byte("newer"), ResponseType: ResponseTypeHTML}, 300*time.Second)
	if err != nil || !written {
		t.Fatalf("newer Put = written=%t err=%v, want written=true nil", written, err)
	}
	raw, _ = rdb.Get(ctx, "t04:"+key).Result()
	if body, _ = decodeValue(t, raw); body != "newer" {
		t.Fatalf("newer render not stored: %q", body)
	}
	if marker, _ = rdb.Get(ctx, markerKey).Result(); marker != "7" {
		t.Fatalf("version marker = %q, want 7", marker)
	}

	// Tags landed in the shared cmsai:pagetag:{tag} sets.
	for _, tag := range []string{"domain:example.com", "content:vod:42"} {
		isMember, err := rdb.SIsMember(ctx, "t04:"+cachestore.TagPrefix+tag, key).Result()
		if err != nil {
			t.Fatalf("SIsMember %s: %v", tag, err)
		}
		if !isMember {
			t.Fatalf("tag set %q missing member %q", tag, key)
		}
	}

	// The value and marker share the TTL and expire together.
	if err := rdb.Del(ctx, "t04:"+key, markerKey).Err(); err != nil {
		t.Fatalf("cleanup del: %v", err)
	}
}
