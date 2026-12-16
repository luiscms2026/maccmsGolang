package chat

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// MemoryStore is an in-memory Store for tests and local dev. It faithfully
// reproduces the atomic semantics the production Valkey adapter provides via
// the Lua scripts: single-writer atomicity via a mutex, first-hit TTL only on
// the sliding/daily keys, and the circuit hash semantics. It is not shared
// across processes and must not be used to persist real data.
type MemoryStore struct {
	mu sync.Mutex
	// sliding holds the sorted-set timestamps per key (ascending).
	sliding    map[string][]int64
	slidingTTL map[string]time.Time
	// daily holds the daily counters.
	daily    map[string]int64
	dailyTTL map[string]time.Time
	// circuit holds the breaker hash.
	circuit map[string]circuitState
	now     func() time.Time
}

type circuitState struct {
	failStreak int64
	openUntil  int64
}

// NewMemoryStore returns an empty in-memory Store with now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		sliding:    make(map[string][]int64),
		slidingTTL: make(map[string]time.Time),
		daily:      make(map[string]int64),
		dailyTTL:   make(map[string]time.Time),
		circuit:    make(map[string]circuitState),
		now:        time.Now,
	}
}

// SetNow overrides the store clock (used to expire keys lazily). Test helper.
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

// Sliding implements Store.
func (m *MemoryStore) Sliding(_ context.Context, key string, nowSec, windowSec, limit int64, _ string) (bool, int64, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeSlidingLocked(key, nowSec)

	ts := m.sliding[key]
	// Keep only members within the window (already done by purge, but be safe
	// against equal-time edge cases).
	cutoff := nowSec - windowSec
	filtered := ts[:0]
	for _, t := range ts {
		if t > cutoff {
			filtered = append(filtered, t)
		}
	}
	ts = filtered
	m.sliding[key] = ts

	count := int64(len(ts))
	if count >= limit {
		retry := windowSec - (nowSec - ts[0])
		if retry < 1 {
			retry = 1
		}
		return false, retry, count, nil
	}

	m.sliding[key] = append(ts, nowSec)
	m.slidingTTL[key] = m.nowFn().Add(time.Duration(windowSec) * time.Second)
	return true, 0, count + 1, nil
}

// DailyBudget implements Store.
func (m *MemoryStore) DailyBudget(_ context.Context, key string, limit int64) (bool, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeDailyLocked(key)

	used := m.daily[key]
	if used >= limit {
		return false, used, nil
	}
	used++
	m.daily[key] = used
	if used == 1 {
		m.dailyTTL[key] = m.nowFn().Add(dailyTTL)
	}
	return true, used, nil
}

// CircuitCheck implements Store.
func (m *MemoryStore) CircuitCheck(_ context.Context, key string, nowSec, threshold int64) (bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.circuit[key]
	if st.openUntil > 0 && nowSec < st.openUntil {
		return false, "open", nil
	}
	if st.openUntil > 0 && nowSec >= st.openUntil {
		st.openUntil = 0
		m.circuit[key] = st
		return true, "half_open", nil
	}
	if st.failStreak >= threshold {
		return true, "near_open", nil
	}
	return true, "ok", nil
}

// CircuitRecord implements Store.
func (m *MemoryStore) CircuitRecord(_ context.Context, key string, ok bool, threshold, nowSec, holdSec int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.circuit[key]
	if ok {
		st.failStreak = 0
		st.openUntil = 0
		m.circuit[key] = st
		return nil
	}
	st.failStreak++
	if st.failStreak >= threshold {
		st.openUntil = nowSec + holdSec
	}
	m.circuit[key] = st
	return nil
}

func (m *MemoryStore) purgeSlidingLocked(key string, nowSec int64) {
	at, ok := m.slidingTTL[key]
	if ok && !m.nowFn().Before(at) {
		delete(m.sliding, key)
		delete(m.slidingTTL, key)
	}
}

func (m *MemoryStore) purgeDailyLocked(key string) {
	at, ok := m.dailyTTL[key]
	if ok && !m.nowFn().Before(at) {
		delete(m.daily, key)
		delete(m.dailyTTL, key)
	}
}

