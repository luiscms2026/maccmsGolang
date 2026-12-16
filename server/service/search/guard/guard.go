// Package guard implements the D04 `GET /api/search` access gate: the
// `search.enabled` switch (403 search_disabled), the `search.verify` +
// X-Verify-Token gate (403 search_verification_required), and the per-identity
// rate limit with same-parameter short-lock dedupe (429 too_many_requests +
// Retry-After). It mirrors v11 SearchApiGuard::assertAllowed
// (app/common/service/search/SearchApiGuard.php) plus SearchService's
// assertEnabled / assertVerified (app/common/service/SearchService.php:876-900).
//
// The rate limit and dedupe counters live in Valkey only (one Lua script
// atomically does the SET NX EX dedupe claim and the INCR/EXPIRE rate window),
// so concurrent requests cannot double-count or both pass. `api_rate_max = 0`
// disables the rate limit and `api_dedupe_sec = 0` disables the dedupe; when
// both are off the guard never touches Valkey. Any Valkey failure (connection,
// timeout, WRONGTYPE, malformed result) makes the rate-limit check pass the
// request through — a limiter outage must never turn search into a 500 or a
// hang (v11 "故障放行").
//
// The verify gate is deliberately the opposite on Valkey failure: v11
// VerifyChallengeService::check returns false when Valkey is unreachable, so a
// verify-enabled search with an unverifiable token is rejected (403), never let
// through. The guard expresses that through the VerifyChecker contract.
//
// The package is pure logic plus two narrow boundaries: Store (the Valkey EVAL
// boundary) and VerifyChecker (the pass-token check). A go-redis adapter is in
// redis.go; tests run against an in-memory Store that reproduces the Lua script
// semantics (including TTL expiry). Wiring the real Valkey client, the
// ConfigService snapshot and the VerifyChallengeService adapter is the
// integrator's job (issues.md D04 / inventory.json#D04.gaps[4]).
package guard

import (
	"context"
	"errors"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeSearchDisabled maps to 403 (v11 ErrorCode::SearchDisabled).
	CodeSearchDisabled = "search_disabled"
	// CodeSearchVerificationRequired maps to 403
	// (v11 ErrorCode::SearchVerificationRequired).
	CodeSearchVerificationRequired = "search_verification_required"
	// CodeTooManyRequests maps to 429 + Retry-After
	// (v11 ErrorCode::TooManyRequests).
	CodeTooManyRequests = "too_many_requests"
)

// Factory defaults of the `search` scope (v11 ConfigService::SEARCH_DEFAULTS).
// The ConfigProvider resolves these when the stored config omits a key; the
// guard itself only clamps to the read-side bounds (normalizeConfig), matching
// SearchApiGuard::assertAllowed which reads an already-defaulted config.
const (
	// DefaultRateMax is search.api_rate_max's factory default (120 per window).
	DefaultRateMax = 120
	// DefaultRateWindowSec is search.api_rate_window_sec's factory default.
	DefaultRateWindowSec = 60
	// DefaultDedupeSec is search.api_dedupe_sec's factory default (1s).
	DefaultDedupeSec = 1
)

// Read-side clamp bounds mirroring SearchApiGuard::assertAllowed (and the
// ConfigService schema min/max).
const (
	rateMaxMin    = 0
	rateMaxMax    = 100000
	rateWindowMin = 1
	rateWindowMax = 86400
	dedupeMin     = 0
	dedupeMax     = 60
)

// Config is the resolved `search` scope snapshot the guard needs for one
// request. The zero value is a disabled search (Enabled=false → 403), so a nil
// provider never lets a request through the switch gate. The provider must
// supply factory defaults (DefaultRateMax/DefaultRateWindowSec/DefaultDedupeSec)
// for absent keys; the guard clamps the rate/window/dedupe values to the v11
// read-side bounds on every call.
type Config struct {
	// Enabled mirrors search.enabled. false → ErrSearchDisabled before anything
	// else.
	Enabled bool
	// Verify mirrors search.verify. true → a valid pass token is required
	// (ErrSearchVerificationRequired otherwise).
	Verify bool
	// RateMax mirrors search.api_rate_max, clamped to [0,100000]; 0 = unlimited.
	RateMax int
	// RateWindowSec mirrors search.api_rate_window_sec, clamped to [1,86400].
	RateWindowSec int
	// DedupeSec mirrors search.api_dedupe_sec, clamped to [0,60]; 0 = disabled.
	DedupeSec int
}

