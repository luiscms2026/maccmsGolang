package authlimit

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Counter is the injected rate-limit counting backend. It is the minimal
// boundary the limiter slice needs; the production adapter runs the Lua
// scripts below against Valkey, while MemoryCounter models the same semantics
// in-process for tests and local development. Every method must be safe for
// concurrent use; a non-nil error means the backend is unavailable and the
// limiter fails closed (429).
type Counter interface {
	// IncrFixedWindow atomically increments the fixed-window counter for key
	// and returns the new count. The first increment in a window starts a
	// window TTL; later increments only count (INCR + EXPIRE-if-first).
	IncrFixedWindow(ctx context.Context, key string, window time.Duration) (int64, error)

	// IncrOrReject implements the v10 login-limit semantics: if the counter is
	// already at or above limit it reports rejected=true and leaves the key and
	// its TTL untouched; otherwise it increments, resets the TTL to window and
	// returns the new count (GET/INCR/EXPIRE).
	IncrOrReject(ctx context.Context, key string, limit int64, window time.Duration) (count int64, rejected bool, err error)

	// Delete removes the key (account-dimension clear on success). Deleting an
	// absent key is a no-op.
	Delete(ctx context.Context, key string) error

	// Refund atomically decrements the key by 1 when it is currently greater
	// than zero, without creating it or changing its TTL (IP-dimension refund).
	Refund(ctx context.Context, key string) error

	// TTL returns the key's remaining lifetime, or 0 when it is absent or has
	// no expiry.
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// The v11 UserAuthService Lua scripts the production Valkey adapter must run,
// kept verbatim (app/common/service/UserAuthService.php:147-200). This slice
// only injects the Counter interface and never talks to Valkey itself; these
// constants document the atomic primitives the wiring side has to implement.
const (
	// incrFixedWindowLua: INCR, and EXPIRE only when this is the window's first
	// increment (count == 1).
	incrFixedWindowLua = `local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count`

	// refundFixedWindowLua: DECR only when the key exists and its value is > 0;
	// never creates the key and never touches its TTL.
	refundFixedWindowLua = `local value = redis.call('GET', KEYS[1])
if value and tonumber(value) > 0 then
  redis.call('DECR', KEYS[1])
end
return 0`

	// v10LoginLimitLua: return -1 (unchanged, no renewal) when the counter is
	// already at/above the limit; otherwise INCR and reset the TTL to the
	// window, returning the new count.
	v10LoginLimitLua = `local c = tonumber(redis.call('GET', KEYS[1]) or '0')
if c >= tonumber(ARGV[1]) then
  return -1
end
c = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[2])
return c`
)

// errCounterUnavailable is returned by failingCounter for every operation,
// standing in for a down Valkey backend.
var errCounterUnavailable = errors.New("member/authlimit: counter unavailable")

// failingCounter fails every operation. It is the nil-counter fallback (a
// mis-wired limiter rejects closed) and the fault-injection double for the
// fail-closed tests.
type failingCounter struct{}

func (failingCounter) IncrFixedWindow(context.Context, string, time.Duration) (int64, error) {
	return 0, errCounterUnavailable
}

func (failingCounter) IncrOrReject(context.Context, string, int64, time.Duration) (int64, bool, error) {
	return 0, false, errCounterUnavailable
}

func (failingCounter) Delete(context.Context, string) error { return errCounterUnavailable }

func (failingCounter) Refund(context.Context, string) error { return errCounterUnavailable }

func (failingCounter) TTL(context.Context, string) (time.Duration, error) {
	return 0, errCounterUnavailable
}

// MemoryCounter is an in-memory Counter. It is a test/local double only — it
// is not shared across processes and must not be used to enforce limits in
// production. It models the Lua semantics of Counter: the strict fixed window
// (first increment starts the TTL) and the v10 increment-or-reject (each
// allowed increment renews the TTL to the full window, at-limit attempts leave
// the key untouched).
type MemoryCounter struct {
	mu      sync.Mutex
	now     func() time.Time
	windows map[string]*memoryWindow
}

type memoryWindow struct {
	count int64
	exp   time.Time // zero means no expiry (window <= 0)
}

// NewMemoryCounter returns an empty MemoryCounter. now defaults to time.Now;
// tests may inject a controllable clock for deterministic window/TTL checks.
func NewMemoryCounter(now func() time.Time) *MemoryCounter {
	if now == nil {
		now = time.Now
	}
	return &MemoryCounter{now: now, windows: make(map[string]*memoryWindow)}
}

// IncrFixedWindow implements Counter: start a fresh window when the key is
// absent or expired, then increment.
func (m *MemoryCounter) IncrFixedWindow(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	w, ok := m.windows[key]
	if !ok || (!w.exp.IsZero() && !now.Before(w.exp)) {
		w = &memoryWindow{}
		if window > 0 {
			w.exp = now.Add(window)
		}
		m.windows[key] = w
	}
	w.count++
	return w.count, nil
}

// IncrOrReject implements Counter: an expired key behaves as absent; an
// at-limit counter rejects without touching the key; otherwise the key is
// incremented and its TTL renewed to the full window.
func (m *MemoryCounter) IncrOrReject(_ context.Context, key string, limit int64, window time.Duration) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	w, ok := m.windows[key]
	if ok && !w.exp.IsZero() && !now.Before(w.exp) {
		ok = false // expired
	}
	if ok && w.count >= limit {
		return w.count, true, nil
	}
	if !ok {
		w = &memoryWindow{}
	}
	w.count++
	if window > 0 {
		w.exp = now.Add(window)
	}
	m.windows[key] = w
	return w.count, false, nil
}

// Delete implements Counter.
func (m *MemoryCounter) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.windows, key)
	return nil
}

// Refund implements Counter: decrement only when the key exists and is > 0;
// no creation, no TTL change.
func (m *MemoryCounter) Refund(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok := m.windows[key]; ok && w.count > 0 {
		w.count--
	}
	return nil
}

// TTL implements Counter.
func (m *MemoryCounter) TTL(_ context.Context, key string) (time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[key]
	if !ok || w.exp.IsZero() {
		return 0, nil
	}
	remaining := w.exp.Sub(m.now())
	if remaining < 0 {
		return 0, nil
	}
	return remaining, nil
}

// Get returns the key's current count (0 when absent or expired), for test
// assertions and diagnostics.
func (m *MemoryCounter) Get(key string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[key]
	if !ok {
		return 0
	}
	if !w.exp.IsZero() && !m.now().Before(w.exp) {
		return 0
	}
	return w.count
}
