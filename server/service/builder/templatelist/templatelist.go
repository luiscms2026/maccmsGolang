// Package templatelist implements the D06 builder slice for the available
// template list `GET /admin/templates` (trace.tsv V39986, v11
// app/common/service/TemplateListService.php list/:58).
//
// List merges the three builtin theme packages (default/kanju/lulu, the 05-ssr
// known constants) with the dynamic template packages installed in object
// storage, deduplicated by dir name and sorted ascending. It is strictly
// read-only: it never writes an object and never caches anything to local
// disk. Dir names are filtered through the shared whitelist isValidName
// (`^[A-Za-z0-9_-]{1,60}$`, TemplateListService.php:168); a name that fails
// the whitelist is silently dropped (no error).
//
// The object-storage side reuses templatepkg/storage: candidates are enumerated
// with ObjectStore.List over the package dir prefix, and the "installed"
// criterion is storage.Service.InstalledVersion (a version whose manifest
// object exists, see templatepkg/storage). A dir with objects but no installed
// version (e.g. only a current.json pointer, or a provenance whose manifest was
// pruned) is not listed.
//
// Out of scope (integrator / later slices): the HTTP route, the template.read
// permission envelope, and the rich per-item shape (is_active/builtin/in_use/
// site_changes) that v11 TemplateService adds on top of this name list. This
// package is the TemplateListService equivalent: it returns the dir-name list.
package templatelist

import (
	"context"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// BuiltinThemes are the three builtin theme packages shipped with the image,
// mirroring v11's theme/ directory default set (default/kanju/lulu, the 05-ssr
// known constants). They are always part of the list regardless of object
// storage content.
var BuiltinThemes = []string{"default", "kanju", "lulu"}

// Service lists available template packages by merging the builtin themes with
// the dynamic packages installed in object storage.
type Service struct {
	store storage.ObjectStore
	pkgs  *storage.Service
}

// New returns a Service over store. Production wires the D16a object-storage
// implementation; MemoryObjectStore backs tests and local dev.
func New(store storage.ObjectStore) *Service {
	return &Service{store: store, pkgs: storage.New(store)}
}

// List returns the merged, deduplicated, sorted list of template dir names.
//
// It seeds the three builtin themes, then enumerates object storage for
// installed dynamic packages. Dir names are filtered through isValidName; a
// package only counts when its InstalledVersion is non-empty. Illegal dir
// names are silently skipped (no error); object-storage read failures are
// returned verbatim (fail-explicit), matching the rest of the Go service
// slices. List performs no writes and keeps no on-disk cache.
func (s *Service) List(ctx context.Context) ([]string, error) {
	names := make(map[string]struct{}, len(BuiltinThemes)+8)
	for _, b := range BuiltinThemes {
		names[b] = struct{}{}
	}

	dirs, err := s.installedDirs(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		names[d] = struct{}{}
	}

	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

// installedDirs returns the sorted dir names of object-storage-installed
// dynamic packages. It lists every object under the template top prefix,
// extracts the dir-name segment, drops invalid names, and keeps only dirs whose
// InstalledVersion is non-empty.
func (s *Service) installedDirs(ctx context.Context) ([]string, error) {
	// storage.DirPrefix("") yields the top-level template package prefix
	// ("templates/"), keeping this package tied to the storage key layout.
	top := storage.DirPrefix("")
	keys, err := s.store.List(ctx, top)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	for _, key := range keys {
		dir, ok := dirName(key, top)
		if !ok || !isValidName(dir) {
			continue
		}
		if _, dup := seen[dir]; dup {
			continue
		}
		v, err := s.pkgs.InstalledVersion(ctx, dir)
		if err != nil {
			return nil, err
		}
		if v == "" {
			continue
		}
		seen[dir] = struct{}{}
	}

	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

// dirName extracts the first path segment after prefix ("templates/foo/..." →
// "foo"). ok is false when the key does not start with prefix or carries no
// dir segment (a bare "templates/" key, or a "//" segment).
func dirName(key, prefix string) (string, bool) {
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(key, prefix)
	if rest == "" {
		return "", false
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		if i == 0 {
			return "", false
		}
		return rest[:i], true
	}
	return rest, true
}

// isValidName mirrors v11 TemplateListService::isValidName
// (`^[A-Za-z0-9_-]{1,60}\z`), the same whitelist templatepkg/storage enforces
// (its copy is unexported). The name is ASCII-only, so len(name) counts
// characters.
func isValidName(name string) bool {
	if name == "" || len(name) > 60 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}
