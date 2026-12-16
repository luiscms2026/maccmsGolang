// Package ratelimit implements the D11 social-domain shared rate limiter,
// mirroring v11 SocialRateLimiter
// (app/common/service/social/SocialRateLimiter.php). It is the single shared
// component injected into every social up-write path (comment, danmaku,
// chatroom, pm, gbook, report) — one implementation, not one per domain (the
// v11 "全阶段只允许这一份实现" rule).
//
// Two fixed-window primitives are exposed, both backed by Valkey Lua so the
// check-and-set is atomic across processes and goroutines:
//
//   - AcquireWindow / ReleaseWindow: the v10 `cookie($name,'t',$seconds)`
//     cooldown equivalent (SET NX EX). Within windowSec seconds the first
//     call for a (domain, identity) claims the slot and every later call is
//     rejected with too_many_requests; a failed business write calls
//     ReleaseWindow to hand the slot back (v10 only planted the cookie after
//     a successful save).
//   - Assert: the "at most max requests per windowSec" counter (INCR + first
//     EXPIRE). The (max<=0 || window<=0) configuration is treated as
//     "no limit", mirroring v11's assert().
//
// Fail-closed (阶段 19V-3, 作者裁定 2026-09-25): when Valkey is unavailable
// both primitives return ErrTooManyRequests (mapped by the HTTP adapter to 429
// too_many_requests), never a raw Valkey error that would surface as 500. This
// is the inverse of the global ThrottleService / IpBlockService fail-open
// semantics. The caller-facing signal is therefore always "too many requests",
// regardless of whether the limit was genuinely exceeded or the counter could
// not be consulted.
//
// Key layout (the store-level `cmsai:` prefix is applied by the constructor's
// prefix argument, exactly as v11's Cache::store('redis') adds it):
//
//	ratelimit:<domain>:<identity>   — Assert's INCR fixed-window counter
//	window:<domain>:<identity>      — AcquireWindow's SET NX EX cooldown slot
//
// The package is deliberately self-contained: the Valkey command surface is a
// narrow interface so the production go-redis client and test fakes are
// interchangeable, and no HTTP layer, logger or global registry is touched.
// Wiring the real client into gbook.Service / pm.SendService is the
// integrator's step (this package only provides the component).
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// CodeTooManyRequests is the v11 ErrorCode::TooManyRequests machine string,
// mapped by the HTTP adapter to 429 with a Retry-After header.
const CodeTooManyRequests = "too_many_requests"

// Error is a structured rate-limit failure. Code is the v11 machine string
// (too_many_requests -> 429); RetryAfter is the Retry-After header value. The
// same Error shape carries both the "genuinely over the limit" and the
// fail-closed "Valkey unavailable" outcomes, so callers never see a 500.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "ratelimit: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// RetryAfterSeconds returns the Retry-After header value in whole seconds,
// truncating toward zero like v11's int cast.
func (e *Error) RetryAfterSeconds() int {
	if e == nil {
		return 0
	}
	return int(e.RetryAfter / time.Second)
}

// ErrTooManyRequests is the sentinel for the 429 outcome, comparable via
// errors.Is with any per-call Error carrying CodeTooManyRequests.
var ErrTooManyRequests = &Error{Code: CodeTooManyRequests}

// Code returns the v11 machine code of err, or "" when err is not a ratelimit
// Error (possibly wrapped). It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not a ratelimit Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// The two Lua scripts mirror v11 SocialRateLimiter verbatim. Both return the
// decisive integer so the caller compares against the threshold in-process
// (atomic read-and-check, no separate GET).
const (
	// incrFixedWindowLua atomically INCRs and, on the first call of a window
	// (count == 1), sets the key TTL. Returning the post-INCR count lets the
	// caller reject without a second round-trip.
	incrFixedWindowLua = `local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count`

	// acquireWindowLua is SET key 1 NX EX ttl: 1 when the slot was claimed,
	// 0 when it already exists (still cooling down).
	acquireWindowLua = `if redis.call('SET', KEYS[1], '1', 'NX', 'EX', ARGV[1]) then
  return 1
end
return 0`
)

// client is the narrow Valkey command surface the limiter needs, expressed in
// plain Go types so the real go-redis client and test fakes are
// interchangeable. There is deliberately no GET of values back and no flush
// command: the limiter can only INCR/SET/DEL its own keys and read their TTL.
type client interface {
	Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error)
	Del(ctx context.Context, key string) error
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// SocialRateLimiter is the shared social rate limiter. It is safe for
// concurrent use; the atomicity lives in the Valkey Lua scripts.
type SocialRateLimiter struct {
	client client
	prefix string
}

// New returns a SocialRateLimiter over the given client. prefix is the
// store-level physical key prefix (the v11 `cmsai:` framework prefix, or an
// extra project/environment isolation layer); it may be empty. A nil client
// means "no Valkey": every limiter call fails closed with ErrTooManyRequests
// (never a panic, never a nil pass).
func New(c client, prefix string) *SocialRateLimiter {
	return &SocialRateLimiter{client: c, prefix: prefix}
}

// NewFromRedis returns a SocialRateLimiter backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
func NewFromRedis(cmd redis.Cmdable, prefix string) *SocialRateLimiter {
	return New(redisClient{cmd: cmd}, prefix)
}

