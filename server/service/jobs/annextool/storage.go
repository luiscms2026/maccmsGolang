package annextool

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// StoragePage is one page of a prefix listing (v11 AnnexStorageProbe::list).
type StoragePage struct {
	Keys      []StorageKey
	NextToken string // "" = no more pages
}

// StorageKey is one listed object.
type StorageKey struct {
	Path string
	Size int64
}

// StorageProbe is the object-storage read surface for the verify/init/scan
// tools (v11 AnnexStorageProbeInterface): exists / list / size / mime. It is a
// read-only surface — the tools never write through it — so a preview can never
// mutate storage. A storage failure surfaces as ErrStorageUnreachable.
type StorageProbe interface {
	Exists(ctx context.Context, disk, path string) (bool, error)
	List(ctx context.Context, disk, prefix, token string, maxKeys int) (StoragePage, error)
	Size(ctx context.Context, disk, path string) (size int64, exists bool, err error)
	Mime(ctx context.Context, disk, path string) (string, error)
}

// ObjectEntry is one directory entry in a one-level browse listing.
type ObjectEntry struct {
	Name       string
	Path       string
	Dir        bool
	Size       int64
	ModifiedAt *time.Time
}

// ObjectLister lists the object store one level at a time for the browse
// service (v11 AnnexBrowseService via Flysystem listContents, non-recursive).
// It is bound to the default disk by the adapter.
type ObjectLister interface {
	DirExists(ctx context.Context, path string) (bool, error)
	List(ctx context.Context, path string) ([]ObjectEntry, error)
}

// MemoryProbe is an in-memory StorageProbe for tests and local dev. It holds
// object sizes keyed by "disk|path". SetUnreachable(true) makes every method
// return ErrStorageUnreachable.
type MemoryProbe struct {
	mu          sync.RWMutex
	objects     map[string]int64
	mimes       map[string]string
	mimeErr     error
	unreachable bool
}

// NewMemoryProbe returns an empty in-memory probe.
func NewMemoryProbe() *MemoryProbe {
	return &MemoryProbe{objects: make(map[string]int64), mimes: make(map[string]string)}
}

// Put seeds an object (test helper).
func (m *MemoryProbe) Put(disk, path string, size int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[disk+"|"+path] = size
}

// SetMime seeds a mime type for disk+path (test helper).
func (m *MemoryProbe) SetMime(disk, path, mime string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mimes[disk+"|"+path] = mime
}

// SetMimeFail makes Mime return err for every call (simulating a HEAD/mime
// probe failure independent of size/exists, which stay healthy).
func (m *MemoryProbe) SetMimeFail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mimeErr = err
}

// SetUnreachable toggles the unreachable flag (test helper).
func (m *MemoryProbe) SetUnreachable(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unreachable = v
}

func (m *MemoryProbe) guard() error {
	if m.unreachable {
		return ErrStorageUnreachable
	}
	return nil
}

// Exists implements StorageProbe.
func (m *MemoryProbe) Exists(_ context.Context, disk, path string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.guard(); err != nil {
		return false, err
	}
	_, ok := m.objects[disk+"|"+path]
	return ok, nil
}

// List implements StorageProbe: prefix listing with a numeric continuation
// token offset.
func (m *MemoryProbe) List(_ context.Context, disk, prefix, token string, maxKeys int) (StoragePage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.guard(); err != nil {
		return StoragePage{}, err
	}
	var matched []StorageKey
	dk := disk + "|"
	for key, size := range m.objects {
		if strings.HasPrefix(key, dk) && strings.HasPrefix(key[len(dk):], prefix) {
			matched = append(matched, StorageKey{Path: key[len(dk):], Size: size})
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].Path < matched[j].Path })

	offset := 0
	if token != "" {
		if n, err := parseOffset(token); err == nil {
			offset = n
		}
	}
	if offset >= len(matched) {
		return StoragePage{Keys: []StorageKey{}}, nil
	}
	end := offset + maxKeys
	if end > len(matched) {
		end = len(matched)
	}
	next := ""
	if end < len(matched) {
		next = itoaOffset(end)
	}
	return StoragePage{Keys: matched[offset:end], NextToken: next}, nil
}

