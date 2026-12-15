package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"
)

// ManifestEntry is one file's record in a version manifest, mirroring the v11
// wire shape {hash: sha256-hex, size: byte length, mtime: unix seconds}.
type ManifestEntry struct {
	Hash  string `json:"hash"`
	Size  int    `json:"size"`
	Mtime int64  `json:"mtime"`
}

// Manifest maps relpath -> entry.
type Manifest map[string]ManifestEntry

// CurrentPointer is the content of current.json.
type CurrentPointer struct {
	Version     string `json:"version"`
	PublishedAt int64  `json:"published_at"`
}

// Service owns the object-storage version writes and the version criteria.
// now and rand are injectable for deterministic tests; New defaults them to
// time.Now and crypto/rand.
type Service struct {
	store ObjectStore
	now   func() time.Time
	rand  io.Reader
}

// New returns a Service backed by store. Production wires the D16a
// object-storage implementation; MemoryObjectStore backs tests.
func New(store ObjectStore) *Service {
	return &Service{
		store: store,
		now:   time.Now,
		rand:  rand.Reader,
	}
}

// InstallMarketVersion implements v11 TemplatePackageService::installMarketVersion:
// write the (already whitelisted/gated) files as a brand-new version of dir
// plus provenance/{version}.json, then manifest/{version}.json last — its
// presence is the "version installed" criterion. It does NOT write
// current.json or touch template.active (install and enable are separate
// steps). On any failure it best-effort deletes every object written in this
// attempt and returns the original error, so no half-installed version (a
// version without its manifest) is left behind.
//
// files maps relpath -> content. Each relpath must satisfy isSafeRelpath
// (path traversal protection); the extension/prefix whitelist was already
// enforced upstream (TemplatePackageFileGuard) before this write path.
func (s *Service) InstallMarketVersion(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (string, error) {
	if err := validateInstallInput(dir, files); err != nil {
		return "", err
	}
	return s.installVersion(ctx, dir, files, provenance)
}

// RebuildPageBuilderTheme implements v11 ThemeDesignService::rebuildPageBuilderTheme
// idempotency: it publishes files as a new version of dir unless the current
// version's manifest already carries an identical sha256 for every file, in
// which case it returns nil and writes nothing ("同配置重放逐文件 sha256 相同
// 不新增版本"). Publishing writes files -> manifest -> current.json (the
// current.json pointer switches last, after the version is already installed).
func (s *Service) RebuildPageBuilderTheme(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (*string, error) {
	if err := validateInstallInput(dir, files); err != nil {
		return nil, err
	}

	current, err := s.CurrentVersion(ctx, dir)
	if err != nil {
		return nil, err
	}
	if current != "" {
		same, err := s.sha256Identical(ctx, dir, current, files)
		if err != nil {
			return nil, err
		}
		if same {
			return nil, nil
		}
	}

	version, err := s.installVersion(ctx, dir, files, provenance)
	if err != nil {
		return nil, err
	}
	if err := s.SetCurrent(ctx, dir, version); err != nil {
		return nil, err
	}
	return &version, nil
}

// VersionInstalled reports the "version installed" criterion: the version's
// manifest object exists.
func (s *Service) VersionInstalled(ctx context.Context, dir, version string) (bool, error) {
	return s.store.Exists(ctx, ManifestKey(dir, version))
}

// CurrentVersion returns the version named by current.json, or "" when there is
// no current pointer yet.
func (s *Service) CurrentVersion(ctx context.Context, dir string) (string, error) {
	b, err := s.store.Get(ctx, CurrentKey(dir))
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var p CurrentPointer
	if err := json.Unmarshal(b, &p); err != nil {
		return "", err
	}
	return p.Version, nil
}

// SetCurrent writes current.json pointing at version (the enable/publish
// pointer switch). It is a separate step from install, mirroring v11's
// install-then-activate flow.
func (s *Service) SetCurrent(ctx context.Context, dir, version string) error {
	b, err := marshalJSON(CurrentPointer{Version: version, PublishedAt: s.now().Unix()})
	if err != nil {
		return err
	}
	return s.store.Put(ctx, CurrentKey(dir), b)
}

// InstalledVersion returns the latest installed version of dir — the newest
// provenance whose manifest still exists — or "" when dir has no installed
// version. It is the "version installed" criterion in action: a version whose
// manifest was never written (or was pruned) is not counted.
func (s *Service) InstalledVersion(ctx context.Context, dir string) (string, error) {
	prefix := DirPrefix(dir) + "/provenance/"
	keys, err := s.store.List(ctx, prefix)
	if err != nil {
		return "", err
	}
	var versions []string
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, ".json") {
			continue
		}
		versions = append(versions, strings.TrimSuffix(strings.TrimPrefix(key, prefix), ".json"))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))
	for _, v := range versions {
		ok, err := s.store.Exists(ctx, ManifestKey(dir, v))
		if err != nil {
			return "", err
		}
		if ok {
			return v, nil
		}
	}
	return "", nil
}