// ValkeyStore is the production Store adapter over a go-redis UniversalClient.
// Every method runs the corresponding Lua script atomically on the server, so
// concurrent calls never overshoot a limit.
type ValkeyStore struct {
	client redis.UniversalClient
}

// NewValkeyStore returns a ValkeyStore over client.
func NewValkeyStore(client redis.UniversalClient) *ValkeyStore {
	return &ValkeyStore{client: client}
}

// Sliding implements Store via SLIDING_LUA.
func (v *ValkeyStore) Sliding(ctx context.Context, key string, nowSec, windowSec, limit int64, member string) (bool, int64, int64, error) {
	res, err := v.client.Eval(ctx, slidingLua, []string{key}, nowSec, windowSec, limit, member).Slice()
	if err != nil {
		return false, 0, 0, err
	}
	ok, retry, count, err := decodeSliding(res)
	if err != nil {
		return false, 0, 0, err
	}
	return ok, retry, count, nil
}

// DailyBudget implements Store via DAILY_LUA.
func (v *ValkeyStore) DailyBudget(ctx context.Context, key string, limit int64) (bool, int64, error) {
	res, err := v.client.Eval(ctx, dailyLua, []string{key}, limit).Slice()
	if err != nil {
		return false, 0, err
	}
	allowed, used, err := decodeBudget(res)
	if err != nil {
		return false, 0, err
	}
	return allowed, used, nil
}

// CircuitCheck implements Store via CIRCUIT_CHECK_LUA.
func (v *ValkeyStore) CircuitCheck(ctx context.Context, key string, nowSec, threshold int64) (bool, string, error) {
	res, err := v.client.Eval(ctx, circuitCheckLua, []string{key}, nowSec, threshold).Slice()
	if err != nil {
		return false, "", err
	}
	closed, reason, err := decodeCircuit(res)
	if err != nil {
		return false, "", err
	}
	return closed, reason, nil
}

// CircuitRecord implements Store via CIRCUIT_RECORD_LUA.
func (v *ValkeyStore) CircuitRecord(ctx context.Context, key string, ok bool, threshold, nowSec, holdSec int64) error {
	okArg := int64(0)
	if ok {
		okArg = 1
	}
	return v.client.Eval(ctx, circuitRecordLua, []string{key}, okArg, threshold, nowSec, holdSec).Err()
}

// decodeSliding decodes the SLIDING_LUA table {allowed, retry, count}.
func decodeSliding(res []interface{}) (bool, int64, int64, error) {
	if len(res) < 3 {
		return false, 0, 0, errBadLuaShape
	}
	allowed, err := asInt64(res[0])
	if err != nil {
		return false, 0, 0, err
	}
	retry, err := asInt64(res[1])
	if err != nil {
		return false, 0, 0, err
	}
	count, err := asInt64(res[2])
	if err != nil {
		return false, 0, 0, err
	}
	return allowed == 1, retry, count, nil
}

// decodeBudget decodes the DAILY_LUA table {allowed, used}.
func decodeBudget(res []interface{}) (bool, int64, error) {
	if len(res) < 2 {
		return false, 0, errBadLuaShape
	}
	allowed, err := asInt64(res[0])
	if err != nil {
		return false, 0, err
	}
	used, err := asInt64(res[1])
	if err != nil {
		return false, 0, err
	}
	return allowed == 1, used, nil
}

// decodeCircuit decodes the CIRCUIT_CHECK_LUA table {closed, reason}.
func decodeCircuit(res []interface{}) (bool, string, error) {
	if len(res) < 2 {
		return false, "", errBadLuaShape
	}
	closed, err := asInt64(res[0])
	if err != nil {
		return false, "", err
	}
	reason, ok := res[1].(string)
	if !ok {
		return false, "", errBadLuaShape
	}
	return closed == 1, reason, nil
}

func asInt64(v interface{}) (int64, error) {
	switch n := v.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case float64:
		return int64(n), nil
	default:
		return 0, errBadLuaShape
	}
}

// errBadLuaShape is returned when a Lua script reply is malformed.
var errBadLuaShape = errStoreShape{}

type errStoreShape struct{}

func (errStoreShape) Error() string { return "ai_chat: malformed Lua reply" }
