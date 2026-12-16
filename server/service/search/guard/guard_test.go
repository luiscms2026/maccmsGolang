package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func newTestGuard(cfg Config, verify VerifyChecker, store Store, clock *fakeClock) *Guard {
	return New(func() Config { return cfg }, verify, store, WithClock(clock.Now))
}

// mustAllowed fails the test when AssertAllowed returns a rejection.
func mustAllowed(t *testing.T, g *Guard, in Input) {
	t.Helper()
	if err := g.AssertAllowed(context.Background(), in); err != nil {
		t.Fatalf("AssertAllowed() = %v (code=%q), want nil", err, Code(err))
	}
}

// mustReject fails the test when AssertAllowed does not return the wanted code.
func mustReject(t *testing.T, g *Guard, in Input, wantCode string) error {
	t.Helper()
	err := g.AssertAllowed(context.Background(), in)
	if err == nil {
		t.Fatalf("AssertAllowed() = nil, want code %q", wantCode)
	}
	if Code(err) != wantCode {
		t.Fatalf("AssertAllowed() code = %q, want %q (err=%v)", Code(err), wantCode, err)
	}
	return err
}

func TestRateLimitExceededReturns429WithRetryAfter(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: 3, RateWindowSec: 60, DedupeSec: 0}, nil, store, clock)

	ip := "203.0.113.21"
	for _, wd := range []string{"a", "b", "c"} {
		mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": wd, "module": "vod"}})
	}

	err := mustReject(t, g, Input{IP: ip, Query: map[string]string{"wd": "d", "module": "vod"}}, CodeTooManyRequests)
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false")
	}
	ra := RetryAfterSeconds(err)
	if ra < 1 || ra > 60 {
		t.Fatalf("RetryAfterSeconds() = %d, want [1,60]", ra)
	}

	// A different IP is unaffected (separate identity bucket).
	mustAllowed(t, g, Input{IP: "203.0.113.22", Query: map[string]string{"wd": "e", "module": "vod"}})
}

func TestRateLimitSeparateIdentityPerMember(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: 1, RateWindowSec: 60, DedupeSec: 0}, nil, store, clock)

	ip := "203.0.113.23"
	// Member 1 uses its quota.
	mustAllowed(t, g, Input{UserID: 1, IP: ip, Query: map[string]string{"wd": "ma", "module": "vod"}})
	mustReject(t, g, Input{UserID: 1, IP: ip, Query: map[string]string{"wd": "ma2", "module": "vod"}}, CodeTooManyRequests)
	// Member 2 has its own counter.
	mustAllowed(t, g, Input{UserID: 2, IP: ip, Query: map[string]string{"wd": "mb", "module": "vod"}})
	// A guest on the same IP also has its own counter (ip bucket, not member).
	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": "guest", "module": "vod"}})
}

func TestRateLimitWindowRecovery(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: 1, RateWindowSec: 1, DedupeSec: 0}, nil, store, clock)

	ip := "203.0.113.24"
	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": "w1", "module": "vod"}})
	mustReject(t, g, Input{IP: ip, Query: map[string]string{"wd": "w2", "module": "vod"}}, CodeTooManyRequests)

	// Cross the 1s window: a fresh bucket lets the next request through.
	clock.Advance(2 * time.Second)
	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": "w3", "module": "vod"}})
}

func TestRateMaxZeroIsUnlimited(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, nil, store, clock)

	ip := "203.0.113.25"
	for i := 0; i < 10; i++ {
		mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": string(rune('a' + i)), "module": "vod"}})
	}
	if store.evalCalls != 0 {
		t.Fatalf("rate+dedupe disabled must not touch Valkey; evalCalls = %d", store.evalCalls)
	}
}

func TestNegativeRateMaxClampsToZero(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: -1, RateWindowSec: 60, DedupeSec: 0}, nil, store, clock)

	ip := "203.0.113.31"
	for i := 0; i < 4; i++ {
		mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": string(rune('a' + i)), "module": "vod"}})
	}
}