// ConfigProvider returns the resolved search config for one request, mirroring
// ConfigService::get('search') read fresh per call.
type ConfigProvider func() Config

// VerifyChecker is the pass-token boundary for the verify gate (v11
// VerifyChallengeService::check('search', token)). Valid reports whether token
// is currently a valid pass token for the search domain. It must return false
// for an empty/unknown token AND when Valkey is unreachable, mirroring v11's
// check() which returns false on RedisException — a failed check means "not
// verified", so the guard rejects with ErrSearchVerificationRequired.
type VerifyChecker interface {
	Valid(ctx context.Context, token string) bool
}

// Store is the Valkey boundary for the rate limit and dedupe. The production
// adapter wraps redis.UniversalClient (see redis.go); tests use an in-memory
// implementation that reproduces rateLua's semantics with TTL expiry.
//
// Eval atomically runs the rate-limit/dedupe script (rateLua) against keys
// with args and returns the script's two-element array result: [code, ttl]
// where code is 0=allowed, 1=dedupe hit, 2=rate limit exceeded, and ttl is the
// Retry-After value in seconds (>= 1 on a rejection). The guard only ever
// passes rateLua, and never interprets the script text.
type Store interface {
	Eval(ctx context.Context, script string, keys []string, args ...any) ([]int64, error)
}

// Error is a structured guard rejection. Code is the v11 machine string so the
// HTTP adapter maps it 1:1 (search_disabled/search_verification_required →
// 403, too_many_requests → 429). RetryAfter is the Retry-After duration for
// the 429 case and is zero for the 403 codes.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "search guard: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// Sentinel errors, comparable via errors.Is.
var (
	// ErrSearchDisabled is the search.enabled=false rejection (403).
	ErrSearchDisabled = &Error{Code: CodeSearchDisabled}
	// ErrSearchVerificationRequired is the verify=true + no/invalid token
	// rejection (403).
	ErrSearchVerificationRequired = &Error{Code: CodeSearchVerificationRequired}
	// ErrTooManyRequests is the rate-limit/dedupe rejection (429).
	ErrTooManyRequests = &Error{Code: CodeTooManyRequests}
)

// Code returns the v11 machine code of err, or "" when err is not a guard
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
// not a guard Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// RetryAfterSeconds returns the Retry-After value in whole seconds (>= 1 for
// the 429 rejection), mirroring v11 `(int) $raw[1]` clamped to at least 1.
func RetryAfterSeconds(err error) int {
	d := RetryAfter(err)
	if d <= 0 {
		return 0
	}
	return int(d / time.Second)
}

// Input is one `GET /api/search` request's gate inputs.
type Input struct {
	// UserID is the resolved member id (0 for guests).
	UserID int64
	// IP is the client IP used to build the guest identity bucket.
	IP string
	// Query is the raw query-parameter map (wd/module/page/per_page). Missing
	// keys are treated as the empty string, mirroring v11 `$query['x'] ?? ''`.
	Query map[string]string
	// Lang is the resolved language, part of the dedupe key.
	Lang string
	// VerifyToken is the X-Verify-Token header value (may be empty).
	VerifyToken string
}

// Guard implements the search API gate. It owns no in-memory state that must
// outlive a request: config is read per call, and rate/dedupe counters live in
// Valkey.
type Guard struct {
	config ConfigProvider
	verify VerifyChecker
	store  Store
	now    func() time.Time
}

// Option configures a Guard.
type Option func(*Guard)

// WithClock overrides the wall clock (rate-window bucketing). Tests use it for
// deterministic window rollover.
func WithClock(now func() time.Time) Option {
	return func(g *Guard) { g.now = now }
}

// New returns a Guard backed by the given config provider, verify checker and
// store. Nil dependencies fall back safely: a nil config disables the search
// (403), a nil verify checker accepts no token (fail-closed 403 when verify is
// on), and a nil store makes the rate-limit check pass through (a missing
// limiter must not 500). now defaults to time.Now.
func New(config ConfigProvider, verify VerifyChecker, store Store, opts ...Option) *Guard {
	g := &Guard{
		config: config,
		verify: verify,
		store:  store,
		now:    time.Now,
	}
	for _, opt := range opts {
		opt(g)
	}
	if g.config == nil {
		g.config = func() Config { return Config{} }
	}
	if g.verify == nil {
		g.verify = noVerifyChecker{}
	}
	return g
}

