package themepreset

import (
	"errors"
	"regexp"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// Object keys extending the template-package key layout (v11
// TemplatePackageKeys) with the theme-design blobs, mirroring the unexported
// themedesign helpers of the same name. They build on storage.DirPrefix so the
// prefix stays consistent with the templatepkg/storage slice.
func draftKey(dir string) string     { return storage.DirPrefix(dir) + "/draft.json" }
func publishedKey(dir string) string { return storage.DirPrefix(dir) + "/published.json" }
func designHistoryKey(dir, ts string) string {
	return storage.DirPrefix(dir) + "/history/" + ts + ".json"
}

// reservedDirs are v11 ThemeDesignService::RESERVED_DIRS: never allowed as a
// new theme directory name (the site-building copy-source dirs).
var reservedDirs = map[string]struct{}{
	"np2-starter": {},
	"pb-starter":  {},
	"starter":     {},
}

// newDirPattern mirrors ThemeDesignService::NEW_DIR_PATTERN
// (^[a-z][a-z0-9_-]{1,31}\z): a brand-new theme dir must be lowercase, start
// with a letter and avoid the reserved dirs.
var newDirPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// isAllowedNewDir reports whether dir is a valid, non-reserved new-theme name
// (v11 ThemeDesignService::isAllowedNewDir).
func isAllowedNewDir(dir string) bool {
	if !newDirPattern.MatchString(dir) {
		return false
	}
	_, reserved := reservedDirs[dir]
	return !reserved
}

// errHistoryCollision is returned by writeHistory when the retry budget is
// exhausted and the candidate timestamp still collides with an existing
// snapshot. A fresh dir can only ever hold one snapshot per CreateFromPreset
// call, so this is a defensive edge case.
var errHistoryCollision = errors.New("themepreset: history timestamp collision")

// maxHistoryCollisionRetries is the number of extra timestamp draws allowed on
// a history timestamp collision (mirroring themedesign.writeHistory).
const maxHistoryCollisionRetries = 5

// normalizeNewDir lowercases and trims a new-dir name (v11
// assertNewDirAvailable).
func normalizeNewDir(newDir string) string {
	return strings.ToLower(strings.TrimSpace(newDir))
}
