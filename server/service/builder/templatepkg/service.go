package templatepkg

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatelist"
	"io"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// FileEntry is one item of Tree's result (v11 tree()'s per-file shape).
type FileEntry struct {
	Path     string `json:"path"`
	Size     int    `json:"size"`
	Mtime    string `json:"mtime"`
	Editable bool   `json:"editable"`
}

// FileContent is ReadFile's result (v11 readFile()'s shape).
type FileContent struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Editable bool   `json:"editable"`
	Size     int    `json:"size"`
}

// SaveResult is the write operations' result (v11 writeVersion()'s shape).
type SaveResult struct {
	Dir     string `json:"dir"`
	Path    string `json:"path"`
	Version string `json:"version"`
	SavedAt int64  `json:"saved_at"`
}

// Snapshot is one edit-history snapshot (v11 fileHistory()'s shape).
type Snapshot struct {
	Timestamp string `json:"timestamp"`
	Size      int    `json:"size"`
}

// Service implements the online-edit operations (Tree/ReadFile/SaveFile/
// DeleteFile/FileHistory/RollbackFile) over the object store. It is the Go
// equivalent of v11 TemplatePackageService's online-edit slice. now and rand are
// injectable for deterministic tests; New defaults them to time.Now and
// crypto/rand.
type Service struct {
	store storage.ObjectStore
	gate  *Gate
	now   func() time.Time
	rand  io.Reader
}

// New returns a Service backed by store. Production wires the D16a object-storage
// implementation; storage.MemoryObjectStore backs tests.
func New(store storage.ObjectStore) *Service {
	return &Service{
		store: store,
		gate:  NewGate(),
		now:   time.Now,
		rand:  rand.Reader,
	}
}

