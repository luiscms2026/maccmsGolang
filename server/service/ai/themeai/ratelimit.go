package themeai

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// The per-admin fixed-window limits (v11 ThemeAiRateLimiter): 5 per minute and
// 50 per hour, shared by generate-design / detect / generate-image. The two
// counters are per-admin only (not per-entry), so all three endpoints draw from
// the same bucket — "共用" is structural: every caller calls Consume(adminID).
const (
	minuteLimit  = 5
	hourLimit    = 50
	minuteWindow = 60
	hourWindow   = 3600
	// ttlSlack is the TTL headroom over the window (v11 70/3700 = window+10),
	// used only for key recycling, never for counting (the window index is in
	// the key, so a fresh window always gets a fresh key).
	ttlSlack = 10
)

// rateKeyPrefix is the v11 KEY_PREFIX.
const rateKeyPrefix = "theme_ai_rl:"

// consumeVerdict values returned by Store.Consume.
const (
	// verdictAllowed means both buckets were incremented.
	verdictAllowed = 0
	// verdictMinuteFull means the minute bucket was already at its limit; no
	// key was written.
	verdictMinuteFull = 1
	// verdictHourFull means the hour bucket was already at its limit; no key
	// was written.
	verdictHourFull = 2
)

// consumeLua is the v11 CONSUME_LUA script: read both buckets, reject (without
// writing) when either is at/over its limit, otherwise increment both with a
// first-hit EXPIRE. Redis executes it atomically, so concurrent calls can never
// overshoot — there is no read-then-write race.
const consumeLua = `
local m = tonumber(redis.call('GET', KEYS[1])) or 0
if m >= tonumber(ARGV[1]) then
    return 1
end
local h = tonumber(redis.call('GET', KEYS[2])) or 0
if h >= tonumber(ARGV[2]) then
    return 2
end
if redis.call('INCR', KEYS[1]) == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[3])
end
if redis.call('INCR', KEYS[2]) == 1 then
    redis.call('EXPIRE', KEYS[2], ARGV[4])
end
return 0
`

// Store is the Valkey boundary for the two-bucket fixed-window consume. It must
// be backed by Valkey in production: the two-key read-check-increment must be a
// single server-side script (the Lua above) or concurrent calls could overshoot
// the ceiling. MemoryStore emulates the exact semantics for tests and local dev.
type Store interface {
	// Consume atomically checks both windows and, when both are below their
	// limits, increments both (with first-hit EXPIRE). It returns the verdict
	// (verdictAllowed / verdictMinuteFull / verdictHourFull). A rejection must
	// write nothing.
	Consume(ctx context.Context, minuteKey, hourKey string, minuteLimit, hourLimit int, minuteTTL, hourTTL time.Duration) (int, error)
	// Get returns the current value of key without mutating it. A missing (or
	// expired) key yields (0, false, nil).
	Get(ctx context.Context, key string) (int64, bool, error)
}

// Clock supplies the current instant. Production uses SystemClock; tests inject
// a controllable clock to drive the window boundary without sleeping.
type Clock interface {
	Now() time.Time
}

// SystemClock is the default Clock (time.Now).
type SystemClock struct{}

// Now returns the current wall-clock time.
func (SystemClock) Now() time.Time { return time.Now() }

// RateLimiter implements the per-admin shared fixed-window limit. It fails
// closed: a Valkey failure is dependency_unavailable (503), never a pass.
type RateLimiter struct {
	store Store
	clock Clock
}

// NewRateLimiter returns a RateLimiter backed by store. A nil clock defaults to
// SystemClock.
func NewRateLimiter(store Store, clock Clock) *RateLimiter {
	if clock == nil {
		clock = SystemClock{}
	}
	return &RateLimiter{store: store, clock: clock}
}

// Consume consumes one unit of quota for adminID. It returns nil on allow, an
// *Error with CodeTooManyRequests (429, Retry-After = the triggering window's
// remaining seconds) when a bucket is full, and CodeDependencyUnavailable
// (503, Retry-After 3s) on a Valkey failure. adminID <= 0 is refused with 429
// (v10 口径: an unidentified admin must not borrow bucket 0).
func (r *RateLimiter) Consume(ctx context.Context, adminID int64) error {
	if adminID <= 0 {
		return &Error{Code: CodeTooManyRequests, RetryAfter: minuteWindow * time.Second}
	}

	now := r.clock.Now().Unix()
	minuteKey := r.key("m", adminID, now/minuteWindow)
	hourKey := r.key("h", adminID, now/hourWindow)

	verdict, err := r.store.Consume(ctx, minuteKey, hourKey, minuteLimit, hourLimit,
		(minuteWindow+ttlSlack)*time.Second, (hourWindow+ttlSlack)*time.Second)
	if err != nil {
		return &Error{Code: CodeDependencyUnavailable, RetryAfter: 3 * time.Second}
	}
	switch verdict {
	case verdictMinuteFull:
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(remaining(now, minuteWindow)) * time.Second}
	case verdictHourFull:
		return &Error{Code: CodeTooManyRequests, RetryAfter: time.Duration(remaining(now, hourWindow)) * time.Second}
	default:
		return nil
	}
}

