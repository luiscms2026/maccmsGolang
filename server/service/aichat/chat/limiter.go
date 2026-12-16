package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// AiChatLimiter implements the four AI-chat gates that need shared, atomic
// state (v11 app/common/service/aichat/AiChatLimiter.php): the per-IP sliding
// window (checkHit), the anonymous-identity sliding window (checkSession), the
// site-wide daily budget (checkDailyBudget) and the circuit breaker
// (checkCircuit / recordLlmCall). All state lives in the Store (Valkey in
// production) and every operation is a single atomic command (Lua in
// production), never a read-then-write. A Store failure fails closed with
// ErrCircuitOpen (503) — these gates protect billable outbound calls, so an
// unreadable limiter must mean "deny", not "allow".
//
// The day boundary for the daily budget is the site-timezone (Asia/Shanghai)
// natural day, mirroring v11 date('Ymd') under Asia/Shanghai.
type AiChatLimiter struct {
	store Store
	clock Clock
	loc   *time.Location
}

// Clock supplies the current instant. Production uses SystemClock; tests
// inject a controllable clock.
type Clock interface {
	Now() time.Time
}

// SystemClock is the default Clock.
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// Store is the Valkey boundary for the limiter. The production adapter
// (ValkeyStore) runs the Lua scripts below; MemoryStore reproduces the exact
// semantics for tests. Every method must be atomic with respect to concurrent
// calls (no read-then-write).
type Store interface {
	// Sliding implements SLIDING_LUA over the sorted-set key: remove members
	// older than nowSec-windowSec, count the rest; if count >= limit return
	// allowed=false with the retry-after seconds and current count; otherwise
	// add member (score nowSec) with a first-hit EXPIRE and return allowed.
	Sliding(ctx context.Context, key string, nowSec, windowSec, limit int64, member string) (allowed bool, retryAfter, count int64, err error)
	// DailyBudget implements DAILY_LUA: read the counter; if >= limit return
	// allowed=false with the used value; otherwise INCR (first-hit EXPIRE
	// 172800) and return allowed with the new used value.
	DailyBudget(ctx context.Context, key string, limit int64) (allowed bool, used int64, err error)
	// CircuitCheck implements CIRCUIT_CHECK_LUA over the hash key and returns
	// whether the circuit is closed (allow) plus a reason ("open",
	// "half_open", "near_open", "ok").
	CircuitCheck(ctx context.Context, key string, nowSec, threshold int64) (closed bool, reason string, err error)
	// CircuitRecord implements CIRCUIT_RECORD_LUA: ok resets the failure
	// streak and open_until; a failure increments the streak and, at the
	// threshold, arms open_until = nowSec + holdSec.
	CircuitRecord(ctx context.Context, key string, ok bool, threshold, nowSec, holdSec int64) error
}

// SlidingResult is the decoded SLIDING_LUA result.
type SlidingResult struct {
	Allowed    bool
	RetryAfter int64
	Count      int64
}

// BudgetResult is the decoded DAILY_LUA result.
type BudgetResult struct {
	Allowed bool
	Used    int64
}

// CircuitResult is the decoded CIRCUIT_CHECK_LUA result.
type CircuitResult struct {
	Closed bool
	Reason string
}

// Lua scripts, ported verbatim from AiChatLimiter.php so the production
// ValkeyStore and the in-memory MemoryStore share one authoritative source of
// truth. KEYS[1] is always the single key; ARGV carries now/window/limit/
// member (sliding), limit (daily), now/threshold (check) and ok/threshold/
// now/hold (record).

// slidingLua is AiChatLimiter::SLIDING_LUA. Members carry a random suffix so
// two hits in the same second do not overwrite each other.
const slidingLua = `
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
local count = redis.call('ZCARD', KEYS[1])
if count >= limit then
    local oldest = redis.call('ZRANGE', KEYS[1], 0, 0, 'WITHSCORES')
    local retry = window - (now - tonumber(oldest[2]))
    if retry < 1 then retry = 1 end
    return {0, retry, count}
end
redis.call('ZADD', KEYS[1], now, ARGV[4])
redis.call('EXPIRE', KEYS[1], window)
return {1, 0, count + 1}
`

// dailyLua is AiChatLimiter::DAILY_LUA.
const dailyLua = `
local used = tonumber(redis.call('GET', KEYS[1]) or '0')
if used >= tonumber(ARGV[1]) then
    return {0, used}
end
used = redis.call('INCR', KEYS[1])
if used == 1 then
    redis.call('EXPIRE', KEYS[1], 172800)
end
return {1, used}
`

// circuitCheckLua is AiChatLimiter::CIRCUIT_CHECK_LUA.
const circuitCheckLua = `
local now = tonumber(ARGV[1])
local threshold = tonumber(ARGV[2])
local streak = tonumber(redis.call('HGET', KEYS[1], 'fail_streak') or '0')
local openUntil = tonumber(redis.call('HGET', KEYS[1], 'open_until') or '0')
if openUntil > 0 and now < openUntil then
    return {0, 'open'}
end
if openUntil > 0 and now >= openUntil then
    redis.call('HSET', KEYS[1], 'open_until', 0)
    return {1, 'half_open'}
end
if streak >= threshold then
    return {1, 'near_open'}
end
return {1, 'ok'}
`

// circuitRecordLua is AiChatLimiter::CIRCUIT_RECORD_LUA.
const circuitRecordLua = `
if ARGV[1] == '1' then
    redis.call('HSET', KEYS[1], 'fail_streak', 0, 'open_until', 0)
    return 1
end
local streak = redis.call('HINCRBY', KEYS[1], 'fail_streak', 1)
if streak >= tonumber(ARGV[2]) then
    redis.call('HSET', KEYS[1], 'open_until', tonumber(ARGV[3]) + tonumber(ARGV[4]))
end
return 0
`

