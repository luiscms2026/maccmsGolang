package annex

import (
	"context"
	"sync"
)

// MemoryObjectStore is an in-memory ObjectStore standing in for the isolated
// RustFS bucket. It is intended for tests and local development only; it holds
// object bytes in a plain map and must not be used to persist real data.
type MemoryObjectStore struct {
	mu             sync.RWMutex
	objects        map[string][]byte
	failPut        error
	failGet        error
	failDelete     error
	corruptPut     bool
	corruptNextPut bool
}

// NewMemoryObjectStore returns an empty in-memory object store.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string][]byte)}
}

// Put implements ObjectStore. It records the bytes under key; failPut makes it
// return that error without writing, and corruptPut stores the bytes with a
// trailing byte appended (simulating a silent write corruption for checksum
// validation tests).
func (m *MemoryObjectStore) Put(_ context.Context, key string, data []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return m.failPut
	}
	cp := append([]byte(nil), data...)
	if m.corruptPut || m.corruptNextPut {
		if m.corruptNextPut {
			m.corruptNextPut = false
		}
		cp = append(cp, 0x00)
	}
	m.objects[key] = cp
	return nil
}

// Get implements ObjectStore.
func (m *MemoryObjectStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failGet != nil {
		return nil, m.failGet
	}
	if b, ok := m.objects[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, ErrNotFound
}

// Delete implements ObjectStore.
func (m *MemoryObjectStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDelete != nil {
		return m.failDelete
	}
	delete(m.objects, key)
	return nil
}

// SetFailPut makes Put return err without writing.
func (m *MemoryObjectStore) SetFailPut(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// SetFailGet makes Get return err.
func (m *MemoryObjectStore) SetFailGet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failGet = err
}

// SetFailDelete makes Delete return err.
func (m *MemoryObjectStore) SetFailDelete(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDelete = err
}

// SetCorruptPut toggles silent write corruption on Put.
func (m *MemoryObjectStore) SetCorruptPut(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.corruptPut = v
}

// SetCorruptNextPut corrupts only the next Put call, leaving later rollback
// writes intact.
func (m *MemoryObjectStore) SetCorruptNextPut(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.corruptNextPut = v
}

// Bytes returns the stored bytes for key and whether it exists. It is a test
// helper.
func (m *MemoryObjectStore) Bytes(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), b...), true
}

// Has reports whether key exists in the bucket. It is a test helper.
func (m *MemoryObjectStore) Has(key string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.objects[key]
	return ok
}

// Count returns the number of objects held. It is a test helper.
func (m *MemoryObjectStore) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.objects)
}