// Peek returns the current per-admin counts (minute, hour) without consuming.
// A Valkey failure is dependency_unavailable (503).
func (r *RateLimiter) Peek(ctx context.Context, adminID int64) (int, int, error) {
	now := r.clock.Now().Unix()
	minuteKey := r.key("m", adminID, now/minuteWindow)
	hourKey := r.key("h", adminID, now/hourWindow)

	m, _, err := r.store.Get(ctx, minuteKey)
	if err != nil {
		return 0, 0, &Error{Code: CodeDependencyUnavailable, RetryAfter: 3 * time.Second}
	}
	h, _, err := r.store.Get(ctx, hourKey)
	if err != nil {
		return 0, 0, &Error{Code: CodeDependencyUnavailable, RetryAfter: 3 * time.Second}
	}
	return int(m), int(h), nil
}

// key builds a bucket key (v11 key(): {admin<id>} hash tag keeps both buckets
// on the same cluster slot).
func (r *RateLimiter) key(bucket string, adminID, windowIndex int64) string {
	return rateKeyPrefix + "{admin" + itoa(adminID) + "}:" + bucket + ":" + itoa(windowIndex)
}

// remaining returns the remaining seconds in the current window (1..window):
// the window that just started has the full window remaining, the last second
// has 1 (v11 remaining()).
func remaining(now, window int64) int64 {
	return window - now%window
}

// itoa is a tiny int64→string helper (avoids importing strconv everywhere).
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// MemoryStore is an in-memory Store for tests and local dev. It faithfully
// emulates the atomic two-key consume the Valkey adapter must provide: a mutex
// makes the read-check-increment atomic, and the TTL is set only on the first
// write to a fresh key and never reset afterwards. It is not shared across
// processes and must not be used to persist real data.
type MemoryStore struct {
	mu       sync.Mutex
	values   map[string]int64
	expireAt map[string]time.Time
	now      func() time.Time
}

// NewMemoryStore returns an empty in-memory Store with now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		values:   make(map[string]int64),
		expireAt: make(map[string]time.Time),
		now:      time.Now,
	}
}

// SetNow overrides the store's clock (used only to expire keys lazily). Test
// helper.
func (m *MemoryStore) SetNow(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now == nil {
		now = time.Now
	}
	m.now = now
}

func (m *MemoryStore) nowFn() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Consume implements Store: the atomic read-check-increment, matching the Lua.
func (m *MemoryStore) Consume(_ context.Context, minuteKey, hourKey string, minuteLimit, hourLimit int, minuteTTL, hourTTL time.Duration) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeLocked(minuteKey)
	m.purgeLocked(hourKey)

	if m.values[minuteKey] >= int64(minuteLimit) {
		return verdictMinuteFull, nil
	}
	if m.values[hourKey] >= int64(hourLimit) {
		return verdictHourFull, nil
	}

	m.values[minuteKey]++
	if m.values[minuteKey] == 1 {
		m.expireAt[minuteKey] = m.nowFn().Add(minuteTTL)
	}
	m.values[hourKey]++
	if m.values[hourKey] == 1 {
		m.expireAt[hourKey] = m.nowFn().Add(hourTTL)
	}
	return verdictAllowed, nil
}

// Get implements Store. An expired key is reported as missing.
func (m *MemoryStore) Get(_ context.Context, key string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeLocked(key)

	v, ok := m.values[key]
	if !ok {
		return 0, false, nil
	}
	return v, true, nil
}

func (m *MemoryStore) purgeLocked(key string) {
	at, ok := m.expireAt[key]
	if !ok {
		return
	}
	if !m.nowFn().Before(at) {
		delete(m.values, key)
		delete(m.expireAt, key)
	}
}

// ValkeyStore is the production Store adapter over a go-redis UniversalClient
// (single node, cluster or failover). Consume runs the Lua script atomically on
// the server; Get reads without mutating. A Redis nil (missing key) maps to
// (0, false, nil); any other error propagates so the RateLimiter fails closed.
type ValkeyStore struct {
	client redis.UniversalClient
}

// NewValkeyStore returns a ValkeyStore over client.
func NewValkeyStore(client redis.UniversalClient) *ValkeyStore {
	return &ValkeyStore{client: client}
}

// Consume implements Store via the atomic Lua script. ARGV[1..4] =
// minuteLimit, hourLimit, minuteTTLSeconds, hourTTLSeconds.
func (v *ValkeyStore) Consume(ctx context.Context, minuteKey, hourKey string, minuteLimit, hourLimit int, minuteTTL, hourTTL time.Duration) (int, error) {
	ttl1 := int64(minuteTTL / time.Second)
	if ttl1 < 1 {
		ttl1 = 1
	}
	ttl2 := int64(hourTTL / time.Second)
	if ttl2 < 1 {
		ttl2 = 1
	}
	return v.client.Eval(ctx, consumeLua, []string{minuteKey, hourKey},
		minuteLimit, hourLimit, ttl1, ttl2).Int()
}

// Get implements Store.
func (v *ValkeyStore) Get(ctx context.Context, key string) (int64, bool, error) {
	val, err := v.client.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return val, true, nil
}
