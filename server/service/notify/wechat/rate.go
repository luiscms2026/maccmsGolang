package wechat

import (
	"context"
	"sync"
	"time"
)

// FixedWindowLimiter is an in-memory fixed-window counter matching v11
// SocialRateLimiter's INCR + EXPIRE semantics: the first increment in a window
// starts a windowSeconds TTL, every increment in that window counts, and the
// window resets once windowSeconds elapse from that first increment. It is a
// test/local double only — not shared across processes — and must not be used
// to enforce limits in production.
type FixedWindowLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	windows map[string]windowState
}

type windowState struct {
	start time.Time
	count int
}

// NewFixedWindowLimiter returns a FixedWindowLimiter. now defaults to time.Now;
// tests may inject a controllable clock.
func NewFixedWindowLimiter(now func() time.Time) *FixedWindowLimiter {
	if now == nil {
		now = time.Now
	}
	return &FixedWindowLimiter{now: now, windows: make(map[string]windowState)}
}

// Increment implements RateLimiter. It always increments (even past the limit,
// matching v11's "count even when already over" semantics) and returns the
// count after this increment. It never returns a non-nil error.
func (l *FixedWindowLimiter) Increment(_ context.Context, domain, identity string, windowSeconds int) (int, error) {
	if windowSeconds <= 0 {
		// A non-positive window cannot form a fixed window; return the
		// increment as a no-op (count 1) so the caller's `count > max` check
		// behaves as it would with an immediately-expiring window.
		return 1, nil
	}

	now := l.now()
	window := time.Duration(windowSeconds) * time.Second
	key := domain + ":" + identity

	l.mu.Lock()
	defer l.mu.Unlock()

	st := l.windows[key]
	if now.Sub(st.start) >= window {
		st = windowState{start: now}
	}
	st.count++
	l.windows[key] = st
	return st.count, nil
}
