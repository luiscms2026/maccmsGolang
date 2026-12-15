package sites

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// fakeSource is a WhitelistSource over an in-memory []Domain.
type fakeSource struct {
	rows []Domain
	err  error
}

func (f *fakeSource) ListEnabledDomains(context.Context) ([]Domain, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

// TestWhitelistCacheMissLoadsAndWritesBack anchors the Valkey→MySQL fallback:
// an empty cache loads from MySQL, builds the map keyed by normalized domain,
// and writes it back under the versioned key.
func TestWhitelistCacheMissLoadsAndWritesBack(t *testing.T) {
	src := &fakeSource{rows: []Domain{
		{Domain: "main.example", BindType: bindTypeSite, Status: 1},
		{Domain: "m.example.com", BindType: bindTypeMobile, BindID: int64Ptr(1), Status: 1},
	}}
	cache := newFakeCache()
	w := NewWhitelistCache(cache, src, "test:")

	got, err := w.Whitelist(context.Background())
	if err != nil {
		t.Fatalf("Whitelist: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if row, ok := got["m.example.com"]; !ok || row.BindType != bindTypeMobile || row.BindID == nil || *row.BindID != 1 {
		t.Fatalf("m.example.com row = %+v", row)
	}

	// It must have been written back under domain_resolve:v1:_:whitelist (the
	// initial version is 1 because the version key is absent).
	if _, ok := cache.data["test:domain_resolve:v1:_:whitelist"]; !ok {
		t.Fatalf("cache not written back; keys=%v", cache.data)
	}
}

// TestWhitelistCacheHitSkipsSource anchors the cache-hit path: a warm cache
// returns the cached map without calling the source.
func TestWhitelistCacheHitSkipsSource(t *testing.T) {
	src := &fakeSource{rows: []Domain{
		{Domain: "main.example", BindType: bindTypeSite, Status: 1},
	}}
	cache := newFakeCache()
	w := NewWhitelistCache(cache, src, "")

	// Warm the cache.
	if _, err := w.Whitelist(context.Background()); err != nil {
		t.Fatalf("warm: %v", err)
	}

	// Mutate the source behind the cache's back.
	src.rows = []Domain{{Domain: "other.example", BindType: bindTypeSite, Status: 1}}

	got, err := w.Whitelist(context.Background())
	if err != nil {
		t.Fatalf("Whitelist: %v", err)
	}
	if _, ok := got["main.example"]; !ok {
		t.Fatalf("cache hit should return main.example, got %v", got)
	}
	if _, ok := got["other.example"]; ok {
		t.Fatalf("cache hit must not re-read the source, got %v", got)
	}
}

// TestWhitelistCacheSourceErrorDegradesToEmpty anchors the MySQL-down branch:
// a source error returns an empty whitelist (never a hard error) so Resolve
// falls back to the main domain.
func TestWhitelistCacheSourceErrorDegradesToEmpty(t *testing.T) {
	src := &fakeSource{err: context.Canceled}
	w := NewWhitelistCache(newFakeCache(), src, "")

	got, err := w.Whitelist(context.Background())
	if err != nil {
		t.Fatalf("Whitelist must not hard-error on MySQL down, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("whitelist = %v, want empty", got)
	}
}

// TestWhitelistCacheValkeyDownStillServesRows anchors the Valkey-down branch:
// a cache read error degrades to MySQL and still returns the rows.
func TestWhitelistCacheValkeyDownStillServesRows(t *testing.T) {
	src := &fakeSource{rows: []Domain{{Domain: "main.example", BindType: bindTypeSite, Status: 1}}}
	cache := newFakeCache()
	cache.getErr = context.Canceled
	w := NewWhitelistCache(cache, src, "")

	got, err := w.Whitelist(context.Background())
	if err != nil {
		t.Fatalf("Whitelist: %v", err)
	}
	if _, ok := got["main.example"]; !ok {
		t.Fatalf("whitelist = %v, want main.example", got)
	}
}

// TestWhitelistCacheInvalidateBumpsVersion anchors "写后 invalidate": Invalidate
// advances the version so a previously written cache entry is no longer read,
// and the next Whitelist reloads from the source.
func TestWhitelistCacheInvalidateBumpsVersion(t *testing.T) {
	src := &fakeSource{rows: []Domain{{Domain: "main.example", BindType: bindTypeSite, Status: 1}}}
	cache := newFakeCache()
	w := NewWhitelistCache(cache, src, "p:")

	if _, err := w.Whitelist(context.Background()); err != nil {
		t.Fatalf("warm: %v", err)
	}
	// Baseline: version key absent → read as 1; entry written at v1.
	if _, ok := cache.data["p:domain_resolve:v1:_:whitelist"]; !ok {
		t.Fatalf("expected v1 entry, keys=%v", cache.data)
	}

	// Mutate the source and invalidate.
	src.rows = []Domain{{Domain: "fresh.example", BindType: bindTypeSite, Status: 1}}
	if err := w.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate: %v", err)
	}
	// SETNX(1) + INCR → version key = 2.
	if cache.data["p:cachever:domain_resolve"] != "2" {
		t.Fatalf("version = %q, want 2", cache.data["p:cachever:domain_resolve"])
	}

	got, err := w.Whitelist(context.Background())
	if err != nil {
		t.Fatalf("Whitelist after invalidate: %v", err)
	}
	if _, ok := got["fresh.example"]; !ok {
		t.Fatalf("after invalidate must reload, got %v", got)
	}
}

// TestWhitelistCacheDecodeSafeDefaults anchors WHITELIST_ROW_SAFE_DEFAULTS:
// a cached row with a missing bind_type defaults to site and its domain is
// forced to the map key (anti cache-poisoning), even if the cached value
// disagreed.
func TestWhitelistCacheDecodeSafeDefaults(t *testing.T) {
	// A (misbehaving) cached entry whose row carries a wrong domain and no
	// bind_type. decodeWhitelist must force domain=key and bind_type=site.
	raw := `{"good.example":{"Domain":"EVIL.example","BindType":"","BindID":null}}`
	wl, ok := decodeWhitelist(raw)
	if !ok {
		t.Fatalf("decode failed")
	}
	row := wl["good.example"]
	if row.Domain != "good.example" {
		t.Fatalf("domain = %q, want key good.example", row.Domain)
	}
	if row.BindType != seo.BindTypeSite {
		t.Fatalf("bind_type = %q, want site (safe default)", row.BindType)
	}
	if row.BindID != nil {
		t.Fatalf("bind_id = %v, want nil", row.BindID)
	}
}

// TestWhitelistCacheNilCache is a contract check: a nil cache means
// "no Valkey" — Whitelist always reloads from MySQL and Invalidate is a no-op
// that returns nil.
func TestWhitelistCacheNilCache(t *testing.T) {
	src := &fakeSource{rows: []Domain{{Domain: "main.example", BindType: bindTypeSite, Status: 1}}}
	w := NewWhitelistCache(nil, src, "")

	got, err := w.Whitelist(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("nil-cache Whitelist = %v, err=%v", got, err)
	}
	if err := w.Invalidate(context.Background()); err != nil {
		t.Fatalf("nil-cache Invalidate err = %v, want nil", err)
	}
}
