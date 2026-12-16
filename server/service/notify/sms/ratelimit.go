package sms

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

// Assert implements RateLimiter. max <= 0 or windowSeconds <= 0 disables the
// limit (returns nil), matching the v11 contract.
func (l *FixedWindowLimiter) Assert(_ context.Context, domain, identity string, max, windowSeconds int) error {
	if max <= 0 || windowSeconds <= 0 {
		return nil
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
	if st.count > max {
		return ErrTooManyRequests
	}
	return nil
}
