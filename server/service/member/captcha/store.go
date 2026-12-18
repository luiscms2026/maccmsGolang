package captcha

import (
	"context"
	"sync"
	"time"
)

// Store is the Valkey boundary for the challenge answers and pass tokens. The
// production adapter wraps a go-redis client with the project/environment/site
// key prefix (see the search/guard package's redis.go for the convention); tests
// use MemoryStore.
type Store interface {
	// Set stores value under key with the given TTL. It returns an error when
	// the backend is unavailable or the write fails; Generate/Issue map that to
	// ErrCaptchaServiceUnavailable (fail-closed).
	Set(ctx context.Context, key, value string, ttl time.Duration) error

	// GetDel atomically reads and deletes value under key (Valkey GETDEL).
	// found=false means the key was absent, expired or already consumed (not an
	// error — "wrong code", mapped to a plain failed verification). A non-nil
	// error means the backend is unavailable, mapped to
	// ErrCaptchaServiceUnavailable.
	GetDel(ctx context.Context, key string) (value string, found bool, err error)

	// Get reads value under key without deleting (Valkey GET). found=false means
	// absent/expired. A non-nil error means the backend is unavailable; Check
	// maps that to false (the token is treated as invalid, not a service
	// failure — v11 VerifyChallengeService::check returns false on RedisException).
	Get(ctx context.Context, key string) (value string, found bool, err error)
}

// memEntry is one key in the in-memory store. A zero expiry means no TTL.
type memEntry struct {
	value  string
	expiry time.Time
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.Mutex
	now  func() time.Time
	keys map[string]memEntry
}

// NewMemoryStore returns an empty in-memory store using the wall clock for TTL
// expiry.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{now: time.Now, keys: make(map[string]memEntry)}
}

// newMemoryStoreWithClock returns an in-memory store whose TTL expiry is driven
// by the supplied clock, for deterministic expiry tests.
func newMemoryStoreWithClock(now func() time.Time) *MemoryStore {
	return &MemoryStore{now: now, keys: make(map[string]memEntry)}
}

// Set implements Store.
func (m *MemoryStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := memEntry{value: value}
	if ttl > 0 {
		e.expiry = m.now().Add(ttl)
	}
	m.keys[key] = e
	return nil
}

// GetDel implements Store with GETDEL semantics: a present, unexpired key is
// returned and removed; an expired key is treated as absent and also removed.
func (m *MemoryStore) GetDel(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.keys[key]
	if !ok {
		return "", false, nil
	}
	if expired(e, m.now()) {
		delete(m.keys, key)
		return "", false, nil
	}
	delete(m.keys, key)
	return e.value, true, nil
}

// Get implements Store (non-consuming).
func (m *MemoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.keys[key]
	if !ok {
		return "", false, nil
	}
	if expired(e, m.now()) {
		delete(m.keys, key)
		return "", false, nil
	}
	return e.value, true, nil
}

// expired reports whether e has a TTL that has already passed.
func expired(e memEntry, now time.Time) bool {
	return !e.expiry.IsZero() && !now.Before(e.expiry)
}

// Snapshot returns a defensive copy of every live key, for test assertions.
func (m *MemoryStore) Snapshot() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.keys))
	for k, e := range m.keys {
		out[k] = e.value
	}
	return out
}
