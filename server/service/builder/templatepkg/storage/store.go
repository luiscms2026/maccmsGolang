package storage

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Error is a v11 machine-code error, mirroring the pattern used across the
// server/service packages (e.g. points/ledger.Error). Code(err) is the
// assertion hook for tests and HTTP adapters.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" if err is not a storage
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures carrying the v11 ErrorCode machine strings
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors `validation_failed` (422): invalid dir name or
	// relpath, or an empty file set; nothing is written.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors `not_found` (404): the object does not exist.
	ErrNotFound = &Error{Code: "not_found"}
)

// ObjectStore is the consumer-side object-storage contract this slice depends
// on. It is the Go equivalent of the small subset of v11
// Filesystem::disk('s3') primitives that template packages use
// (write/read/delete/fileExists/listContents), and it is the seam where the
// D16a object-storage service plugs in. This package defines and consumes the
// contract; it must not implement S3/RustFS storage itself — that is D16a's
// job (server/service/jobs). MemoryObjectStore below exists only for tests and
// local dev.
type ObjectStore interface {
	// Put writes (or overwrites) one object.
	Put(ctx context.Context, key string, content []byte) error
	// Get reads one object, returning ErrNotFound when the key does not exist.
	Get(ctx context.Context, key string) ([]byte, error)
	// Delete removes one object. Deleting a missing object is not an error
	// (mirroring v11 Filesystem::delete).
	Delete(ctx context.Context, key string) error
	// Exists reports whether the key exists.
	Exists(ctx context.Context, key string) (bool, error)
	// List returns the object keys of every file under prefix (recursive,
	// mirroring v11 listContents(prefix, true)), sorted.
	List(ctx context.Context, prefix string) ([]string, error)
}

// MemoryObjectStore is an in-memory ObjectStore for tests and local dev. It is
// not shared across processes and must not persist real data. BeforePut injects
// faults: when non-nil it is consulted before every Put and a non-nil return
// fails that Put with the returned error.
type MemoryObjectStore struct {
	mu      sync.Mutex
	objects map[string][]byte

	// BeforePut, when non-nil, is consulted before each Put. Return a non-nil
	// error to make that Put fail (fault injection for the no-residual-version
	// assertion).
	BeforePut func(key string) error
}

// NewMemoryObjectStore returns an empty in-memory ObjectStore.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string][]byte)}
}

// Put implements ObjectStore.
func (m *MemoryObjectStore) Put(_ context.Context, key string, content []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.BeforePut != nil {
		if err := m.BeforePut(key); err != nil {
			return err
		}
	}
	m.objects[key] = append([]byte(nil), content...)
	return nil
}

// Get implements ObjectStore.
func (m *MemoryObjectStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	return append([]byte(nil), b...), nil
}

// Delete implements ObjectStore.
func (m *MemoryObjectStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// Exists implements ObjectStore.
func (m *MemoryObjectStore) Exists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.objects[key]
	return ok, nil
}

// List implements ObjectStore.
func (m *MemoryObjectStore) List(_ context.Context, prefix string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for key := range m.objects {
		if strings.HasPrefix(key, prefix) {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Keys returns a defensive copy of every stored object key in sorted order.
func (m *MemoryObjectStore) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.objects))
	for key := range m.objects {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// ObjectCount returns the number of stored objects.
func (m *MemoryObjectStore) ObjectCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.objects)
}
