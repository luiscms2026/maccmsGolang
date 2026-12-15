package cachewrite

import (
	"context"
	"sync"
	"time"
)

// entry is one stored cache value plus its version, so the compare-and-set
// can reject a delayed old-version backfill.
type entry struct {
	version Version
	payload Payload
	ttl     time.Duration
}

// MemoryStore is an in-memory Store for tests and local development only. It
// implements the exact compare-and-set contract: a write only lands when the
// key is absent or the stored version is strictly lower, so the store always
// holds the highest version seen for each key.
type MemoryStore struct {
	mu      sync.RWMutex
	entries map[string]entry
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: make(map[string]entry)}
}

// Put implements Store. It writes only when key is absent or stored.version <
// version; otherwise it reports written=false without touching the entry.
func (m *MemoryStore) Put(_ context.Context, key string, version Version, payload Payload, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.entries[key]
	if ok && existing.version >= version {
		return false, nil
	}
	m.entries[key] = entry{version: version, payload: payload, ttl: ttl}
	return true, nil
}

// Get returns the stored entry for key, mirroring the read side of the cache
// (used by tests to assert what was actually persisted).
func (m *MemoryStore) Get(key string) (Payload, Version, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.entries[key]
	if !ok {
		return Payload{}, 0, false
	}
	return e.payload, e.version, true
}

// Len returns the number of distinct keys currently stored.
func (m *MemoryStore) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.entries)
}

// Has reports whether key is currently stored.
func (m *MemoryStore) Has(key string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.entries[key]
	return ok
}
