package authlimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is a controllable clock for deterministic window/TTL assertions.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func ctx() context.Context { return context.Background() }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// assertTooManyRequests asserts err is a rate-limit rejection (errors.Is
// ErrTooManyRequests, Code == "too_many_requests") and returns its Retry-After.
func assertTooManyRequests(t *testing.T, err error) time.Duration {
	t.Helper()
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("err = %v, want errors.Is ErrTooManyRequests", err)
	}
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code(err) = %q, want %q", Code(err), CodeTooManyRequests)
	}
	var rle *RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("err = %v does not wrap *RateLimitError", err)
	}
	if rle.RetryAfter < time.Second {
		t.Fatalf("RetryAfter = %v, want >= 1s", rle.RetryAfter)
	}
	return rle.RetryAfter
}

// TestD08 is the domain acceptance entry for the member login rate-limit slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the slice's V06586 (POST /api/auth/login too_many_requests:429)
// contract so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V06586/strict_ip_30_per_15min", func(t *testing.T) {
		// Same IP, different (absent) accounts each attempt: only the IP
		// dimension accumulates, so its 30-max is exercised in isolation.
		l := New(NewMemoryCounter(nil))
		for i := 1; i <= IPRateLimitMax; i++ {
			name := "user" + strings.Repeat("x", i)
			if err := l.Check(ctx(), name, 0, "203.0.113.9", true); err != nil {
				t.Fatalf("attempt %d: %v", i, err)
			}
		}
		err := l.Check(ctx(), "overlimit", 0, "203.0.113.9", true)
		ra := assertTooManyRequests(t, err)
		if ra > IPRateLimitWindow {
			t.Fatalf("RetryAfter = %v, want <= window %v", ra, IPRateLimitWindow)
		}
	})

	t.Run("V06586/strict_account_ip_5_per_15min", func(t *testing.T) {
		// Same absent account + same IP: the account+IP dimension (5) is the
		// first to cross its maximum, before IP (30) and account (50).
		l := New(NewMemoryCounter(nil))
		for i := 1; i <= AccountIPRateLimitMax; i++ {
			if err := l.Check(ctx(), "alice", 0, "198.51.100.7", true); err != nil {
				t.Fatalf("attempt %d: %v", i, err)
			}
		}
		err := l.Check(ctx(), "alice", 0, "198.51.100.7", true)
		assertTooManyRequests(t, err)
	})

	t.Run("V06586/strict_account_50_per_15min", func(t *testing.T) {
		// Same account, different IP each attempt: only the pure-account
		// dimension (50) accumulates (each IP and each account+IP pair stays at
		// count 1, far below their own maxima).
		l := New(NewMemoryCounter(nil))
		for i := 1; i <= AccountRateLimitMax; i++ {
			if err := l.Check(ctx(), "bob", 0, ipFromInt(i), true); err != nil {
				t.Fatalf("attempt %d: %v", i, err)
			}
		}
		err := l.Check(ctx(), "bob", 0, ipFromInt(AccountRateLimitMax+1), true)
		assertTooManyRequests(t, err)
	})

	t.Run("V06586/v10_ip_10_per_60s", func(t *testing.T) {
		l := New(NewMemoryCounter(nil))
		for i := 1; i <= V10LoginIPLimit; i++ {
			if err := l.Check(ctx(), "carol", 0, "192.0.2.5", false); err != nil {
				t.Fatalf("attempt %d: %v", i, err)
			}
		}
		err := l.Check(ctx(), "carol", 0, "192.0.2.5", false)
		ra := assertTooManyRequests(t, err)
		if ra > V10LoginIPWindow {
			t.Fatalf("RetryAfter = %v, want <= window %v", ra, V10LoginIPWindow)
		}
	})

	t.Run("V06586/success_clears_account_dims_and_refunds_one_ip", func(t *testing.T) {
		c := NewMemoryCounter(nil)
		l := New(c)
		const ip = "198.51.100.8"
		for i := 0; i < 3; i++ {
			if err := l.Check(ctx(), "dave", 42, ip, true); err != nil {
				t.Fatalf("check %d: %v", i, err)
			}
		}
		if got := c.Get(accountRateLimitKey("dave", 42)); got != 3 {
			t.Fatalf("account count before success = %d, want 3", got)
		}
		if got := c.Get(ipRateLimitKey(ip)); got != 3 {
			t.Fatalf("ip count before success = %d, want 3", got)
		}

		if err := l.OnSuccess(ctx(), "dave", 42, ip, true); err != nil {
			t.Fatalf("OnSuccess: %v", err)
		}
		if got := c.Get(accountRateLimitKey("dave", 42)); got != 0 {
			t.Fatalf("account count after success = %d, want 0 (wholesale clear)", got)
		}
		if got := c.Get(accountIPRateLimitKey("dave", 42, ip)); got != 0 {
			t.Fatalf("account+ip count after success = %d, want 0 (wholesale clear)", got)
		}
		if got := c.Get(ipRateLimitKey(ip)); got != 2 {
			t.Fatalf("ip count after success = %d, want 2 (refund exactly one)", got)
		}
	})

	t.Run("V06586/counter_failure_is_429_not_500", func(t *testing.T) {
		l := New(failingCounter{})
		if err := l.Check(ctx(), "eve", 0, "192.0.2.6", true); !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("strict Check with down backend = %v, want fail-closed 429", err)
		}
		if err := l.Check(ctx(), "eve", 0, "192.0.2.6", false); !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("v10 Check with down backend = %v, want fail-closed 429", err)
		}
		if err := l.OnSuccess(ctx(), "eve", 0, "192.0.2.6", true); !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("strict OnSuccess with down backend = %v, want fail-closed 429", err)
		}
	})
}