// AssertAllowed runs the three gates in v11 order: the rate limit + same-param
// dedupe (SearchApiGuard::assertAllowed, run by the controller before the
// service), then the enabled switch, then the verify gate. It returns nil to
// allow the request, or a guard Error (ErrSearchDisabled /
// ErrSearchVerificationRequired / ErrTooManyRequests with RetryAfter).
func (g *Guard) AssertAllowed(ctx context.Context, in Input) error {
	cfg := normalizeConfig(g.config())

	if err := g.assertRateLimit(ctx, in, cfg); err != nil {
		return err
	}
	if !cfg.Enabled {
		return ErrSearchDisabled
	}
	if cfg.Verify && !g.verify.Valid(ctx, in.VerifyToken) {
		return ErrSearchVerificationRequired
	}
	return nil
}

// assertRateLimit runs the rate limit + dedupe gate. Any Valkey failure passes
// the request through (v11 catch RedisException → return). When both rate and
// dedupe are disabled it never touches the store.
func (g *Guard) assertRateLimit(ctx context.Context, in Input, cfg Config) error {
	id := identity(in.UserID, in.IP)

	rateKey := ""
	if cfg.RateMax != 0 {
		rateKey = rateKeyFor(id, cfg.RateWindowSec, g.now())
	}
	dedupeKey := ""
	if cfg.DedupeSec != 0 {
		dedupeKey = dedupeKeyFor(id, in.Query, in.Lang)
	}
	if rateKey == "" && dedupeKey == "" {
		return nil
	}
	if g.store == nil {
		return nil // no limiter wired: pass through (v11 "故障放行")
	}

	res, err := g.store.Eval(ctx, rateLua, []string{dedupeKey, rateKey}, cfg.DedupeSec, cfg.RateWindowSec, cfg.RateMax)
	if err != nil {
		return nil // Valkey failure: pass through
	}
	if len(res) == 0 || res[0] == 0 {
		return nil
	}

	retry := int64(1)
	if len(res) > 1 && res[1] > 1 {
		retry = res[1]
	}
	return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(retry) * time.Second}
}

// normalizeConfig clamps the rate/window/dedupe values to the v11 read-side
// bounds (SearchApiGuard::assertAllowed's clamp). A negative rate max clamps to
// 0 (unlimited), matching v11 max(0, min(100000, value)).
func normalizeConfig(cfg Config) Config {
	cfg.RateMax = clampInt(cfg.RateMax, rateMaxMin, rateMaxMax)
	cfg.RateWindowSec = clampInt(cfg.RateWindowSec, rateWindowMin, rateWindowMax)
	cfg.DedupeSec = clampInt(cfg.DedupeSec, dedupeMin, dedupeMax)
	return cfg
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// rateLua is the Valkey Lua script ported verbatim from v11 SearchApiGuard::LUA
// (app/common/service/search/SearchApiGuard.php). KEYS[1]=dedupe key ("" to
// skip), KEYS[2]=rate key ("" to skip); ARGV[1]=dedupe ttl, ARGV[2]=window
// seconds, ARGV[3]=rate limit. Return codes: {0,0}=allowed, {1,ttl}=dedupe hit,
// {2,ttl}=rate limit exceeded.
const rateLua = `local dedupeTtl = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
if dedupeTtl > 0 and KEYS[1] ~= '' then
  local ok = redis.call('SET', KEYS[1], '1', 'NX', 'EX', dedupeTtl)
  if not ok then
    local ttl = redis.call('TTL', KEYS[1])
    if ttl < 1 then ttl = 1 end
    return {1, ttl}
  end
end
if KEYS[2] ~= '' then
  local n = redis.call('INCR', KEYS[2])
  if n == 1 then redis.call('EXPIRE', KEYS[2], window) end
  if n > limit then
    local ttl = redis.call('TTL', KEYS[2])
    if ttl < 1 then ttl = 1 end
    return {2, ttl}
  end
end
return {0, 0}
`

// noVerifyChecker is the nil-verify fallback: accepts no token, so a
// verify-enabled search always rejects (fail-closed).
type noVerifyChecker struct{}

func (noVerifyChecker) Valid(context.Context, string) bool { return false }
