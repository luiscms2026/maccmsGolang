// Package authlimit implements the D08 「登录限流」 slice of the member
// authentication path (v11 UserAuthService::loginReturningUser's strict
// three-dimension limiter and the v10 fixed-window login limiter,
// app/common/service/UserAuthService.php:841-935, :1286-1329, :1348-1395,
// :1435-1476). It is the slice the auth package declares out of scope:
// "the strict_rate_limit / v10 fixed-window login limiter".
//
// It owns exactly the rate-limit decisions around one credential login:
//
//   - strict 模式 (config.user.strict_rate_limit): three fixed-window
//     dimensions checked in order — IP 30/15min, 账号+IP 5/15min, 纯账号
//     50/15min. Each dimension is INCR'd before the password is verified; the
//     first increment that crosses its own maximum rejects the whole attempt
//     with too_many_requests + Retry-After (taken from that key's remaining
//     TTL, falling back to the 900s window). On success the account+IP and
//     account dimensions are deleted wholesale and the IP dimension is only
//     refunded by the one count this attempt consumed (never cleared), so a
//     successful login does not keep occupying the failed-login quota.
//   - v10 模式 (the default): a single IP dimension, 10 attempts per 60s. Each
//     allowed attempt renews the window to a full 60s; once the counter is at
//     the limit the attempt is rejected without touching the key or its TTL.
//     Successes also count and are never refunded.
//   - fail-closed: any counter-backend failure (the Valkey Lua commands in
//     production) is normalized to too_many_requests (429) rather than a 500,
//     for both the pre-verification gate and the post-success clearing.
//
// This slice is pure logic over an injected Counter (see counter.go); it never
// talks to Valkey directly and owns no HTTP adapter, no public registration
// and no store. The account dimension is keyed by the resolved member id when
// the account exists, otherwise by sha256(lowercase(normalized name)), so
// case variants of the same name share one bucket and cannot multiply the
// budget (v11 accountRateLimitKey / accountIpRateLimitKey). IP keys aggregate
// IPv6 to /64 and unmap IPv4-mapped IPv6 to the plain IPv4 form, mirroring
// ClientIp::rateLimitBucket (app/common/util/ClientIp.php:131).
package authlimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// Strict fixed-window dimensions (v11 IP_RATE_LIMIT_* / ACCOUNT_IP_RATE_LIMIT_*
// / ACCOUNT_RATE_LIMIT_*, app/common/service/UserAuthService.php:105-123).
const (
	// IPRateLimitWindow / IPRateLimitMax are the strict IP dimension: at most
	// 30 login attempts per 15 minutes from one source address.
	IPRateLimitWindow = 900 * time.Second
	IPRateLimitMax    = 30

	// AccountIPRateLimitWindow / AccountIPRateLimitMax are the strict account+IP
	// dimension: at most 5 attempts per 15 minutes for one account from one IP.
	AccountIPRateLimitWindow = 900 * time.Second
	AccountIPRateLimitMax    = 5

	// AccountRateLimitWindow / AccountRateLimitMax are the strict pure-account
	// dimension: at most 50 attempts per 15 minutes for one account regardless
	// of source address.
	AccountRateLimitWindow = 900 * time.Second
	AccountRateLimitMax    = 50
)

// v10 default-mode IP dimension (v11 V10_LOGIN_IP_LIMIT / V10_LOGIN_IP_WINDOW,
// app/common/service/UserAuthService.php:141-142): 10 attempts per 60 seconds.
const (
	V10LoginIPLimit  = 10
	V10LoginIPWindow = 60 * time.Second
)

// CodeTooManyRequests is the v11 machine code carried by a rate-limit
// rejection (reference/raw/errors.tsv TooManyRequests -> too_many_requests).
const CodeTooManyRequests = "too_many_requests"

// ErrTooManyRequests is the sentinel every rate-limit rejection matches via
// errors.Is. The HTTP adapter maps it to 429.
var ErrTooManyRequests = errors.New("member/authlimit: too_many_requests")

// RateLimitError is the rate-limit rejection error. It carries Retry-After so
// the HTTP adapter can emit the 429 + Retry-After header pair; errors.Is(err,
// ErrTooManyRequests) is always true. Retry-After is never less than 1 second.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string { return ErrTooManyRequests.Error() }