// ipFromInt returns a synthetic IPv4 in 198.51.0.0/16, distinct per input
// (used to spread attempts across IP/account+IP buckets without ever crossing
// their maxima).
func ipFromInt(n int) string {
	return fmt.Sprintf("198.51.%d.%d", n/256, n%256)
}

// --- code mapping ---

func TestCodeMapsOnlyRateLimitError(t *testing.T) {
	if Code(&RateLimitError{RetryAfter: time.Second}) != CodeTooManyRequests {
		t.Fatal("Code(RateLimitError) must be too_many_requests")
	}
	if Code(errors.New("boom")) != "" || Code(nil) != "" {
		t.Fatal("unknown/nil error must map to empty code")
	}
}

// --- key derivation (white-box) ---

func TestRateLimitBucket(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"1.2.3.4", "1.2.3.4"},                            // IPv4 as-is
		{"::ffff:1.2.3.4", "1.2.3.4"},                     // mapped IPv6 unmapped
		{"2001:db8::1", "20010db800000000::/64"},          // /64 aggregation
		{"2001:db8:1:2:3:4:5:6", "20010db800010002::/64"}, // /64 keeps first 64 bits
		{"::1", "0000000000000000::/64"},                  // loopback aggregated
		{"not-an-ip", "not-an-ip"},                        // invalid as-is
	}
	for _, c := range cases {
		if got := rateLimitBucket(c.in); got != c.want {
			t.Errorf("rateLimitBucket(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestAccountRateLimitKey(t *testing.T) {
	if got := accountRateLimitKey("Alice", 42); got != "ratelimit:user_login:account:id:42" {
		t.Fatalf("account key (existing) = %q", got)
	}
	want := "ratelimit:user_login:account:" + sha256Hex("alice")
	if got := accountRateLimitKey("Alice", 0); got != want {
		t.Fatalf("account key (absent) = %q, want %q", got, want)
	}
	// Case variants of the same name must share one bucket (no budget
	// multiplication by switching case).
	if accountRateLimitKey("ALICE", 0) != accountRateLimitKey("alice", 0) {
		t.Fatal("account key must be case-insensitive for absent accounts")
	}
}

func TestAccountIPRateLimitKey(t *testing.T) {
	if got := accountIPRateLimitKey("Alice", 42, "1.2.3.4"); got != "ratelimit:user_login:account_ip:id:42:1.2.3.4" {
		t.Fatalf("account+ip key (existing) = %q", got)
	}
	want := "ratelimit:user_login:account_ip:" + sha256Hex("alice") + ":1.2.3.4"
	if got := accountIPRateLimitKey("Alice", 0, "1.2.3.4"); got != want {
		t.Fatalf("account+ip key (absent) = %q, want %q", got, want)
	}
}

func TestIPRateLimitKey(t *testing.T) {
	if got := ipRateLimitKey("1.2.3.4"); got != "ratelimit:user_login:ip:1.2.3.4" {
		t.Fatalf("ip key = %q", got)
	}
	if got := v10IPRateLimitKey("1.2.3.4"); got != "ratelimit:user_login_v10:ip:1.2.3.4" {
		t.Fatalf("v10 ip key = %q", got)
	}
}

// --- fixed-window semantics (white-box, controllable clock) ---

func TestStrictFixedWindowDoesNotRenewTTL(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	clock := newFakeClock(base)
	c := NewMemoryCounter(clock.now)

	if _, err := c.IncrFixedWindow(ctx(), "k", IPRateLimitWindow); err != nil {
		t.Fatal(err)
	}
	clock.advance(100 * time.Second)
	if _, err := c.IncrFixedWindow(ctx(), "k", IPRateLimitWindow); err != nil {
		t.Fatal(err)
	}
	// The window still ends at base+900s (fixed window), not base+100s+900s.
	ttl, err := c.TTL(ctx(), "k")
	if err != nil {
		t.Fatal(err)
	}
	if want := IPRateLimitWindow - 100*time.Second; ttl != want {
		t.Fatalf("TTL after second increment = %v, want %v (no sliding renewal)", ttl, want)
	}
}

func TestV10IncrOrRejectRenewsAndDoesNotRenewWhenRejected(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	clock := newFakeClock(base)
	c := NewMemoryCounter(clock.now)

	count, rejected, err := c.IncrOrReject(ctx(), "k", 2, V10LoginIPWindow)
	if err != nil || rejected || count != 1 {
		t.Fatalf("first = (%d, %v, %v), want (1, false, nil)", count, rejected, err)
	}
	clock.advance(30 * time.Second)
	count, rejected, err = c.IncrOrReject(ctx(), "k", 2, V10LoginIPWindow)
	if err != nil || rejected || count != 2 {
		t.Fatalf("second = (%d, %v, %v), want (2, false, nil)", count, rejected, err)
	}
	// The second allowed attempt renewed the window to a full 60s from base+30s.
	ttl, _ := c.TTL(ctx(), "k")
	if ttl != V10LoginIPWindow {
		t.Fatalf("TTL after allowed attempt = %v, want %v (renewed)", ttl, V10LoginIPWindow)
	}

	// At limit: rejected without touching count or TTL.
	clock.advance(10 * time.Second)
	count, rejected, err = c.IncrOrReject(ctx(), "k", 2, V10LoginIPWindow)
	if err != nil || !rejected || count != 2 {
		t.Fatalf("at-limit = (%d, %v, %v), want (2, true, nil)", count, rejected, err)
	}
	ttl, _ = c.TTL(ctx(), "k")
	if ttl != V10LoginIPWindow-10*time.Second {
		t.Fatalf("TTL after rejected attempt = %v, want %v (not renewed)", ttl, V10LoginIPWindow-10*time.Second)
	}
}

func TestStrictWindowResetsAfterExpiry(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	clock := newFakeClock(base)
	c := NewMemoryCounter(clock.now)

	if _, err := c.IncrFixedWindow(ctx(), "k", IPRateLimitWindow); err != nil {
		t.Fatal(err)
	}
	clock.advance(IPRateLimitWindow) // exactly the window boundary
	if _, err := c.IncrFixedWindow(ctx(), "k", IPRateLimitWindow); err != nil {
		t.Fatal(err)
	}
	if got := c.Get("k"); got != 1 {
		t.Fatalf("count after window expiry = %d, want 1 (fresh window)", got)
	}
}

// --- Lua scripts are the documented atomic primitives ---

func TestLuaScriptsDocumented(t *testing.T) {
	for name, s := range map[string]string{
		"incrFixedWindowLua":   incrFixedWindowLua,
		"refundFixedWindowLua": refundFixedWindowLua,
		"v10LoginLimitLua":     v10LoginLimitLua,
	} {
		if strings.TrimSpace(s) == "" {
			t.Fatalf("%s is empty", name)
		}
	}
	if !strings.Contains(incrFixedWindowLua, "INCR") || !strings.Contains(incrFixedWindowLua, "EXPIRE") {
		t.Fatal("incrFixedWindowLua must INCR and EXPIRE")
	}
	if !strings.Contains(refundFixedWindowLua, "DECR") {
		t.Fatal("refundFixedWindowLua must DECR")
	}
	if !strings.Contains(v10LoginLimitLua, "return -1") {
		t.Fatal("v10LoginLimitLua must return -1 at the limit")
	}
}
