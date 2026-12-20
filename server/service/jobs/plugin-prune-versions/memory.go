package pluginpruneversions

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
)

// MemoryObjectStore is an in-memory ObjectStore standing in for the isolated
// object bucket. It is intended for tests and local development only; it holds
// object keys in a plain map and must not be used to persist real data.
//
// Directories are derived from the file keys: a directory "exists" when at
// least one file lives under it, which matches every fixture in the v11 prune
// suite (each files/{version}/ directory contains at least one file).
type MemoryObjectStore struct {
	mu                  sync.RWMutex
	files               map[string]struct{}
	failList            error
	failDeleteFile      map[string]error // per-key delete failures
	failDeleteDirectory error
}

// NewMemoryObjectStore returns an empty in-memory object store.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{
		files:          make(map[string]struct{}),
		failDeleteFile: make(map[string]error),
	}
}

// WriteFile records a file key (and thereby its parent directories). It is a
// test seeding helper.
func (m *MemoryObjectStore) WriteFile(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[key] = struct{}{}
}

// List implements ObjectStore. It derives immediate children from the file keys
// under prefix: a child with more path segments is a directory, otherwise a
// file. Entries are returned sorted by key.
func (m *MemoryObjectStore) List(_ context.Context, prefix string) ([]ObjectEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failList != nil {
		return nil, m.failList
	}
	seen := map[string]ObjectEntry{}
	for key := range m.files {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := key[len(prefix):]
		if rest == "" {
			continue
		}
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			dir := prefix + rest[:idx]
			seen[dir] = ObjectEntry{Key: dir, IsDir: true}
		} else {
			seen[key] = ObjectEntry{Key: key, IsDir: false}
		}
	}
	out := make([]ObjectEntry, 0, len(seen))
	for _, e := range seen {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// DeleteFile implements ObjectStore.
func (m *MemoryObjectStore) DeleteFile(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err, ok := m.failDeleteFile[key]; ok {
		return err
	}
	delete(m.files, key)
	return nil
}

// DeleteDirectory implements ObjectStore: it removes every file under prefix.
func (m *MemoryObjectStore) DeleteDirectory(_ context.Context, prefix string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDeleteDirectory != nil {
		return m.failDeleteDirectory
	}
	for key := range m.files {
		if strings.HasPrefix(key, prefix) {
			delete(m.files, key)
		}
	}
	return nil
}

// SetFailList makes List return err without listing.
func (m *MemoryObjectStore) SetFailList(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failList = err
}

// SetFailDeleteFile makes DeleteFile return err for exactly key.
func (m *MemoryObjectStore) SetFailDeleteFile(key string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDeleteFile[key] = err
}

// SetFailDeleteDirectory makes every DeleteDirectory return err.
func (m *MemoryObjectStore) SetFailDeleteDirectory(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDeleteDirectory = err
}

// Has reports whether a file key exists. It is a test helper.
func (m *MemoryObjectStore) Has(key string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.files[key]
	return ok
}

// FileCount returns the number of file objects held. It is a test helper.
func (m *MemoryObjectStore) FileCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.files)
}

// errVersionSourceDown is the sentinel used by tests to simulate a plugin-table
// read failure.
var errVersionSourceDown = errors.New("pluginpruneversions: version source down")

// MemoryVersionSource is an in-memory VersionSource for tests.
type MemoryVersionSource struct {
	mu     sync.RWMutex
	bySlug map[string]string
	fail   error
}

// NewMemoryVersionSource returns an empty in-memory version source.
func NewMemoryVersionSource() *MemoryVersionSource {
	return &MemoryVersionSource{bySlug: make(map[string]string)}
}

// Set records the current market_version pointer for slug.
func (m *MemoryVersionSource) Set(slug, version string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bySlug[slug] = version
}

// SetFail makes CurrentVersion return err for every slug.
func (m *MemoryVersionSource) SetFail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

// CurrentVersion implements VersionSource. It returns the raw pointer without
// validation (the Pruner applies market.ValidVersion), mirroring the split in
// v11 where currentVersion() reads the column and then validates it.
func (m *MemoryVersionSource) CurrentVersion(_ context.Context, slug string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.fail != nil {
		return "", m.fail
	}
	return m.bySlug[slug], nil
}