// Unwrap makes errors.Is(err, ErrTooManyRequests) match the sentinel.
func (e *RateLimitError) Unwrap() error { return ErrTooManyRequests }

// Code returns the v11 machine code for err (CodeTooManyRequests for any
// rate-limit rejection, "" otherwise).
func Code(err error) string {
	if errors.Is(err, ErrTooManyRequests) {
		return CodeTooManyRequests
	}
	return ""
}

// Limiter enforces the member login rate limit over an injected Counter. It is
// the pre-verification gate and the post-success clearing hook; the caller
// (the auth slice's HTTP adapter or the integrator wiring the two slices)
// resolves config.user.strict_rate_limit and passes it as strict.
type Limiter struct {
	counter Counter
}

// New returns a Limiter backed by counter. A nil counter falls back to a
// fail-closed backend (every operation fails), so a mis-wired limiter rejects
// with too_many_requests rather than panicking.
func New(counter Counter) *Limiter {
	if counter == nil {
		counter = failingCounter{}
	}
	return &Limiter{counter: counter}
}

// Check runs the pre-verification rate-limit gate for one login attempt and
// returns nil when the attempt may proceed, or a *RateLimitError (errors.Is
// ErrTooManyRequests) when the attempt is over any dimension's limit or the
// counter backend failed (fail-closed). name is the already-normalized
// (trimmed) login name; userID is the resolved member id, or 0 when the
// account does not exist (the account dimension then falls back to
// sha256(lowercase(name))); ip is the request source address. strict selects
// the three strict dimensions; false selects the v10 single-IP dimension.
//
// The caller must invoke it after the account lookup and before password
// verification, and must not invoke OnSuccess when Check returns an error.
func (l *Limiter) Check(ctx context.Context, name string, userID uint32, ip string, strict bool) error {
	if strict {
		return l.checkStrict(ctx, name, userID, ip)
	}
	return l.checkV10(ctx, ip)
}

// checkStrict mirrors v11's strict branch: IP, then account+IP, then account,
// each INCR'd and threshold-checked in that order before the password is
// verified.
func (l *Limiter) checkStrict(ctx context.Context, name string, userID uint32, ip string) error {
	ipKey := ipRateLimitKey(ip)
	accountIPKey := accountIPRateLimitKey(name, userID, ip)
	accountKey := accountRateLimitKey(name, userID)

	ipCount, err := l.counter.IncrFixedWindow(ctx, ipKey, IPRateLimitWindow)
	if err != nil {
		return l.failClosed(IPRateLimitWindow)
	}
	if ipCount > IPRateLimitMax {
		return l.tooManyRequests(ctx, ipKey, IPRateLimitWindow)
	}

	accountIPCount, err := l.counter.IncrFixedWindow(ctx, accountIPKey, AccountIPRateLimitWindow)
	if err != nil {
		return l.failClosed(AccountIPRateLimitWindow)
	}
	if accountIPCount > AccountIPRateLimitMax {
		return l.tooManyRequests(ctx, accountIPKey, AccountIPRateLimitWindow)
	}

	accountCount, err := l.counter.IncrFixedWindow(ctx, accountKey, AccountRateLimitWindow)
	if err != nil {
		return l.failClosed(AccountRateLimitWindow)
	}
	if accountCount > AccountRateLimitMax {
		return l.tooManyRequests(ctx, accountKey, AccountRateLimitWindow)
	}

	return nil
}

// checkV10 mirrors v11's assertV10LoginIpLimit: a single IP dimension whose
// counter renews to the full window on each allowed attempt and is untouched
// when already at the limit.
func (l *Limiter) checkV10(ctx context.Context, ip string) error {
	key := v10IPRateLimitKey(ip)

	_, rejected, err := l.counter.IncrOrReject(ctx, key, V10LoginIPLimit, V10LoginIPWindow)
	if err != nil {
		return l.failClosed(V10LoginIPWindow)
	}
	if rejected {
		return l.tooManyRequests(ctx, key, V10LoginIPWindow)
	}
	return nil
}