// Key prefixes (v11 AiChatLimiter fixed key names).
const (
	hitKeyPrefix     = "ai_chat:hit:"
	sessionKeyPrefix = "ai_chat:sess:"
	dailyKeyPrefix   = "ai_chat:daily:"
	circuitKey       = "ai_chat:circuit"
	// dailyTTL mirrors AiChatLimiter DAILY_LUA's first-hit EXPIRE (172800s).
	dailyTTL         = 172800 * time.Second
	siteLocationName = "Asia/Shanghai"
)

// siteLocation is the fixed Asia/Shanghai zone (China has no DST).
var siteLocation = time.FixedZone(siteLocationName, 8*3600)

// NewLimiter returns an AiChatLimiter backed by store. A nil clock defaults to
// SystemClock.
func NewLimiter(store Store, clock Clock) *AiChatLimiter {
	if clock == nil {
		clock = SystemClock{}
	}
	return &AiChatLimiter{store: store, clock: clock, loc: siteLocation}
}

// nowSec returns the current Unix second.
func (l *AiChatLimiter) nowSec() int64 { return l.clock.Now().Unix() }

// today returns the site-timezone natural day (YYYYMMDD), mirroring v11
// date('Ymd').
func (l *AiChatLimiter) today() string {
	return l.clock.Now().In(l.loc).Format("20060102")
}

// checkHit implements the per-IP sliding window (v11 checkHit). It returns
// (allowed, retryAfter). A rate_limit_enabled=false config passes through; a
// Store failure fails closed with ErrCircuitOpen.
func (l *AiChatLimiter) checkHit(ctx context.Context, cfg Config, ip string) (bool, int64, error) {
	if !cfg.RateLimitEnabled {
		return true, 0, nil
	}
	window := int64(cfg.RateLimitWindow)
	if window < 10 {
		window = 10
	}
	max := int64(cfg.RateLimitMax)
	if max < 1 {
		max = 1
	}
	allowed, retry, _, err := l.store.Sliding(ctx, hitKeyPrefix+ip, l.nowSec(), window, max, randomMember())
	if err != nil {
		return false, 0, ErrCircuitOpen
	}
	if retry < 1 {
		retry = 1
	}
	return allowed, retry, nil
}

// checkSession implements the anonymous-identity sliding window (v11
// checkSession): limit = max(1, anon_captcha_after), window =
// max(60, rate_limit_window). Exceeding it means "captcha required".
func (l *AiChatLimiter) checkSession(ctx context.Context, cfg Config, ip string) (bool, int64, error) {
	limit := int64(cfg.AnonCaptchaAfter)
	if limit < 1 {
		limit = 1
	}
	window := int64(cfg.RateLimitWindow)
	if window < 60 {
		window = 60
	}
	allowed, retry, _, err := l.store.Sliding(ctx, sessionKeyPrefix+sha256Hex(ip), l.nowSec(), window, limit, randomMember())
	if err != nil {
		return false, 0, ErrCircuitOpen
	}
	if retry < 1 {
		retry = 1
	}
	return allowed, retry, nil
}

// checkDailyBudget implements the site-wide daily budget (v11 checkDailyBudget).
// daily_budget <= 0 is unlimited (allowed). A Store failure fails closed.
func (l *AiChatLimiter) checkDailyBudget(ctx context.Context, cfg Config) (bool, error) {
	if cfg.DailyBudget <= 0 {
		return true, nil
	}
	allowed, _, err := l.store.DailyBudget(ctx, dailyKeyPrefix+l.today(), int64(cfg.DailyBudget))
	if err != nil {
		return false, ErrCircuitOpen
	}
	return allowed, nil
}

// checkCircuit implements the circuit breaker read (v11 checkCircuit). It
// returns whether the circuit is closed (allow). A Store failure fails closed.
func (l *AiChatLimiter) checkCircuit(ctx context.Context, cfg Config) (bool, error) {
	threshold := int64(cfg.CircuitFailThreshold)
	if threshold < 1 {
		threshold = 1
	}
	closed, _, err := l.store.CircuitCheck(ctx, circuitKey, l.nowSec(), threshold)
	if err != nil {
		return false, ErrCircuitOpen
	}
	return closed, nil
}

// RecordLlmCall records the outcome of one billable LLM call into the circuit
// breaker (v11 recordLlmCall). It is best-effort: a Store failure is only
// logged, never propagated (the call already happened; a failed accounting
// write must not fail the request).
func (l *AiChatLimiter) RecordLlmCall(ctx context.Context, cfg Config, ok bool, logger Logger) {
	threshold := int64(cfg.CircuitFailThreshold)
	if threshold < 1 {
		threshold = 1
	}
	hold := int64(cfg.CircuitHoldSeconds)
	if hold < 30 {
		hold = 30
	}
	if err := l.store.CircuitRecord(ctx, circuitKey, ok, threshold, l.nowSec(), hold); err != nil {
		if logger != nil {
			logger.Errorf("ai_chat circuit record failed: %v", err)
		}
	}
}

// randomMember returns a unique sorted-set member: now:hex(4 random bytes),
// mirroring v11 `now . ':' . bin2hex(random_bytes(4))`.
func randomMember() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%d:%s", time.Now().Unix(), hex.EncodeToString(b[:]))
}

// sha256Hex returns the lowercase hex SHA-256 of s (v11 hash('sha256', $ip)).
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