func TestDedupeShortLock(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newFakeStore(clock)
	g := newTestGuard(Config{Enabled: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 1}, nil, store, clock)

	ip := "203.0.113.28"
	wd := "same"

	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": wd, "module": "vod"}})
	err := mustReject(t, g, Input{IP: ip, Query: map[string]string{"wd": wd, "module": "vod"}}, CodeTooManyRequests)
	if ra := RetryAfterSeconds(err); ra < 1 || ra > 60 {
		t.Fatalf("dedupe RetryAfterSeconds() = %d, want [1,60]", ra)
	}
	// Different page -> different dedupe key -> allowed.
	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": wd, "module": "vod", "page": "2"}})
	// Different wd -> allowed.
	mustAllowed(t, g, Input{IP: ip, Query: map[string]string{"wd": wd + "x", "module": "vod"}})
	// Different IP -> allowed.
	mustAllowed(t, g, Input{IP: "203.0.113.29", Query: map[string]string{"wd": wd, "module": "vod"}})

	// With dedupe disabled, the same params pass twice.
	gOff := newTestGuard(Config{Enabled: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, nil, newFakeStore(clock), clock)
	again := "off"
	mustAllowed(t, gOff, Input{IP: ip, Query: map[string]string{"wd": again, "module": "vod"}})
	mustAllowed(t, gOff, Input{IP: ip, Query: map[string]string{"wd": again, "module": "vod"}})
}

func TestDisabledSwitchReturns403(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	g := newTestGuard(Config{Enabled: false, RateMax: 120, RateWindowSec: 60, DedupeSec: 1}, nil, newFakeStore(clock), clock)

	err := mustReject(t, g, Input{IP: "203.0.113.30", Query: map[string]string{"wd": "x", "module": "vod"}}, CodeSearchDisabled)
	if !errors.Is(err, ErrSearchDisabled) {
		t.Fatalf("errors.Is(err, ErrSearchDisabled) = false")
	}
}

func TestVerifyGateRequiresToken(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	g := newTestGuard(Config{Enabled: true, Verify: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, newMemoryVerify(), newFakeStore(clock), clock)

	// No token -> 403.
	err := mustReject(t, g, Input{IP: "203.0.113.32", VerifyToken: "", Query: map[string]string{"wd": "x", "module": "vod"}}, CodeSearchVerificationRequired)
	if !errors.Is(err, ErrSearchVerificationRequired) {
		t.Fatalf("errors.Is(err, ErrSearchVerificationRequired) = false")
	}
}

func TestVerifyGateAcceptsValidToken(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	g := newTestGuard(Config{Enabled: true, Verify: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, newMemoryVerify("tok-123"), newFakeStore(clock), clock)

	mustAllowed(t, g, Input{IP: "203.0.113.33", VerifyToken: "tok-123", Query: map[string]string{"wd": "x", "module": "vod"}})
	// A wrong token still rejects.
	mustReject(t, g, Input{IP: "203.0.113.33", VerifyToken: "bad", Query: map[string]string{"wd": "x", "module": "vod"}}, CodeSearchVerificationRequired)
}

func TestVerifyGateFailsClosedWhenCheckerUnavailable(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	verify := newMemoryVerify("tok")
	verify.setFailed() // simulate Valkey down inside the verify checker
	g := newTestGuard(Config{Enabled: true, Verify: true, RateMax: 0, RateWindowSec: 60, DedupeSec: 0}, verify, newFakeStore(clock), clock)

	// v11 asymmetry: a failed token check means "not verified" -> 403, not pass.
	mustReject(t, g, Input{IP: "203.0.113.34", VerifyToken: "tok", Query: map[string]string{"wd": "x", "module": "vod"}}, CodeSearchVerificationRequired)
}

func TestValkeyFailurePassesThrough(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	// Rate limit is enabled but the store always fails -> must pass through.
	g := newTestGuard(Config{Enabled: true, RateMax: 3, RateWindowSec: 60, DedupeSec: 1}, nil, errStore{}, clock)

	mustAllowed(t, g, Input{IP: "203.0.113.35", Query: map[string]string{"wd": "x", "module": "vod"}})
}

func TestNilDependenciesFailSafe(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))

	// nil config -> disabled -> 403.
	g := New(nil, nil, nil, WithClock(clock.Now))
	mustReject(t, g, Input{IP: "203.0.113.36", Query: map[string]string{"wd": "x"}}, CodeSearchDisabled)

	// nil store with rate limit enabled -> pass through (no limiter).
	g2 := New(func() Config { return Config{Enabled: true, RateMax: 3, RateWindowSec: 60, DedupeSec: 1} }, nil, nil, WithClock(clock.Now))
	mustAllowed(t, g2, Input{IP: "203.0.113.36", Query: map[string]string{"wd": "x"}})

	// nil verify with verify on -> fail closed 403.
	g3 := New(func() Config { return Config{Enabled: true, Verify: true} }, nil, nil, WithClock(clock.Now))
	mustReject(t, g3, Input{VerifyToken: "anything", Query: map[string]string{"wd": "x"}}, CodeSearchVerificationRequired)
}

func TestIdentityAndKeyStability(t *testing.T) {
	if got := identity(7, "203.0.113.1"); got != "u:7" {
		t.Fatalf("identity(member) = %q, want u:7", got)
	}
	if got := identity(0, "203.0.113.1"); got != "ip:203.0.113.1" {
		t.Fatalf("identity(guest ipv4) = %q", got)
	}
	if got := identity(0, "2001:db8:1:1::1"); got != "ip:20010db800010001::/64" {
		t.Fatalf("identity(guest ipv6) = %q", got)
	}
	// IPv4-mapped IPv6 shares the IPv4 bucket.
	if got := identity(0, "::ffff:203.0.113.1"); got != "ip:203.0.113.1" {
		t.Fatalf("identity(mapped) = %q", got)
	}

	now := time.Unix(1_700_000_000, 0)
	if got, want := rateKeyFor("ip:203.0.113.1", 60, now), "search-api-rate:"+sha256Hex("ip:203.0.113.1")+":28333333"; got != want {
		t.Fatalf("rateKeyFor = %q, want %q", got, want)
	}
}

func TestDedupeKeySortsAndEncodes(t *testing.T) {
	// The dedupe key must be independent of the map iteration order of the
	// caller's query map and must mirror PHP http_build_query (space -> '+').
	a := dedupeKeyFor("ip:x", map[string]string{"wd": "hello world", "module": "vod"}, "zh-Hans")
	b := dedupeKeyFor("ip:x", map[string]string{"module": "vod", "wd": "hello world"}, "zh-Hans")
	if a != b {
		t.Fatalf("dedupeKeyFor is order-dependent: %q vs %q", a, b)
	}
	if !strings.HasPrefix(a, "search-api-dedupe:") {
		t.Fatalf("dedupeKeyFor prefix = %q", a)
	}
	// Sanity: a different lang changes the key.
	if dedupeKeyFor("ip:x", map[string]string{"wd": "hello world"}, "en") == a {
		t.Fatalf("dedupeKeyFor must differ across lang")
	}
}

func TestHTTPBuildQueryMirrorsPHP(t *testing.T) {
	cases := []struct {
		parts [][2]string
		want  string
	}{
		{[][2]string{{"b", "2"}, {"a", "1"}}, "a=1&b=2"},
		{[][2]string{{"wd", "a b"}, {"lang", "zh-Hans"}}, "lang=zh-Hans&wd=a+b"},
		{[][2]string{{"wd", "100%"}}, "wd=100%25"},
		{[][2]string{{"wd", "a/b.c-d_e"}}, "wd=a%2Fb.c-d_e"},
	}
	for _, c := range cases {
		if got := httpBuildQuery(c.parts); got != c.want {
			t.Fatalf("httpBuildQuery(%v) = %q, want %q", c.parts, got, c.want)
		}
	}
}

func TestRateLimitBucket(t *testing.T) {
	cases := []struct{ in, want string }{
		{"203.0.113.7", "203.0.113.7"},
		{"2001:db8:1:1::1", "20010db800010001::/64"},
		{"2001:db8:1:1::2", "20010db800010001::/64"},
		{"::ffff:203.0.113.7", "203.0.113.7"},
		{"not-an-ip", "not-an-ip"},
	}
	for _, c := range cases {
		if got := rateLimitBucket(c.in); got != c.want {
			t.Fatalf("rateLimitBucket(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLuaScriptVerbatimPort(t *testing.T) {
	// The Lua script must be the verbatim v11 SearchApiGuard::LUA port: it
	// returns the dedupe/rate code and TTL with the same arg/key order.
	for _, want := range []string{
		"local dedupeTtl = tonumber(ARGV[1])",
		"local window = tonumber(ARGV[2])",
		"local limit = tonumber(ARGV[3])",
		"SET', KEYS[1], '1', 'NX', 'EX', dedupeTtl",
		"INCR', KEYS[2]",
		"EXPIRE', KEYS[2], window",
		"return {1, ttl}",
		"return {2, ttl}",
		"return {0, 0}",
	} {
		if !strings.Contains(rateLua, want) {
			t.Fatalf("rateLua missing %q", want)
		}
	}
}
