package respcache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommendflow"
	"github.com/redis/go-redis/v9"
)

// TestRedisCacheRealValkey exercises the production RedisCache against a real
// Valkey 9.2.2 instance, proving the versioned key round-trip, the
// bumpDomain('search') invalidation, the content-domain (bumpDomain('vod'))
// invalidation required by v11 #1698, and the TTL passthrough work over the
// wire — not just against a dead client.
//
// It needs a standalone synthetic Valkey/Redis instance: set VALKEY_ADDR=
// host:port (the test uses DB 15 and FlushDB at the start to isolate itself).
// Unset → skip; set but unreachable → fail (a mis-configured run cannot
// masquerade as a pass).
func TestRedisCacheRealValkey(t *testing.T) {
	addr := os.Getenv("VALKEY_ADDR")
	if addr == "" {
		t.Skip("VALKEY_ADDR not set; needs a standalone synthetic Valkey instance")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("Valkey ping %s: %v", addr, err)
	}
	if err := rdb.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("Valkey flushdb: %v", err)
	}

	// Reuse the recommendflow cachever reader (the exact "cachever 读法" this
	// adapter is specified to reuse) over the same prefix as the cache.
	const prefix = "t:"
	version := recommendflow.NewRedisVersion(rdb, prefix)
	c := New(rdb, prefix, version, nopLogger{})

	const orchestratorKey = "search:zh-Hans:index:deadbeef"
	payload := []byte(`{"items":[{"id":1,"module":"vod"}],"total":1,"page":1,"per_page":20}`)

	baseline := map[string]int64{
		"vod": 1, "art": 1, "manga": 1, "topic": 1, "actor": 1, "role": 1, "website": 1,
	}

	// Phase 1 — baseline round-trip + TTL. All cachever keys are absent, so
	// every version reads as the safe baseline 1.
	if err := c.Set(ctx, orchestratorKey, payload, 300*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	wantKey := prefix + "search:v1:zh-Hans:index:deadbeef" + contentVersionSuffix(baseline)
	if raw, err := rdb.Get(ctx, wantKey).Result(); err != nil || raw != string(payload) {
		t.Fatalf("read back under %q = (%q, %v), want (%q, nil)", wantKey, raw, err, payload)
	}
	if got, found, err := c.Get(ctx, orchestratorKey); err != nil || !found || string(got) != string(payload) {
		t.Fatalf("Get = (%q, %t, %v), want (%q, true, nil)", got, found, err, payload)
	}
	if ttl, err := rdb.TTL(ctx, wantKey).Result(); err != nil || ttl <= 0 || ttl > 300*time.Second {
		t.Fatalf("TTL = (%v, %v), want in (0, 300s]", ttl, err)
	}

	// Phase 2 — bumpDomain('search') invalidates via the search domain version
	// (v11 CacheKey::bumpDomain: SETNX baseline 1 then INCR, so the first bump
	// yields 2 and never collides with the missing-key default 1).
	if err := rdb.SetNX(ctx, prefix+"cachever:search", "1", 0).Err(); err != nil {
		t.Fatalf("setnx cachever:search: %v", err)
	}
	if err := rdb.Incr(ctx, prefix+"cachever:search").Err(); err != nil {
		t.Fatalf("incr cachever:search: %v", err)
	}
	if got, found, err := c.Get(ctx, orchestratorKey); err != nil || found || got != nil {
		t.Fatalf("Get after bumpDomain(search) = (%q, %t, %v), want (nil, false, nil) — stale v1 entry must miss", got, found, err)
	}

	// Phase 3 — re-seed under the bumped search version (search=2, content
	// domains still baseline 1) so the next phase isolates the content-domain
	// bump from the search-domain bump.
	if err := c.Set(ctx, orchestratorKey, payload, 300*time.Second); err != nil {
		t.Fatalf("Set after bumpDomain(search): %v", err)
	}
	if got, found, err := c.Get(ctx, orchestratorKey); err != nil || !found || string(got) != string(payload) {
		t.Fatalf("Get after re-seed = (%q, %t, %v), want (%q, true, nil)", got, found, err, payload)
	}

	// Phase 4 — bumpDomain('vod') invalidates via the content-domain version
	// (v11 #1698): a content write bumps the content domain, not the search
	// domain. The search domain version stays 2, so a miss here proves the
	// content-domain suffix is folded into the key.
	if err := rdb.SetNX(ctx, prefix+"cachever:vod", "1", 0).Err(); err != nil {
		t.Fatalf("setnx cachever:vod: %v", err)
	}
	if err := rdb.Incr(ctx, prefix+"cachever:vod").Err(); err != nil {
		t.Fatalf("incr cachever:vod: %v", err)
	}
	if got, found, err := c.Get(ctx, orchestratorKey); err != nil || found || got != nil {
		t.Fatalf("Get after bumpDomain(vod) = (%q, %t, %v), want (nil, false, nil) — content-domain bump must invalidate", got, found, err)
	}

	// Phase 5 — a fresh write lands under the bumped content version and is
	// readable under the exact key (search:v2 + cv(vod=2)). The old v1/v2
	// entries are unreachable garbage reaped by their own TTL.
	newPayload := []byte(`{"items":[],"total":0,"page":1,"per_page":20}`)
	if err := c.Set(ctx, orchestratorKey, newPayload, 300*time.Second); err != nil {
		t.Fatalf("Set after bumpDomain(vod): %v", err)
	}
	if got, found, err := c.Get(ctx, orchestratorKey); err != nil || !found || string(got) != string(newPayload) {
		t.Fatalf("Get after rewrite = (%q, %t, %v), want (%q, true, nil)", got, found, err, newPayload)
	}
	bumped := map[string]int64{
		"vod": 2, "art": 1, "manga": 1, "topic": 1, "actor": 1, "role": 1, "website": 1,
	}
	wantKey = prefix + "search:v2:zh-Hans:index:deadbeef" + contentVersionSuffix(bumped)
	if raw, err := rdb.Get(ctx, wantKey).Result(); err != nil || raw != string(newPayload) {
		t.Fatalf("read back after rewrite under %q = (%q, %v), want (%q, nil)", wantKey, raw, err, newPayload)
	}
}
