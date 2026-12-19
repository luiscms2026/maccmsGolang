package integritymanifest

import (
	"context"
	"sync"
)

// ObjectStore is the object-storage (RustFS `s3` disk) write boundary for the
// manifest. The manifest is a single, overwrite-in-place baseline object at
// ManifestKey, so only Put is needed on the write path (the read side is the
// safety package's ManifestStore, wired by the integrator). A production
// RustFS/S3 adapter implementing annex.ObjectStore also satisfies this
// interface, since a superset method set trivially matches a Put-only contract.
type ObjectStore interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
}

// MemoryObjectStore is an in-memory ObjectStore for tests and local development
// only. It holds object bytes in a plain map and must not persist real data.
type MemoryObjectStore struct {
	mu      sync.RWMutex
	objects map[string][]byte
	failPut error
}

// NewMemoryObjectStore returns an empty in-memory object store.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string][]byte)}
}

// Put implements ObjectStore. failPut makes it return that error without
// writing (simulating an unreachable bucket for fail-closed tests).
func (m *MemoryObjectStore) Put(_ context.Context, key string, data []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return m.failPut
	}
	cp := append([]byte(nil), data...)
	m.objects[key] = cp
	return nil
}

// SetFailPut makes Put return err without writing.
func (m *MemoryObjectStore) SetFailPut(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// Bytes returns the stored bytes for key and whether it exists (test helper).
func (m *MemoryObjectStore) Bytes(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

// Has reports whether key exists in the bucket (test helper).
func (m *MemoryObjectStore) Has(key string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.objects[key]
	return ok
}
