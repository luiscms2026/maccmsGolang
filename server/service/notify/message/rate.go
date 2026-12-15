package message

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is the fixed-window rate limit the broadcast path depends on
// (v11 SocialRateLimiter::assert, a D11 concern). Assert increments the
// (domain, identity) counter and returns a non-nil error when the request is
// over the limit; the service normalizes any such error to
// ErrTooManyRequests (v11 fail-closed: a backing-store failure is also a
// too_many_requests). max <= 0 or windowSeconds <= 0 disables the limit.
//
// The message slice defines this minimal interface (the caller defines the
// contract it needs); the integrator wires the one shared social rate limiter
// behind it. FixedWindowLimiter is the in-memory test/local double.
type RateLimiter interface {
	Assert(ctx context.Context, domain, identity string, max, windowSeconds int) error
}

// BroadcastRateDomain is the v11 rate-limit domain for broadcasts
// (NotifyService::adminCreate uses 'notify_broadcast').
const BroadcastRateDomain = "notify_broadcast"

// DefaultBroadcastRateMax / DefaultBroadcastRateWindow are the v11
// config.notify defaults (3 per 60s).
const (
	DefaultBroadcastRateMax    = 3
	DefaultBroadcastRateWindow = 60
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

// Assert implements RateLimiter.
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
