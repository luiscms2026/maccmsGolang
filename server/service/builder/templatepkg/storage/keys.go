package storage

import "strings"

// topPrefix is the fixed object-storage prefix for template packages, mirroring
// v11 TemplatePackageKeys::PREFIX. It is deliberately not configurable: unlike
// site-level static objects (StaticObjectKeys::object_prefix), template
// packages need no per-site custom prefix (design doc 3.1).
const topPrefix = "templates"

// The key builders below reproduce v11
// app/common/service/template/TemplatePackageKeys.php exactly. They only join
// segments; they perform no validation. Callers must ensure {dir} satisfies
// isValidName and {relpath} satisfies isSafeRelpath before building a key —
// the same precondition the PHP class documents.

// CurrentKey is the published/active pointer for dir:
// {"version":"...","published_at":...}.
func CurrentKey(dir string) string {
	return topPrefix + "/" + dir + "/current.json"
}

// ManifestKey is the per-version file manifest {relpath:{hash,size,mtime}}.
// Its existence is the "version installed" criterion (installMarketVersion
// writes it last; enable, version prune and listMarketInstalls all judge
// "installed" by manifest presence).
func ManifestKey(dir, version string) string {
	return topPrefix + "/" + dir + "/manifest/" + version + ".json"
}

// ProvenanceKey is the market-install provenance for one installed version:
// {catalog_item_id, name, catalog_version, admin_id, installed_at}.
func ProvenanceKey(dir, version string) string {
	return topPrefix + "/" + dir + "/provenance/" + version + ".json"
}

// FileKey is the object entity for one file of one version.
func FileKey(dir, version, relpath string) string {
	return topPrefix + "/" + dir + "/files/" + version + "/" + relpath
}

// DirPrefix is the common object-key prefix of every object belonging to dir.
func DirPrefix(dir string) string {
	return topPrefix + "/" + dir
}

// isValidName mirrors v11 TemplateListService::isValidName
// (^[A-Za-z0-9_-]{1,60}\z). The name is ASCII-only, so len(name) counts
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

// isSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: non-empty,
// no NUL byte, no backslash, no leading/trailing '/', and no empty/./..
// segment. It is the pure path-safety check; the extension/prefix whitelist
// belongs to the online-edit gate (TemplateFilePathGuard::isEditable) and the
// market install already ran TemplatePackageFileGuard upstream, so this slice
// only checks path safety — exactly as installMarketVersion does in v11.
func isSafeRelpath(relpath string) bool {
	if relpath == "" {
		return false
	}
	if strings.IndexByte(relpath, 0) >= 0 {
		return false
	}
	if strings.ContainsRune(relpath, '\\') {
		return false
	}
	if strings.HasPrefix(relpath, "/") || strings.HasSuffix(relpath, "/") {
		return false
	}
	for _, seg := range strings.Split(relpath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