// Assert implements the "at most max requests per windowSec" gate (v11
// SocialRateLimiter::assert). A non-nil error means the identity exceeded the
// window (or Valkey was unavailable, fail-closed) and maps to
// too_many_requests. max<=0 || windowSec<=0 means "no limit" and never errors.
func (l *SocialRateLimiter) Assert(domain, identity string, max, windowSec int) error {
	if max <= 0 || windowSec <= 0 {
		return nil
	}

	count, err := l.incrementFixedWindow(domain, identity, windowSec)
	if err != nil {
		// Fail-closed: Valkey unavailable is reported as "too many requests",
		// with the full window as the Retry-After fallback.
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(windowSec) * time.Second}
	}

	if count > int64(max) {
		remaining := l.ttl(counterKey(domain, identity), windowSec)
		return &Error{
			Code:       CodeTooManyRequests,
			RetryAfter: time.Duration(retryAfterSeconds(remaining, windowSec)) * time.Second,
		}
	}
	return nil
}

// AcquireWindow claims the one-slot cooldown for (domain, identity) within
// windowSec seconds (v11 SocialRateLimiter::acquireWindow). A non-nil error
// means the identity is still cooling down (or Valkey was unavailable,
// fail-closed) and maps to too_many_requests. windowSec<=0 means "no limit".
// The caller must call ReleaseWindow when the business write fails, mirroring
// v10 planting the cookie only after a successful save.
func (l *SocialRateLimiter) AcquireWindow(domain, identity string, windowSec int) error {
	if windowSec <= 0 {
		return nil
	}

	acquired, err := l.clientEval(acquireWindowLua, windowKey(domain, identity), windowSec)
	if err != nil {
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(windowSec) * time.Second}
	}
	if acquired != 1 {
		remaining := l.ttl(windowKey(domain, identity), windowSec)
		return &Error{
			Code:       CodeTooManyRequests,
			RetryAfter: time.Duration(retryAfterSeconds(remaining, windowSec)) * time.Second,
		}
	}
	return nil
}

// ReleaseWindow returns a slot claimed by AcquireWindow (v11
// SocialRateLimiter::releaseWindow). It is best-effort: a Valkey failure is
// swallowed because failing to release only makes the caller wait out one
// window and never changes the business outcome.
func (l *SocialRateLimiter) ReleaseWindow(domain, identity string) {
	if l.client == nil {
		return
	}
	_ = l.client.Del(context.Background(), l.physicalKey(windowKey(domain, identity)))
}

// incrementFixedWindow runs the INCR + first-EXPIRE Lua script and returns the
// post-INCR count, or an error when the counter could not be consulted.
func (l *SocialRateLimiter) incrementFixedWindow(domain, identity string, windowSec int) (int64, error) {
	return l.clientEval(incrFixedWindowLua, counterKey(domain, identity), windowSec)
}

// clientEval evaluates script on the physical counter/slot key. A nil client
// fails closed (no Valkey -> too many requests), so a mis-assembled limiter can
// never silently pass requests through.
func (l *SocialRateLimiter) clientEval(script, logicalKey string, arg int) (int64, error) {
	if l.client == nil {
		return 0, fmt.Errorf("ratelimit: valkey client is nil")
	}
	return l.client.Eval(context.Background(), script, []string{l.physicalKey(logicalKey)}, arg)
}

// ttl returns the remaining window in whole seconds, falling back to the whole
// window when the key is absent/persistent or the TTL read fails, mirroring
// v11 SocialRateLimiter::ttl.
func (l *SocialRateLimiter) ttl(logicalKey string, window int) int {
	if l.client == nil {
		return window
	}
	d, err := l.client.TTL(context.Background(), l.physicalKey(logicalKey))
	if err != nil {
		return window
	}
	sec := int(d / time.Second)
	if sec <= 0 {
		return window
	}
	return sec
}

// retryAfterSeconds mirrors v11's `max(1, ttl)`: at least one second, and the
// whole window when the remaining TTL is unknown.
func retryAfterSeconds(ttlSec, window int) int {
	s := ttlSec
	if s <= 0 {
		s = window
	}
	if s < 1 {
		s = 1
	}
	return s
}

// counterKey builds the Assert INCR key: ratelimit:<domain>:<identity>.
func counterKey(domain, identity string) string {
	return "ratelimit:" + domain + ":" + identity
}

// windowKey builds the AcquireWindow slot key: window:<domain>:<identity>.
func windowKey(domain, identity string) string {
	return "window:" + domain + ":" + identity
}

// physicalKey applies the store-level prefix to a logical key.
func (l *SocialRateLimiter) physicalKey(key string) string {
	return l.prefix + key
}

// redisClient adapts a go-redis command surface to the narrow client interface.
type redisClient struct {
	cmd redis.Cmdable
}

func (r redisClient) Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error) {
	res, err := r.cmd.Eval(ctx, script, keys, args...).Result()
	if err != nil {
		return 0, err
	}
	switch n := res.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case string:
		v, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("ratelimit: eval returned non-integer %q", n)
		}
		return v, nil
	default:
		return 0, fmt.Errorf("ratelimit: eval returned %T (%v), want integer", res, res)
	}
}

func (r redisClient) Del(ctx context.Context, key string) error {
	return r.cmd.Del(ctx, key).Err()
}

func (r redisClient) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.cmd.TTL(ctx, key).Result()
}