// OnSuccess runs after a successful credential login. In strict mode it clears
// the account+IP and account dimensions entirely and refunds exactly one IP
// count; in v10 mode it is a no-op (successes also count and are never
// refunded). Any counter-backend failure is normalized to a *RateLimitError so
// the caller returns 429 rather than 500 and does not issue a token while the
// limiter backend is unavailable. The caller must only invoke it after the
// password/status checks have all passed, and must not invoke it when Check
// returned an error.
func (l *Limiter) OnSuccess(ctx context.Context, name string, userID uint32, ip string, strict bool) error {
	if !strict {
		return nil
	}

	accountIPKey := accountIPRateLimitKey(name, userID, ip)
	accountKey := accountRateLimitKey(name, userID)
	ipKey := ipRateLimitKey(ip)

	if err := l.counter.Delete(ctx, accountIPKey); err != nil {
		return l.failClosed(AccountIPRateLimitWindow)
	}
	if err := l.counter.Delete(ctx, accountKey); err != nil {
		return l.failClosed(AccountRateLimitWindow)
	}
	if err := l.counter.Refund(ctx, ipKey); err != nil {
		return l.failClosed(IPRateLimitWindow)
	}
	return nil
}

// tooManyRequests returns a *RateLimitError whose Retry-After is the key's
// remaining TTL (at least 1 second), falling back to fallback when the TTL is
// absent or unreadable.
func (l *Limiter) tooManyRequests(ctx context.Context, key string, fallback time.Duration) error {
	retryAfter := fallback
	if ttl, err := l.counter.TTL(ctx, key); err == nil && ttl > 0 {
		retryAfter = ttl
	}
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return &RateLimitError{RetryAfter: retryAfter}
}

// failClosed returns a *RateLimitError with Retry-After equal to the whole
// window (v11 fail-closed: a counter-backend failure is a 429, never a 500).
func (l *Limiter) failClosed(window time.Duration) error {
	return &RateLimitError{RetryAfter: window}
}

// ipRateLimitKey mirrors v11 ratelimit:user_login:ip:<bucket>.
func ipRateLimitKey(ip string) string {
	return "ratelimit:user_login:ip:" + rateLimitBucket(ip)
}

// accountRateLimitKey mirrors v11 ratelimit:user_login:account:{id:<id> |
// <sha256(lower(name))>}: existing accounts are keyed by id (case/accent
// independent, matching the DB collation's notion of "same account"), absent
// accounts by sha256 of the lowercased normalized name.
func accountRateLimitKey(name string, userID uint32) string {
	if userID != 0 {
		return "ratelimit:user_login:account:id:" + strconv.FormatUint(uint64(userID), 10)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return "ratelimit:user_login:account:" + hex.EncodeToString(sum[:])
}

// accountIPRateLimitKey mirrors v11 ratelimit:user_login:account_ip:{id:<id> |
// <sha256(lower(name))>}:<bucket>: the account identifier uses the same rules
// as accountRateLimitKey, and the IP part reuses rateLimitBucket.
func accountIPRateLimitKey(name string, userID uint32, ip string) string {
	bucket := rateLimitBucket(ip)
	if userID != 0 {
		return "ratelimit:user_login:account_ip:id:" + strconv.FormatUint(uint64(userID), 10) + ":" + bucket
	}
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return "ratelimit:user_login:account_ip:" + hex.EncodeToString(sum[:]) + ":" + bucket
}

// v10IPRateLimitKey mirrors v11 ratelimit:user_login_v10:ip:<bucket>.
func v10IPRateLimitKey(ip string) string {
	return "ratelimit:user_login_v10:ip:" + rateLimitBucket(ip)
}

// rateLimitBucket mirrors v11 ClientIp::rateLimitBucket
// (app/common/util/ClientIp.php:131): IPv4 (including IPv4-mapped IPv6, which
// is unmapped back to the plain IPv4 text) is returned as-is so limit keys are
// per single address; real IPv6 is aggregated to its /64 prefix (16 hex chars
// + "::/64"); an unparseable address is returned verbatim.
func rateLimitBucket(ip string) string {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ip
	}
	if v4 := parsed.To4(); v4 != nil {
		return v4.String()
	}
	b := parsed.To16()
	return hex.EncodeToString(b[:8]) + "::/64"
}
