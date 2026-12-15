package credentials

import (
	"context"
	"sync"
)

// Cache is the credential-cache boundary consumed by GetEffective and precisely
// invalidated by every write (v11 OpenAppCredentialCache, 取舍 7). It is keyed
// by app id only — never app_key — so a status/scope/secret change invalidates
// exactly that one app's entry and leaves every other app's entry intact
// (v11 取舍 7: 精确失效, not the domain-wide bumpDomain).
//
// A read failure is treated as a miss (GetEffective falls back to the DB); a
// write failure is non-fatal (the entry is simply not cached). The production
// adapter backs this with Valkey TTL 300s.
type Cache interface {
	// Get returns the cached effective credential and whether it was present.
	Get(ctx context.Context, id uint64) (*EffectiveCredential, bool, error)
	// Put stores the effective credential.
	Put(ctx context.Context, id uint64, e *EffectiveCredential) error
	// Forget removes the entry for exactly one app id.
	Forget(ctx context.Context, id uint64) error
}

// noopCache is the nil-Cache fallback: always a miss, never caches, forget is a
// no-op. It keeps GetEffective correct (always reads the DB) without any cache.
type noopCache struct{}

func (noopCache) Get(context.Context, uint64) (*EffectiveCredential, bool, error) {
	return nil, false, nil
}

func (noopCache) Put(context.Context, uint64, *EffectiveCredential) error { return nil }
func (noopCache) Forget(context.Context, uint64) error                    { return nil }

// MemoryCache is an in-memory Cache for tests and local development. It is not
// shared across processes and must not be used to persist real credentials.
type MemoryCache struct {
	mu   sync.RWMutex
	byID map[uint64]*EffectiveCredential
	putN int
	getN int
	delN int
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{byID: make(map[uint64]*EffectiveCredential)}
}

// Get implements Cache.
func (m *MemoryCache) Get(_ context.Context, id uint64) (*EffectiveCredential, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	m.getN++
	e, ok := m.byID[id]
	if !ok {
		return nil, false, nil
	}
	return cloneEffective(e), true, nil
}

// Put implements Cache.
func (m *MemoryCache) Put(_ context.Context, id uint64, e *EffectiveCredential) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putN++
	m.byID[id] = cloneEffective(e)
	return nil
}

// Forget implements Cache.
func (m *MemoryCache) Forget(_ context.Context, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delN++
	delete(m.byID, id)
	return nil
}

// Len returns the number of cached entries (test/debug helper).
func (m *MemoryCache) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byID)
}

// ForgetCount returns the number of Forget calls (test assertion helper for
// precise invalidation).
func (m *MemoryCache) ForgetCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.delN
}

// Has reports whether id is cached.
func (m *MemoryCache) Has(id uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.byID[id]
	return ok
}

// cloneEffective returns a deep copy so cached data is never shared with
// callers.
func cloneEffective(e *EffectiveCredential) *EffectiveCredential {
	if e == nil {
		return nil
	}
	return &EffectiveCredential{
		ID:         e.ID,
		Status:     e.Status,
		Scope:      append([]string(nil), e.Scope...),
		DailyQuota: e.DailyQuota,
	}
}
