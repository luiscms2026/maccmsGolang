package recommendflow

import (
	"context"
	"testing"
	"time"
)

// keyRecordingStore wraps a memRateStore and records the raw key passed to
// IncrementFixedWindow, so tests can assert the key shape (mid must be absent).
type keyRecordingStore struct {
	*memRateStore
	keys []string
}

func (k *keyRecordingStore) IncrementFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	k.keys = append(k.keys, key)
	return k.memRateStore.IncrementFixedWindow(ctx, key, window)
}

func TestRateLimiterAllowsWithinQuotaThenRejects(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	store := newMemRateStore(clock.now)
	l := NewRateLimiter(store, "")

	for i := 0; i < RateLimitMax; i++ {
		if err := l.Assert(context.Background(), "203.0.113.21"); err != nil {
			t.Fatalf("Assert #%d = %v, want nil (within 30/60s quota)", i+1, err)
		}
	}
	err := l.Assert(context.Background(), "203.0.113.21")
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Assert #31 err = %v, want too_many_requests", err)
	}
	ra := RetryAfterSeconds(err)
	if ra < 1 || ra > 60 {
		t.Fatalf("RetryAfterSeconds = %d, want [1,60]", ra)
	}
}

func TestRateLimiterRetryAfterIsRemainingWindow(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	clock := newFakeClock(base)
	store := newMemRateStore(clock.now)
	l := NewRateLimiter(store, "")

	for i := 0; i < RateLimitMax; i++ {
		_ = l.Assert(context.Background(), "203.0.113.22")
	}
	// Advance 20s into the window: the remaining TTL is now ~40s.
	clock.advance(20 * time.Second)
	err := l.Assert(context.Background(), "203.0.113.22")
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("err = %v, want too_many_requests", err)
	}
	ra := RetryAfterSeconds(err)
	if ra < 39 || ra > 41 {
		t.Fatalf("RetryAfterSeconds = %d, want ~40 (remaining window)", ra)
	}
}

func TestRateLimiterWindowResets(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	clock := newFakeClock(base)
	store := newMemRateStore(clock.now)
	l := NewRateLimiter(store, "")

	for i := 0; i < RateLimitMax; i++ {
		_ = l.Assert(context.Background(), "203.0.113.23")
	}
	if err := l.Assert(context.Background(), "203.0.113.23"); Code(err) != CodeTooManyRequests {
		t.Fatalf("err = %v, want too_many_requests at the quota edge", err)
	}

	// After the 60s window rolls over, the counter resets and one more request
	// is allowed (INCR starts a fresh window).
	clock.advance(61 * time.Second)
	if err := l.Assert(context.Background(), "203.0.113.23"); err != nil {
		t.Fatalf("Assert after window rollover = %v, want nil", err)
	}
}

func TestRateLimiterFailClosed(t *testing.T) {
	store := newMemRateStore(nil)
	store.fail = context.DeadlineExceeded
	l := NewRateLimiter(store, "")

	err := l.Assert(context.Background(), "203.0.113.24")
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("err = %v, want too_many_requests (fail-closed)", err)
	}
	if ra := RetryAfter(err); ra != RateLimitWindow {
		t.Fatalf("RetryAfter = %v, want %v (window fallback)", ra, RateLimitWindow)
	}
}

func TestRateLimiterKeyExcludesMidAndUsesDomain(t *testing.T) {
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	rec := &keyRecordingStore{memRateStore: newMemRateStore(clock.now)}
	l := NewRateLimiter(rec, "p:")

	_ = l.Assert(context.Background(), "203.0.113.25")
	if len(rec.keys) != 1 {
		t.Fatalf("keys recorded = %d, want 1", len(rec.keys))
	}
	// prefix + ratelimit:<domain>:<identity> — the mid is not part of the key.
	if want := "p:ratelimit:recommend:203.0.113.25"; rec.keys[0] != want {
		t.Fatalf("rate key = %q, want %q", rec.keys[0], want)
	}
}

func TestRateLimiterDistinctIPsIndependent(t *testing.T) {
	store := newMemRateStore(nil)
	l := NewRateLimiter(store, "")

	for i := 0; i < RateLimitMax; i++ {
		_ = l.Assert(context.Background(), "203.0.113.26")
	}
	if err := l.Assert(context.Background(), "203.0.113.26"); Code(err) != CodeTooManyRequests {
		t.Fatalf("err = %v, want too_many_requests", err)
	}
	// A different IP is unaffected.
	if err := l.Assert(context.Background(), "203.0.113.99"); err != nil {
		t.Fatalf("Assert(different ip) = %v, want nil", err)
	}
}

func TestRateLimiterNilStorePassesThrough(t *testing.T) {
	l := NewRateLimiter(nil, "")
	if err := l.Assert(context.Background(), "203.0.113.27"); err != nil {
		t.Fatalf("Assert with nil store = %v, want nil (pass through)", err)
	}
}

// fakeClock is a deterministic clock for window rollover tests.
type fakeClock struct {
	t time.Time
}

func newFakeClock(base time.Time) *fakeClock {
	return &fakeClock{t: base}
}

func (c *fakeClock) now() time.Time {
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.t = c.t.Add(d)
}
