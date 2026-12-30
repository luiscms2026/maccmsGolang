// Package themepackpage implements the THEMEPACK01 theme-pack static-asset
// guard: the relpath safety validation for the /td-pkg-asset/:dir/<relpath>
// route (theme design preview). The actual asset serving (preview token verify,
// dynamic-pack materialize, object-storage read, mime guess) is D06 builder;
// this slice only provides the reusable safe-relpath guard so the SSR/asset
// route can reject traversal without touching the D06 pack cache.
package themepackpage

import (
	"strings"
)

// IsSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: no ".."
// segments, no leading/trailing slash, no "//", no "\\", no NUL. The relpath is
// a single path relative to a pack root.
func IsSafeRelpath(relpath string) bool {
	if relpath == "" || relpath == "." {
		return false
	}
	if strings.ContainsAny(relpath, "\\\x00") {
		return false
	}
	if strings.HasPrefix(relpath, "/") || strings.HasSuffix(relpath, "/") {
		return false
	}
	if strings.Contains(relpath, "//") {
		return false
	}
	for _, seg := range strings.Split(relpath, "/") {
		if seg == ".." || seg == "" {
			return false
		}
	}
	return true
}

// IsAllowedRelpath mirrors the controller's isAllowedRelpath: only pack assets
// under the allowed subdirectories / extensions are served (no arbitrary file
// read). A conservative whitelist: assets/*, css/*, js/*, images/*, fonts/*.
func IsAllowedRelpath(relpath string) bool {
	if !IsSafeRelpath(relpath) {
		return false
	}
	allowedPrefixes := []string{"assets/", "asset/", "css/", "js/", "images/", "img/", "fonts/", "public/"}
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(relpath, p) {
			return true
		}
	}
	return false
}

// Normalize converts backslashes to forward slashes (v11 str_replace) before
// the guard runs.
func Normalize(relpath string) string {
	return strings.ReplaceAll(relpath, "\\", "/")
}
