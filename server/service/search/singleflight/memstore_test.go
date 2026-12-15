package singleflight

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// memEntry is one key in the in-memory store.
type memEntry struct {
	typ   string
	value string
	ttl   time.Duration
	at    time.Time
}

// memStore is an in-memory Store for tests, with synthetic values only. It
// models string keys plus a test-only way to inject a non-string ("dirty") key
// type, and optionally counts SetNX calls so the concurrency test can observe
// that every goroutine has attempted the lock before the winner is released.
type memStore struct {
	mu   sync.Mutex
	data map[string]memEntry

	setnxCalls atomic.Int64
	typeCalls  atomic.Int64
}

func newMemStore() *memStore {
	return &memStore{data: make(map[string]memEntry)}
}

// get returns the live entry, honouring TTL expiry against the wall clock.
func (m *memStore) get(key string) (memEntry, bool) {
	e, ok := m.data[key]
	if !ok {
		return memEntry{}, false
	}
	if e.ttl > 0 && time.Since(e.at) > e.ttl {
		delete(m.data, key)
		return memEntry{}, false
	}
	return e, true
}

func (m *memStore) SetNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.setnxCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.get(key); ok {
		return false, nil
	}
	m.data[key] = memEntry{typ: "string", value: value, ttl: ttl, at: time.Now()}
	return true, nil
}

func (m *memStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = memEntry{typ: "string", value: value, ttl: ttl, at: time.Now()}
	return nil
}

func (m *memStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.get(key)
	if !ok {
		return "", false, nil
	}
	return e.value, true, nil
}

func (m *memStore) Exists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.get(key)
	return ok, nil
}

func (m *memStore) Type(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	e, ok := m.get(key)
	m.mu.Unlock()

	// Count only the "committed to waiter" observations: a caller that saw
	// "string" while the lock was held. The counter is incremented AFTER the
	// read so a test waiting on it can be sure the caller actually observed the
	// held lock (not just that it started a Type call), closing the race where
	// the winner releases between a waiter's SetNX and its Type read.
	if ok && e.typ == "string" {
		m.typeCalls.Add(1)
	}
	if !ok {
		return "none", nil
	}
	return e.typ, nil
}

func (m *memStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.get(key)
	if !ok {
		return false, nil
	}
	if e.value != expected {
		return false, nil
	}
	delete(m.data, key)
	return true, nil
}

func (m *memStore) Del(_ context.Context, keys ...string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, k := range keys {
		if _, ok := m.data[k]; ok {
			delete(m.data, k)
			n++
		}
	}
	return n, nil
}

// setDirty injects a non-string key type (list/hash/...) to exercise the
// acquire dirty-key degrade path. Only tests use it.
func (m *memStore) setDirty(key, typ string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = memEntry{typ: typ, value: "dirty"}
}