// installVersion writes files -> provenance -> manifest (manifest last) for a
// brand-new version. On any failure it best-effort deletes every object
// written so far in this call and returns the original error.
func (s *Service) installVersion(ctx context.Context, dir string, files map[string]string, provenance map[string]any) (version string, err error) {
	version, err = s.nextVersion()
	if err != nil {
		return "", err
	}

	var written []string
	manifest := make(Manifest, len(files))

	// Best-effort cleanup: on any failure remove every object this attempt has
	// written. The manifest is written last and removed like the rest, so no
	// version can be left half-installed. Cleanup uses a context without the
	// caller's cancel/deadline so it still runs after a cancellation.
	defer func() {
		if err != nil {
			for _, key := range written {
				_ = s.store.Delete(context.WithoutCancel(ctx), key)
			}
		}
	}()

	now := s.now().Unix()
	// Deterministic relpath order: v11 iterates the PHP array's insertion
	// order; Go maps are unordered, so sort for a stable manifest and a
	// predictable fault-injection point.
	for _, relpath := range sortedKeys(files) {
		if !isSafeRelpath(relpath) {
			return "", ErrValidation
		}
		content := files[relpath]
		key := FileKey(dir, version, relpath)
		// Record the key before the Put so an ambiguous failure (the object
		// store committed the write but reported an error) is still cleaned
		// up — matching v11 installMarketVersion's `$written[] = ...` before
		// write and guaranteeing "no residual object" on failure.
		written = append(written, key)
		if err = s.store.Put(ctx, key, []byte(content)); err != nil {
			return "", err
		}
		sum := sha256.Sum256([]byte(content))
		manifest[relpath] = ManifestEntry{
			Hash:  hex.EncodeToString(sum[:]),
			Size:  len(content),
			Mtime: now,
		}
	}

	provKey := ProvenanceKey(dir, version)
	provBytes, err := marshalJSON(provenance)
	if err != nil {
		return "", err
	}
	written = append(written, provKey)
	if err = s.store.Put(ctx, provKey, provBytes); err != nil {
		return "", err
	}

	manKey := ManifestKey(dir, version)
	manBytes, err := marshalJSON(manifest)
	if err != nil {
		return "", err
	}
	written = append(written, manKey)
	if err = s.store.Put(ctx, manKey, manBytes); err != nil {
		return "", err
	}

	return version, nil
}

// sha256Identical reports whether every file's sha256 matches the current
// manifest entry, mirroring v11 rebuildPageBuilderTheme's idempotency check
// (it compares only the files being published; extra manifest entries from
// previously removed files do not count as a difference).
func (s *Service) sha256Identical(ctx context.Context, dir, version string, files map[string]string) (bool, error) {
	b, err := s.store.Get(ctx, ManifestKey(dir, version))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var manifest Manifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		return false, err
	}
	for relpath, content := range files {
		entry, ok := manifest[relpath]
		if !ok {
			return false, nil
		}
		sum := sha256.Sum256([]byte(content))
		if entry.Hash != hex.EncodeToString(sum[:]) {
			return false, nil
		}
	}
	return true, nil
}

// nextVersion mirrors v11 TemplatePackageService::nextVersion: YmdHis (14
// digits) + '-' + 8 hex chars from 4 random bytes.
func (s *Service) nextVersion() (string, error) {
	ts := s.now().Format("20060102150405")
	var b [4]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", err
	}
	return ts + "-" + hex.EncodeToString(b[:]), nil
}

// validateInstallInput mirrors installMarketVersion's preconditions: dir is a
// valid non-underscore-prefixed name and files is non-empty.
func validateInstallInput(dir string, files map[string]string) error {
	if !isValidName(dir) || strings.HasPrefix(dir, "_") {
		return ErrValidation
	}
	if len(files) == 0 {
		return ErrValidation
	}
	return nil
}

// marshalJSON encodes v the way v11 json_encode(..., JSON_UNESCAPED_UNICODE |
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

// sortedKeys returns the map keys in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