// Tree lists the current files of dir with size/mtime/editable (v11 tree()).
func (s *Service) Tree(ctx context.Context, dir string) ([]FileEntry, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	stats, err := s.currentFileStats(ctx, dir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(stats))
	for p := range stats {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	items := make([]FileEntry, 0, len(paths))
	for _, p := range paths {
		stat := stats[p]
		items = append(items, FileEntry{
			Path:     p,
			Size:     stat.Size,
			Mtime:    time.Unix(stat.Mtime, 0).UTC().Format(time.RFC3339),
			Editable: isEditable(p),
		})
	}
	return items, nil
}

// ReadFile reads one file's current content (v11 readFile()).
func (s *Service) ReadFile(ctx context.Context, dir, relpath string) (*FileContent, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := assertEditable(relpath); err != nil {
		return nil, err
	}
	content, err := s.readCurrent(ctx, dir, relpath)
	if err != nil {
		return nil, err
	}
	return &FileContent{
		Path:     relpath,
		Content:  content,
		Editable: true,
		Size:     len(content),
	}, nil
}

// SaveFile saves one file (v11 saveFile()): the editable-extension whitelist,
// then the ThemeGate equivalent for .twig files (or the server-code guard for
// .js/.css/.xml), then a new immutable version. Rejection never mutates the
// stored content (atomicity).
func (s *Service) SaveFile(ctx context.Context, dir, relpath, content string) (*SaveResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := assertEditable(relpath); err != nil {
		return nil, err
	}
	if isTwig(relpath) {
		if r := s.gate.Run(content); !r.Passed {
			return nil, rejected(strings.Join(r.Errors, "; "))
		}
	} else if hasServerCode(content) {
		return nil, ErrTemplateFileRejected
	}
	return s.writeVersion(ctx, dir, relpath, &content)
}

// DeleteFile deletes one file (v11 deleteFile()).
func (s *Service) DeleteFile(ctx context.Context, dir, relpath string) (*SaveResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := assertEditable(relpath); err != nil {
		return nil, err
	}
	if _, err := s.readCurrent(ctx, dir, relpath); err != nil {
		return nil, err // includes ErrNotFound
	}
	return s.writeVersion(ctx, dir, relpath, nil)
}

// FileHistory lists the edit snapshots for one file, newest first (v11
// fileHistory()). A listing error yields an empty list (v11 catches Throwable and
// returns []), while the dir/relpath validation errors still propagate.
func (s *Service) FileHistory(ctx context.Context, dir, relpath string) ([]Snapshot, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := assertEditable(relpath); err != nil {
		return nil, err
	}
	digest := relpathDigest(relpath)
	keys, err := s.store.List(ctx, historyEditPrefix(dir))
	if err != nil {
		return []Snapshot{}, nil
	}
	var items []Snapshot
	for _, key := range keys {
		name := path.Base(key)
		if !strings.Contains(name, "_"+digest+".") {
			continue
		}
		ts, _, ok := strings.Cut(name, "_")
		if !ok {
			continue
		}
		b, err := s.store.Get(ctx, key)
		if err != nil {
			continue
		}
		items = append(items, Snapshot{Timestamp: ts, Size: len(b)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Timestamp > items[j].Timestamp })
	return items, nil
}

// RollbackFile restores one file to an earlier snapshot (v11 rollbackFile()): the
// 17-digit timestamp gate, the snapshot read, then (for .twig) the gate re-check,
// then a new immutable version.
func (s *Service) RollbackFile(ctx context.Context, dir, relpath, ts string) (*SaveResult, error) {
	if err := s.assertDirExists(ctx, dir); err != nil {
		return nil, err
	}
	if err := assertEditable(relpath); err != nil {
		return nil, err
	}
	if !isHistoryTimestamp(ts) {
		return nil, ErrValidation
	}
	b, err := s.store.Get(ctx, historyEditKey(dir, ts, relpath, extensionOf(relpath)))
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	content := string(b)
	if isTwig(relpath) {
		if r := s.gate.Run(content); !r.Passed {
			return nil, rejected(strings.Join(r.Errors, "; "))
		}
	}
	return s.writeVersion(ctx, dir, relpath, &content)
}

// writeVersion writes a brand-new version of dir: it copies every unchanged file
// forward (object-store read+write), writes (or omits, for a delete) the one
// changed file, writes the manifest, switches current.json last, and — only when
// the file already had prior content — snapshots that "before" content under
// history/edits/. A nil newContent means "omit relpath from the new version"
// (delete). On any failure before current.json switches, the previously active
// version is untouched.
func (s *Service) writeVersion(ctx context.Context, dir, relpath string, newContent *string) (*SaveResult, error) {
	newVersion, err := s.nextVersion()
	if err != nil {
		return nil, err
	}
	historyTS := s.historyTimestamp()

	source, err := s.effectiveVersion(ctx, dir)
	if err != nil {
		return nil, err
	}
	manifest, err := s.readManifest(ctx, dir, source)
	if err != nil {
		return nil, err
	}

	newManifest := make(storage.Manifest, len(manifest)+1)
	var previousContent *string

	// Copy forward every unchanged file.
	for p, entry := range manifest {
		if p == relpath {
			// Snapshot the "before" content (only when the file already exists).
			if b, err := s.store.Get(ctx, storage.FileKey(dir, source, p)); err == nil {
				c := string(b)
				previousContent = &c
			}
			continue
		}
		b, err := s.store.Get(ctx, storage.FileKey(dir, source, p))
		if err != nil {
			return nil, err
		}
		if err := s.store.Put(ctx, storage.FileKey(dir, newVersion, p), b); err != nil {
			return nil, err
		}
		newManifest[p] = entry
	}

	// Write the changed file (skip for delete).
	if newContent != nil {
		content := *newContent
		if err := s.store.Put(ctx, storage.FileKey(dir, newVersion, relpath), []byte(content)); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(content))
		newManifest[relpath] = storage.ManifestEntry{
			Hash:  hex.EncodeToString(sum[:]),
			Size:  len(content),
			Mtime: s.now().Unix(),
		}
	}

	// Manifest (installed criterion), then current.json last.
	manBytes, err := marshalJSON(newManifest)
	if err != nil {
		return nil, err
	}
	if err := s.store.Put(ctx, storage.ManifestKey(dir, newVersion), manBytes); err != nil {
		return nil, err
	}

	savedAt := s.now().Unix()
	curBytes, err := marshalJSON(storage.CurrentPointer{Version: newVersion, PublishedAt: savedAt})
	if err != nil {
		return nil, err
	}
	if err := s.store.Put(ctx, storage.CurrentKey(dir), curBytes); err != nil {
		return nil, err
	}

	// "Before" snapshot (only when the file had prior content).
	if previousContent != nil {
		if err := s.store.Put(ctx, historyEditKey(dir, historyTS, relpath, extensionOf(relpath)), []byte(*previousContent)); err != nil {
			return nil, err
		}
	}

	return &SaveResult{Dir: dir, Path: relpath, Version: newVersion, SavedAt: savedAt}, nil
}

// currentFileStats returns the current version's manifest (relpath -> entry).
func (s *Service) currentFileStats(ctx context.Context, dir string) (storage.Manifest, error) {
	version, err := s.effectiveVersion(ctx, dir)
	if err != nil {
		return nil, err
	}
	if version == "" {
		return storage.Manifest{}, nil
	}
	return s.readManifest(ctx, dir, version)
}

// readManifest reads one version's manifest object.
func (s *Service) readManifest(ctx context.Context, dir, version string) (storage.Manifest, error) {
	b, err := s.store.Get(ctx, storage.ManifestKey(dir, version))
	if err != nil {
		return nil, err
	}
	var m storage.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// readCurrent reads one file's current content, translating a missing object to
// ErrNotFound.
func (s *Service) readCurrent(ctx context.Context, dir, relpath string) (string, error) {
	version, err := s.effectiveVersion(ctx, dir)
	if err != nil {
		return "", err
	}
	if version == "" {
		return "", ErrNotFound
	}
	b, err := s.store.Get(ctx, storage.FileKey(dir, version, relpath))
	if errors.Is(err, storage.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// currentVersion reads current.json's version, or "" when there is none.
func (s *Service) currentVersion(ctx context.Context, dir string) (string, error) {
	b, err := s.store.Get(ctx, storage.CurrentKey(dir))
	if errors.Is(err, storage.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var p storage.CurrentPointer
	if err := json.Unmarshal(b, &p); err != nil {
		return "", err
	}
	return p.Version, nil
}

// effectiveVersion returns the version online editing operates on: current.json's
// pointer, or — for a market-installed-but-not-yet-activated package — the
// lexicographically greatest installed version (the version format sorts by
// occurrence time).
func (s *Service) effectiveVersion(ctx context.Context, dir string) (string, error) {
	v, err := s.currentVersion(ctx, dir)
	if err != nil {
		return "", err
	}
	if v != "" {
		return v, nil
	}
	keys, err := s.store.List(ctx, storage.DirPrefix(dir)+"/manifest/")
	if err != nil {
		return "", err
	}
	best := ""
	for _, key := range keys {
		name := path.Base(key)
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		if candidate := strings.TrimSuffix(name, ".json"); candidate > best {
			best = candidate
		}
	}
	return best, nil
}

// assertDirExists validates dir and that it has an active or installed version.
func (s *Service) assertDirExists(ctx context.Context, dir string) error {
	if !isValidName(dir) {
		return ErrValidation
	}
	v, err := s.effectiveVersion(ctx, dir)
	if err != nil {
		return err
	}
	if v == "" && !slices.Contains(templatelist.BuiltinThemes, dir) {
		return ErrTemplateInvalid
	}
	return nil
}

// assertEditable rejects relpaths outside the online-edit whitelist (path
// traversal, executable extensions, or an extension outside the editable set),
// mirroring v11 TemplateFilePathGuard::isEditable.
func assertEditable(relpath string) error {
	if !isEditable(relpath) {
		return ErrValidation
	}
	return nil
}

// nextVersion mirrors v11 TemplatePackageService::nextVersion: YmdHis (14 digits)
// + '-' + 8 hex chars from 4 random bytes.
func (s *Service) nextVersion() (string, error) {
	ts := s.now().Format("20060102150405")
	var b [4]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", err
	}
	return ts + "-" + hex.EncodeToString(b[:]), nil
}

// historyTimestamp mirrors v11 TemplatePackageService::historyTimestamp: YmdHis
// (14 digits) + 3 millisecond digits = 17 digits, so two saves of the same
// relpath within the same second still produce distinct snapshot timestamps.
func (s *Service) historyTimestamp() string {
	t := s.now()
	ms := t.Nanosecond() / int(time.Millisecond)
	if ms >= 1000 {
		ms = 999
	}
	return t.Format("20060102150405") + fmt.Sprintf("%03d", ms)
}

// marshalJSON encodes v the way v11 json_encode(JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES) does: no HTML escaping, no trailing newline.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
