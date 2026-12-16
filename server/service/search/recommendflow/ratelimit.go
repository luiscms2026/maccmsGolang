package recommendflow

import (
	"context"
	"errors"
	"time"
)

// Rate-limit constants mirroring v11 RecommendService + SocialRateLimiter.
const (
	// RateLimitDomain is the SocialRateLimiter domain (v11 RATE_LIMIT_DOMAIN).
	RateLimitDomain = "recommend"
	// RateLimitMax is the per-window quota (v11 RATE_LIMIT_MAX, 30).
	RateLimitMax = 30
	// RateLimitWindow is the fixed window length (v11 RATE_LIMIT_WINDOW, 60s).
	RateLimitWindow = 60 * time.Second
	// CodeTooManyRequests maps to 429 + Retry-After (v11 ErrorCode::TooManyRequests).
	CodeTooManyRequests = "too_many_requests"
)

// RateError is the structured 429 rejection from the recommend rate limiter.
// Code is the v11 machine string; RetryAfter is the Retry-After duration.
type RateError struct {
	Code       string
	RetryAfter time.Duration
}

func (e *RateError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "recommendflow: " + e.Code
}

// Is reports whether target is a RateError with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *RateError) Is(target error) bool {
	t, ok := target.(*RateError)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// ErrTooManyRequests is the sentinel for the 429 rejection, comparable via
// errors.Is.
var ErrTooManyRequests = &RateError{Code: CodeTooManyRequests}

// Code returns the v11 machine code carried by err ("too_many_requests"), or ""
// when err is not a RateError (possibly wrapped).
func Code(err error) string {
	var e *RateError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not a RateError carrying one.
func RetryAfter(err error) time.Duration {
	var e *RateError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// RetryAfterSeconds returns the Retry-After value in whole seconds (>= 1 for a
// rejection), mirroring v11 max(1, ttl).
func RetryAfterSeconds(err error) int {
	d := RetryAfter(err)
	if d <= 0 {
		return 0
	}
	return int(d / time.Second)
}

// RateStore is the Valkey boundary for the fixed-window counter (v11
// SocialRateLimiter::INCR_FIXED_WINDOW_LUA + ::ttl).
type RateStore interface {
	// IncrementFixedWindow atomically INCRs key and, on the first increment,
	// sets EXPIRE window (v11 Lua: INCR; if count==1 then EXPIRE window). It
	// returns the new count.
	IncrementFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error)
	// TTL returns the key's remaining TTL. It must return the full window when
	// the key is absent or the read fails (v11 SocialRateLimiter::ttl
	// fallback: `$ttl > 0 ? $ttl : $window`).
	TTL(ctx context.Context, key string, window time.Duration) time.Duration
}

// RateLimiter implements Limiter over a RateStore, mirroring v11
// SocialRateLimiter::assert(domain, identity, max, window) with the recommend
// constants (domain "recommend", 60s / 30). It is fail-closed: a store failure
// rejects with too_many_requests + Retry-After = window, matching v11's
// fail-closed ruling (a limiter outage must not silently drop the rate limit).
type RateLimiter struct {
	store  RateStore
	prefix string
	max    int
	window time.Duration
}

// NewRateLimiter returns a RateLimiter backed by store. prefix is prepended to
// every counter key (the project/environment/site namespace); it may be empty.
func NewRateLimiter(store RateStore, prefix string) *RateLimiter {
	return &RateLimiter{store: store, prefix: prefix, max: RateLimitMax, window: RateLimitWindow}
}

// key builds the business counter key (v11 SocialRateLimiter::key):
// ratelimit:<domain>:<identity>. The mid is deliberately absent (v11: 换 mid
// 不能绕过同 IP 的 30 次 / 60 秒).
func (l *RateLimiter) key(identity string) string {
	return "ratelimit:" + RateLimitDomain + ":" + identity
}

// Assert implements Limiter. It increments the fixed-window counter and rejects
// when the count exceeds max, mirroring v11 SocialRateLimiter::assert:
//
//   - store failure → 429 with Retry-After = window (fail-closed);
//   - count > max → 429 with Retry-After = max(1s, remaining TTL).
func (l *RateLimiter) Assert(ctx context.Context, ipBucket string) error {
	if l.store == nil {
		return nil // no limiter wired: pass through
	}
	key := l.prefix + l.key(ipBucket)

	count, err := l.store.IncrementFixedWindow(ctx, key, l.window)
	if err != nil {
		return &RateError{Code: CodeTooManyRequests, RetryAfter: l.window}
	}
	if count <= int64(l.max) {
		return nil
	}

	retry := l.store.TTL(ctx, key, l.window)
	if retry < time.Second {
		retry = time.Second
	}
	return &RateError{Code: CodeTooManyRequests, RetryAfter: retry}
}