// Size implements StorageProbe.
func (m *MemoryProbe) Size(_ context.Context, disk, path string) (int64, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.guard(); err != nil {
		return 0, false, err
	}
	size, ok := m.objects[disk+"|"+path]
	if !ok {
		return 0, false, nil
	}
	return size, true, nil
}

// Mime implements StorageProbe. It returns "" when no mime is recorded,
// mirroring v11's "取不到 MIME 不影响补登，留空即可". A recorded mime failure is
// returned as-is; the caller (executeInsertChunk) swallows it.
func (m *MemoryProbe) Mime(_ context.Context, disk, path string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.guard(); err != nil {
		return "", err
	}
	if m.mimeErr != nil {
		return "", m.mimeErr
	}
	return m.mimes[disk+"|"+path], nil
}

// MemoryLister is an in-memory ObjectLister for tests and local dev. It holds
// file sizes/mtimes keyed by relative path; directories are inferred from the
// file paths plus any explicitly-registered empty dirs.
type MemoryLister struct {
	mu    sync.RWMutex
	files map[string]listerFile
	dirs  map[string]bool
}

type listerFile struct {
	size     int64
	modified *time.Time
}

// NewMemoryLister returns an empty in-memory lister.
func NewMemoryLister() *MemoryLister {
	return &MemoryLister{files: make(map[string]listerFile), dirs: make(map[string]bool)}
}

// PutFile seeds a file (test helper).
func (m *MemoryLister) PutFile(path string, size int64, modified *time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = listerFile{size: size, modified: modified}
}

// PutDir seeds an explicitly-existing (possibly empty) directory (test helper).
func (m *MemoryLister) PutDir(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs[strings.TrimRight(path, "/")] = true
}

// DirExists implements ObjectLister.
func (m *MemoryLister) DirExists(_ context.Context, path string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	trimmed := strings.TrimRight(path, "/")
	if m.dirs[trimmed] {
		return true, nil
	}
	prefix := trimmed + "/"
	for f := range m.files {
		if strings.HasPrefix(f, prefix) {
			return true, nil
		}
	}
	return false, nil
}

// List implements ObjectLister: one-level children of path (which ends with
// "/" or is the empty root handled by the caller).
func (m *MemoryLister) List(_ context.Context, path string) ([]ObjectEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	dirSeen := map[string]bool{}
	var files []ObjectEntry
	for f, info := range m.files {
		if !strings.HasPrefix(f, path) {
			continue
		}
		rest := f[len(path):]
		if rest == "" {
			continue
		}
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			dirSeen[rest[:idx]] = true
			continue
		}
		files = append(files, ObjectEntry{
			Name:       rest,
			Path:       f,
			Dir:        false,
			Size:       info.size,
			ModifiedAt: info.modified,
		})
	}
	for d := range m.dirs {
		if d == strings.TrimRight(path, "/") {
			continue
		}
		if strings.HasPrefix(d, path) {
			rest := d[len(path):]
			if rest != "" && !strings.Contains(rest, "/") {
				dirSeen[rest] = true
			}
		}
	}

	var dirs []ObjectEntry
	for name := range dirSeen {
		dirs = append(dirs, ObjectEntry{Name: name, Path: path + name + "/", Dir: true})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return append(dirs, files...), nil
}

// parseOffset / itoaOffset implement the numeric continuation-token convention
// of MemoryProbe (tokens are decimal offsets; the real adapter uses S3
// ContinuationToken strings).
func parseOffset(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errBadToken{}
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func itoaOffset(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

type errBadToken struct{}

func (errBadToken) Error() string { return "annextool: bad continuation token" }
