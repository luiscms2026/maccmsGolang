package cachebumpshapes

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestBumpBumpsEveryRegisteredDomain locks the positive contract (v11
// CacheBumpShapesCommandTest "退出码为 0，且逐行打印登记表里的每个域"): one
// Bump pass bumps every registered domain exactly once, in registration order,
// with no error, and the summary contains one line per domain.
func TestBumpBumpsEveryRegisteredDomain(t *testing.T) {
	cache := NewMemoryCache()
	res, err := New(cache).Bump(context.Background())
	if err != nil {
		t.Fatalf("Bump() error = %v, want nil", err)
	}

	names := Names()
	if len(res.Bumped) != len(names) {
		t.Fatalf("Bump() bumped %d domains, want %d", len(res.Bumped), len(names))
	}
	for i, b := range res.Bumped {
		if b.Domain.Name != names[i] {
			t.Fatalf("Bump() domain #%d = %q, want %q (registration order)", i, b.Domain.Name, names[i])
		}
	}

	summary := res.Summary()
	for _, d := range domains {
		if !strings.Contains(summary, d.Name+" 域缓存版本号已提升至 v") {
			t.Fatalf("Summary() missing line for domain %q:\n%s", d.Name, summary)
		}
	}
}

// TestBumpActuallyAdvancesVersions locks the "not just printing" contract (v11
// "执行后…版本号都真的发生了变化（不是只打印、没真的 bump）"): after a bump,
// every domain's counter is 2 (SETNX established 1, INCR advanced to 2), not 1
// — proving the SETNX-then-INCR sequence ran against real storage, not a no-op
// print.
func TestBumpActuallyAdvancesVersions(t *testing.T) {
	cache := NewMemoryCache()
	_, err := New(cache).Bump(context.Background())
	if err != nil {
		t.Fatalf("Bump() error = %v", err)
	}
	for _, d := range domains {
		if got := cache.Version(d.Name); got != 2 {
			t.Fatalf("domain %q version after first bump = %d, want 2 (SETNX 1 + INCR)", d.Name, got)
		}
	}
}

// TestBumpIsIdempotentAndMonotonic locks the idempotency contract (v11 "重复
// 执行只是把各域版本号继续 +1"): a second Bump advances each counter again
// (2 → 3), so re-running the release command never corrupts a domain and always
// produces a fresh, distinct version.
func TestBumpIsIdempotentAndMonotonic(t *testing.T) {
	cache := NewMemoryCache()
	svc := New(cache)

	if _, err := svc.Bump(context.Background()); err != nil {
		t.Fatalf("first Bump() error = %v", err)
	}
	if _, err := svc.Bump(context.Background()); err != nil {
		t.Fatalf("second Bump() error = %v", err)
	}
	for _, d := range domains {
		if got := cache.Version(d.Name); got != 3 {
			t.Fatalf("domain %q version after second bump = %d, want 3", d.Name, got)
		}
	}
}

// TestBumpNilCacheFailsClosed locks the fail-closed constructor contract: a nil
// Cache makes Bump return ErrNilCache (never a fake empty success).
func TestBumpNilCacheFailsClosed(t *testing.T) {
	_, err := New(nil).Bump(context.Background())
	if !errors.Is(err, ErrNilCache) {
		t.Fatalf("Bump() with nil cache error = %v, want ErrNilCache", err)
	}
}

// failingCache fails SetNX/Incr on demand so the test can pin the failure
// contract: a bump write-path error must propagate verbatim (fail-closed), not
// be swallowed into a successful-looking result.
type failingCache struct {
	failSetNX bool
	failIncr  bool
	seq       map[string]int64
}

func newFailingCache() *failingCache {
	return &failingCache{seq: make(map[string]int64)}
}

func (c *failingCache) SetNX(_ context.Context, domain, value string) error {
	if c.failSetNX {
		return errors.New("setnx unavailable")
	}
	if _, ok := c.seq[domain]; !ok {
		c.seq[domain] = 1
	}
	return nil
}

func (c *failingCache) Incr(_ context.Context, domain string) (int64, error) {
	if c.failIncr {
		return 0, errors.New("incr unavailable")
	}
	c.seq[domain]++
	return c.seq[domain], nil
}

// TestBumpPropagatesSetNXFailure locks the fail-closed write path: a SetNX
// failure stops the pass and returns a non-nil error naming the domain, so the
// command layer maps it to a non-zero exit code (never a fake success).
func TestBumpPropagatesSetNXFailure(t *testing.T) {
	cache := newFailingCache()
	cache.failSetNX = true
	_, err := New(cache).Bump(context.Background())
	if err == nil {
		t.Fatal("Bump() error = nil, want a non-nil error (→ non-zero exit code)")
	}
	if !strings.Contains(err.Error(), domains[0].Name) {
		t.Fatalf("Bump() error = %q, want it to name the failing domain %q", err, domains[0].Name)
	}
}

// TestBumpPropagatesIncrFailure locks the fail-closed write path for the second
// half of bumpDomain: an Incr failure (after SetNX succeeded) must also
// propagate, never a fake success. The counter did not advance, so the command
// must fail.
func TestBumpPropagatesIncrFailure(t *testing.T) {
	cache := newFailingCache()
	cache.failIncr = true
	_, err := New(cache).Bump(context.Background())
	if err == nil {
		t.Fatal("Bump() error = nil, want a non-nil error (→ non-zero exit code)")
	}
	if !strings.Contains(err.Error(), domains[0].Name) {
		t.Fatalf("Bump() error = %q, want it to name the failing domain %q", err, domains[0].Name)
	}
}

// TestRegistryExcludesConfigAndPage locks the two deliberate exclusions (v11
// CacheShapeDomainRegistryScanTest 的 config 豁免 + 本 slice 的 page 豁免):
// `config` has its own definition-fingerprint defence + the separate
// config:cache-bump command, and `page` is a per-commit page-cache content tag,
// so neither belongs in the release-time cache-shape registry.
func TestRegistryExcludesConfigAndPage(t *testing.T) {
	for _, excluded := range []string{"config", "page"} {
		if IsKnown(excluded) {
			t.Fatalf("domain %q must not be registered in cache:bump-shapes", excluded)
		}
	}
}

// TestRegistryNamesMatchCallSites locks the registry against the real call
// sites: every registered domain is one of the exact cachever domain strings
// the rest of the codebase reads or bumps, so a bump here invalidates a real
// counter (no ghost domains, no typos). The allowlist is the verified baseline
// set (see doc.go); a new domain may only join once it has a real call site.
func TestRegistryNamesMatchCallSites(t *testing.T) {
	allowed := map[string]bool{
		"vod": true, "art": true, "manga": true, "topic": true, "actor": true,
		"role": true, "website": true, "search": true, "legacy-search": true,
		"type": true, "theme_display": true, "domain_resolve": true, "link": true,
	}
	seen := map[string]bool{}
	for _, d := range domains {
		if !allowed[d.Name] {
			t.Fatalf("registered domain %q has no verified cachever call site in the baseline", d.Name)
		}
		if seen[d.Name] {
			t.Fatalf("domain %q registered more than once", d.Name)
		}
		seen[d.Name] = true
	}
	if len(seen) != len(allowed) {
		t.Fatalf("registry has %d domains, want the %d verified baseline domains", len(seen), len(allowed))
	}
}
