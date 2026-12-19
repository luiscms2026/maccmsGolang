package templatepruneversions

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// Store is the object-storage seam the pruner depends on. It is the narrow
// subset of v11 Filesystem::disk('s3') the prune needs (list / read / single
// delete). A directory delete is expressed by the Pruner as list + delete-each,
// so no recursive-delete primitive is required of the store. storage.ObjectStore
// (templatepkg/storage) satisfies this interface structurally, so the D16a
// production object store plugs in directly and storage.MemoryObjectStore backs
// tests and local dev.
type Store interface {
	List(ctx context.Context, prefix string) ([]string, error)
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// KeepReader resolves template.storage_keep_versions. It returns the configured
// integer, or an error when the config cannot be read or is not an integer; the
// Pruner then falls back to DefaultKeep (mirroring v11 storageKeepVersions). The
// integrator wires it to the settings service's `template` scope; tests inject a
// fixed value or a fault.
type KeepReader func(ctx context.Context) (int, error)

// Result summarizes one prune pass across all packages (v11 pruneAll's return
// shape).
type Result struct {
	Packs           int
	DeletedVersions int
	DeletedOrphans  int
	Failures        int
}

// DirResult summarizes one package's prune (v11 pruneDir's return shape).
type DirResult struct {
	DeletedVersions int
	DeletedOrphans  int
	Failures        int
}

// Pruner implements the template:prune-versions command body (v11
// TemplateVersionPruner). now is injectable for deterministic tests; New defaults
// it to time.Now.
type Pruner struct {
	store Store
	keep  KeepReader
	now   func() time.Time
}

// New returns a Pruner over store and keep. A nil store or keep reader makes the
// Pruner fail closed: PruneAll/PruneDir return errMissingDependency rather than
// panic or report a fake success.
func New(store Store, keep KeepReader) *Pruner {
	return &Pruner{store: store, keep: keep, now: time.Now}
}

// PruneAll prunes every dynamic template package under the top-level prefix and
// returns the summary. Storage failures are counted in Result.Failures (never a
// panic and never a fake success); the only error return is a mis-wired Pruner
// (nil store or keep reader).
func (p *Pruner) PruneAll(ctx context.Context) (Result, error) {
	if err := p.checkWired(); err != nil {
		return Result{}, err
	}
	var total Result
	dirs, err := p.packDirs(ctx)
	if err != nil {
		// Listing the packs failed (object storage unreachable): count one
		// failure and process no pack, mirroring v11 pruneAll's listContents
		// catch. The command layer then exits non-zero.
		total.Failures++
		return total, nil
	}
	for _, dir := range dirs {
		r, err := p.PruneDir(ctx, dir)
		if err != nil {
			return Result{}, err
		}
		total.Packs++
		total.DeletedVersions += r.DeletedVersions
		total.DeletedOrphans += r.DeletedOrphans
		total.Failures += r.Failures
	}
	return total, nil
}

// PruneDir prunes one package dir and returns its summary. An invalid dir name
// is a no-op (v11 pruneDir's early return). Storage failures are counted in
// Failures; the only error return is a mis-wired Pruner.
func (p *Pruner) PruneDir(ctx context.Context, dir string) (DirResult, error) {
	if err := p.checkWired(); err != nil {
		return DirResult{}, err
	}
	r := DirResult{}
	if !isValidName(dir) {
		return r, nil
	}

	current, versions, err := p.currentAndManifests(ctx, dir)
	if err != nil {
		// Reading the current pointer or the manifest list failed: skip the
		// whole pack and count one failure. Deleting without knowing the current
		// version could remove the active version, so this must fail closed.
		r.Failures++
		return r, nil
	}

	sortedDescending(versions)
	keepCount := p.storageKeepVersions(ctx)
	keep := make([]string, 0, keepCount+1)
	for i := 0; i < len(versions) && i < keepCount; i++ {
		keep = append(keep, versions[i])
	}
	if current != "" && !contains(keep, current) {
		// The current version is always kept and does not count toward the N
		// newest (v11: keep set = newest N ∪ current).
		keep = append(keep, current)
	}

	var deleted []string
	for _, version := range versions {
		if contains(keep, version) {
			continue
		}
		if err := p.deleteVersion(ctx, dir, version, &deleted); err != nil {
			r.Failures++
			continue
		}
		r.DeletedVersions++
	}

	// Orphan cleanup: a files/{version}/ without a manifest, older than the
	// grace window, is a write-interruption leftover. A version whose manifest
	// delete succeeded but whose files delete failed in the loop above is
	// retried here (it is already in `deleted`, so it is not double-counted).
	withManifest := diff(versions, deleted)
	filesVersions, err := p.filesVersions(ctx, dir)
	if err != nil {
		r.Failures++
		return r, nil
	}
	for _, version := range filesVersions {
		if contains(withManifest, version) || versionTimestamp(version) >= p.now().Unix()-OrphanGraceSeconds {
			continue
		}
		if err := p.deletePrefix(ctx, filesPrefix(dir, version)); err != nil {
			r.Failures++
			continue
		}
		if !contains(deleted, version) {
			r.DeletedOrphans++
		}
	}
	return r, nil
}

// checkWired fails closed on a nil store or keep reader.
func (p *Pruner) checkWired() error {
	if p.store == nil || p.keep == nil {
		return errMissingDependency
	}
	return nil
}

// packDirs lists the dynamic template package dirs under the top prefix,
// filtered through isValidName and sorted ascending (v11 packDirs).
func (p *Pruner) packDirs(ctx context.Context) ([]string, error) {
	top := storage.DirPrefix("")
	keys, err := p.store.List(ctx, top)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	dirs := make([]string, 0)
	for _, key := range keys {
		dir, ok := dirName(key, top)
		if !ok || !isValidName(dir) {
			continue
		}
		if _, dup := seen[dir]; dup {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs, nil
}

// currentAndManifests reads current.json's version ("" when absent) and the
// manifest versions in one step. Any read/parse failure returns an error so the
// caller skips the whole pack.
func (p *Pruner) currentAndManifests(ctx context.Context, dir string) (string, []string, error) {
	current, err := p.currentVersion(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	versions, err := p.manifestVersions(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	return current, versions, nil
}

// currentVersion returns current.json's version, or "" when current.json does
// not exist. A present-but-invalid current.json is an error (the caller skips
// the pack), mirroring v11's "读不到当前指针就整包跳过".
func (p *Pruner) currentVersion(ctx context.Context, dir string) (string, error) {
	b, err := p.store.Get(ctx, storage.CurrentKey(dir))
	if errors.Is(err, storage.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var cur storage.CurrentPointer
	if err := json.Unmarshal(b, &cur); err != nil {
		return "", err
	}
	if !validVersion(cur.Version) {
		return "", errInvalidCurrent
	}
	return cur.Version, nil
}

// manifestVersions lists the version names of existing manifest objects (v11
// manifestVersions): every `{version}.json` whose version matches the shape.
func (p *Pruner) manifestVersions(ctx context.Context, dir string) ([]string, error) {
	prefix := storage.DirPrefix(dir) + "/manifest/"
	keys, err := p.store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0)
	for _, key := range keys {
		name := strings.TrimPrefix(key, prefix)
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		version := strings.TrimSuffix(name, ".json")
		if validVersion(version) {
			versions = append(versions, version)
		}
	}
	return versions, nil
}

// filesVersions lists the version names of existing files/{version}/ dirs (v11
// filesVersions). A dir "exists" when at least one object is under its prefix.
func (p *Pruner) filesVersions(ctx context.Context, dir string) ([]string, error) {
	prefix := storage.DirPrefix(dir) + "/files/"
	keys, err := p.store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	versions := make([]string, 0)
	for _, key := range keys {
		rest := strings.TrimPrefix(key, prefix)
		if rest == "" {
			continue
		}
		version := rest
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			version = rest[:i]
		}
		if !validVersion(version) {
			continue
		}
		if _, dup := seen[version]; dup {
			continue
		}
		seen[version] = struct{}{}
		versions = append(versions, version)
	}
	return versions, nil
}

// storageKeepVersions resolves the effective keep count: the configured value
// clamped to [MinKeep, MaxKeep], or DefaultKeep when the reader errors (v11
// storageKeepVersions).
func (p *Pruner) storageKeepVersions(ctx context.Context) int {
	v, err := p.keep(ctx)
	if err != nil {
		return DefaultKeep
	}
	return clampKeep(v)
}

// deleteVersion removes one version in v11's fixed order: manifest first (the
// version becomes immediately non-materialisable), then the files prefix. It
// appends version to deleted as soon as the manifest delete succeeds, matching
// v11's `$deleted[] = $version` placement, so a files-delete failure leaves the
// version recorded as deleted for the orphan re-try.
func (p *Pruner) deleteVersion(ctx context.Context, dir, version string, deleted *[]string) error {
	if err := p.store.Delete(ctx, storage.ManifestKey(dir, version)); err != nil {
		return err
	}
	*deleted = append(*deleted, version)
	if err := p.deletePrefix(ctx, filesPrefix(dir, version)); err != nil {
		return err
	}
	return nil
}

// deletePrefix deletes every object under prefix (list + delete each), the Go
// equivalent of v11 deleteDirectory. A single Delete failure aborts and leaves
// the remaining objects, matching object storage's best-effort semantics.
func (p *Pruner) deletePrefix(ctx context.Context, prefix string) error {
	keys, err := p.store.List(ctx, prefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := p.store.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// filesPrefix is the object-key prefix of one version's files dir.
func filesPrefix(dir, version string) string {
	return storage.DirPrefix(dir) + "/files/" + version + "/"
}
