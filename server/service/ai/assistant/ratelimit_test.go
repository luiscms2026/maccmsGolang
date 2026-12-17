package assistant

import (
	"context"
	"testing"
	"time"
)

func TestMemoryRateLimiterAnchoredWindow(t *testing.T) {
	m := NewMemoryRateLimiter()
	base := time.Date(2026, 1, 1, 0, 0, 59, 0, time.UTC)
	m.SetNow(func() time.Time { return base })

	// Two allowed calls within the anchored 60s window.
	for i := 0; i < 2; i++ {
		if err := m.Assert(context.Background(), "d", "a:1", 2, 60); err != nil {
			t.Fatalf("call %d: unexpected err %v", i, err)
		}
	}

	// Crossing the wall-clock minute boundary (59s → 60s) must NOT reset the
	// window: the window is anchored at its first call and expires 60s later.
	m.SetNow(func() time.Time { return base.Add(1 * time.Second) })
	if err := m.Assert(context.Background(), "d", "a:1", 2, 60); Code(err) != CodeTooManyRequests {
		t.Fatalf("3rd call after minute boundary: code = %q, want too_many_requests (anchored window)", Code(err))
	}

	// After the anchored window expires (>= 119s), a fresh window starts.
	m.SetNow(func() time.Time { return base.Add(61 * time.Second) })
	if err := m.Assert(context.Background(), "d", "a:1", 2, 60); err != nil {
		t.Fatalf("call after window expiry: unexpected err %v", err)
	}
}

func TestMemoryRateLimiterUnlimited(t *testing.T) {
	m := NewMemoryRateLimiter()
	for i := 0; i < 100; i++ {
		if err := m.Assert(context.Background(), "d", "a:1", 0, 0); err != nil {
			t.Fatalf("unlimited (max=0) call %d: unexpected err %v", i, err)
		}
	}
}

func TestMemoryRateLimiterPerIdentityIsolation(t *testing.T) {
	m := NewMemoryRateLimiter()
	// max=1: the first call succeeds, the second is over the limit.
	if err := m.Assert(context.Background(), "d", "a:1", 1, 60); err != nil {
		t.Fatalf("identity a:1 first call: unexpected err %v", err)
	}
	if err := m.Assert(context.Background(), "d", "a:1", 1, 60); Code(err) != CodeTooManyRequests {
		t.Fatalf("identity a:1 overflow: code = %q, want too_many_requests", Code(err))
	}
	// A different identity is unaffected.
	if err := m.Assert(context.Background(), "d", "a:2", 1, 60); err != nil {
		t.Fatalf("identity a:2 first call: unexpected err %v", err)
	}
}
