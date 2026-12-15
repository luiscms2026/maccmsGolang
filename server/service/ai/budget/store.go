package budget

import (
	"context"
	"sync"
	"time"
)

// Store is the persistence boundary for the two budget counters. It must be
// backed by Valkey in production: the atomicity requirement (INCR/INCRBY +
// first-hit EXPIRE in one server-side command) means a concurrent call can
// never overshoot the ceiling. A read-then-write implementation would be
// wrong. The ValkeyStore adapter (valkey.go) runs the Lua script; MemoryStore
// emulates the exact semantics for tests and local dev and must not be used to
// persist real data.
type Store interface {
	// IncrBy atomically increments key by delta and returns the new value.
	// On the very first write to a fresh key (count == delta after the
	// increment) it must set the key's TTL; subsequent writes must not reset
	// it (v11 INCR/INCRBY + first-hit EXPIRE Lua script).
	IncrBy(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)

	// Get returns the current value of key without mutating it. A missing (or
	// expired) key yields (0, false, nil).
	Get(ctx context.Context, key string) (int64, bool, error)
}

// MemoryStore is an in-memory Store for tests and local dev. It faithfully
// emulates the atomic INCR/INCRBY + first-hit EXPIRE semantics the Valkey
// adapter must provide: single-writer atomicity via a mutex, and the TTL is
// set only on the first write to a fresh key and never reset afterwards.
// It is not shared across processes and must not be used to persist real data.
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

// SetNow overrides the store's clock (used only to expire keys lazily). It is
// a test helper.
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

// IncrBy implements Store. The TTL is set only when the pre-increment value is
// 0 (i.e. the key is fresh or was zeroed), matching the Lua check
// `count == delta` (count = value + delta == delta ⟺ value == 0).
func (m *MemoryStore) IncrBy(_ context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeExpiredLocked(key)

	v := m.values[key]
	nv := v + delta
	m.values[key] = nv
	if v == 0 {
		m.expireAt[key] = m.nowFn().Add(ttl)
	}
	return nv, nil
}

// Get implements Store. An expired key is reported as missing.
func (m *MemoryStore) Get(_ context.Context, key string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.purgeExpiredLocked(key)

	v, ok := m.values[key]
	if !ok {
		return 0, false, nil
	}
	return v, true, nil
}

// purgeExpiredLocked removes key when its TTL has passed. Callers must hold m.mu.
func (m *MemoryStore) purgeExpiredLocked(key string) {
	at, ok := m.expireAt[key]
	if !ok {
		return
	}
	if !m.nowFn().Before(at) {
		delete(m.values, key)
		delete(m.expireAt, key)
	}
}

// expireAtOf returns the key's current expiry time and whether a TTL is set.
// It is an assertion helper for the first-hit EXPIRE semantics.
func (m *MemoryStore) expireAtOf(key string) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.expireAt[key]
	return at, ok
}
