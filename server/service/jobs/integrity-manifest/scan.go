package integritymanifest

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// excludedTopLevel is the set of top-level paths that are never included in the
// manifest, mirroring v11 IntegrityManifestService::EXCLUDED_TOP_LEVEL verbatim
// (the release script's PROTECT_EXCLUDES/DEV_EXCLUDES plus the defensive `.git`
// and the bundle file itself). `vendor` is not here — its inclusion is
// controlled by includeVendor, exactly as in v11.
var excludedTopLevel = []string{
	".env", "runtime", "REVISION",
	"tests", "docs", "admin-ui", "docker",
	"phpunit.xml", "phpstan.neon", ".php-cs-fixer.php",
	"AGENTS.md", "CLAUDE.md", ".gitignore",
	".git",
	BundleFile,
}

// excludedNestedPrefixes are the relative path prefixes (finer than top-level)
// that are never included, mirroring v11 EXCLUDED_NESTED_PREFIXES: public/storage
// is user data under the single-node fallback upload disk, not application code.
var excludedNestedPrefixes = []string{
	"public/storage/",
}

// ScanLocalFiles walks root and returns a map of relative path (forward-slash)
// => lowercase sha256 hex for every in-scope regular file, applying the v11
// exclusion rules. It is exported so the runtime scan worker (integrity.scan)
// can reuse the exact same scope as the baseline generator — the v11 guarantee
// that "which files are in range" never drifts between generation and scan.
//
// Symlinks and other non-regular files are skipped (v11 isFile() does not follow
// symlinks). Unlike v11's silent skip of unhashable files, any walk or hash
// error is returned, so a partial manifest is never produced (fail-closed).
func ScanLocalFiles(root string, includeVendor bool) (map[string]string, error) {
	root = filepath.Clean(root)
	if st, err := os.Stat(root); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, &os.PathError{Op: "scan", Path: root, Err: fs.ErrInvalid}
	}

	excludedTop := append([]string(nil), excludedTopLevel...)
	if !includeVendor {
		excludedTop = append(excludedTop, "vendor")
	}

	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}

		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)

		if isTopLevel(rel) && containsStr(excludedTop, d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if d.IsDir() {
			relDir := rel + "/"
			for _, prefix := range excludedNestedPrefixes {
				if strings.HasPrefix(relDir, prefix) {
					return filepath.SkipDir
				}
			}
			return nil
		}

		if !d.Type().IsRegular() {
			return nil
		}

		hash, herr := hashFile(path)
		if herr != nil {
			return herr
		}
		files[rel] = hash
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// isTopLevel reports whether rel has no path separator, i.e. the entry sits
// directly under the scan root (v11 dirname($path) === $root).
func isTopLevel(rel string) bool {
	return !strings.ContainsRune(rel, '/')
}

// hashFile returns the lowercase hex sha256 of the file at path, streaming the
// contents so large files are not buffered whole (v11 hash_file('sha256', …)).
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// containsStr reports whether list contains s.
func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
