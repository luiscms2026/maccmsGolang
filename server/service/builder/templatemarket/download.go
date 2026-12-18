package templatemarket

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

// Downloader fetches a package body over https with a hard byte cap (v11
// SafeHttpClient::get($url, $maxBytes)). Production wires the SafeHttpClient
// over a controlled outbound proxy with a URL allowlist; tests inject a double.
// The Service additionally re-checks the returned body length against the cap —
// it never trusts the adapter to have enforced it (defense in depth).
type Downloader interface {
	Get(ctx context.Context, url string, maxBytes int) ([]byte, error)
}

// MaxPackageBytes mirrors v11 TemplateMarketService::MAX_PACKAGE_BYTES: the
// hard cap (10 MiB) on the compressed package download.
const MaxPackageBytes = 10 * 1024 * 1024

// Zip extraction limits mirroring v11 SafeZipExtractor. The compressed package
// is already capped at MaxPackageBytes (10 MiB); these additionally bound the
// decompressed output so a zip bomb cannot balloon in memory.
const (
	// maxZipEntries is v11 SafeZipExtractor::MAX_ENTRIES.
	maxZipEntries = 5000
	// maxZipFileBytes is v11 SafeZipExtractor::MAX_FILE_BYTES (10 MiB per file).
	maxZipFileBytes = 10 * 1024 * 1024
	// maxZipTotalBytes is v11 SafeZipExtractor::MAX_TOTAL_BYTES (50 MiB total).
	maxZipTotalBytes = 50 * 1024 * 1024
)

// extractZip decompresses body (a zip archive) in memory and returns
// relpath -> content. It mirrors v11 SafeZipExtractor: entry-count cap, path
// safety (no NUL/%00/backslash/leading slash/windows drive/.. segments), no
// duplicate entries, no symlinks, per-file and total decompressed-byte caps,
// and directory entries skipped. In-memory extraction is the Go equivalent of
// v11's "unzip to a temp dir and clean up on success and failure" — there is no
// temp directory to leak, so cleanup is structural rather than best-effort.
func extractZip(body []byte) (map[string]string, error) {
	r, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, fmt.Errorf("package is not a valid zip: %w", err)
	}
	if len(r.File) > maxZipEntries {
		return nil, fmt.Errorf("zip entry count exceeds limit")
	}

	files := make(map[string]string, len(r.File))
	total := 0
	seen := make(map[string]bool, len(r.File))
	for _, f := range r.File {
		relpath, ok := normalizeZipName(f.Name)
		if !ok || !isSafeRelpath(relpath) {
			return nil, fmt.Errorf("zip entry path unsafe: %q", f.Name)
		}
		if seen[relpath] {
			return nil, fmt.Errorf("zip entry path duplicate: %q", relpath)
		}
		seen[relpath] = true

		if strings.HasSuffix(f.Name, "/") {
			continue // directory entry
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("zip symlink not allowed: %q", f.Name)
		}

		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("zip open entry %q: %w", relpath, err)
		}
		content, err := io.ReadAll(io.LimitReader(rc, maxZipFileBytes+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("zip read entry %q: %w", relpath, err)
		}
		if len(content) > maxZipFileBytes {
			return nil, fmt.Errorf("zip file %q exceeds size limit", relpath)
		}
		total += len(content)
		if total > maxZipTotalBytes {
			return nil, fmt.Errorf("zip decompressed total exceeds limit")
		}
		files[relpath] = string(content)
	}
	return files, nil
}

// normalizeZipName mirrors v11 SafeZipExtractor::normalize: reject NUL / %00 /
// backslash / leading slash / windows drive prefix, drop empty and "." segments,
// reject "..", and rejoin the rest. ok is false when the name is unsafe.
func normalizeZipName(name string) (string, bool) {
	if name == "" || strings.IndexByte(name, 0) >= 0 {
		return "", false
	}
	lower := strings.ToLower(name)
	if strings.Contains(lower, "%00") || strings.ContainsRune(name, '\\') || strings.HasPrefix(name, "/") {
		return "", false
	}
	if len(name) >= 2 && name[1] == ':' {
		return "", false // windows drive prefix
	}
	parts := strings.Split(strings.Trim(name, "/"), "/")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", false
		}
		clean = append(clean, part)
	}
	if len(clean) == 0 {
		return "", false
	}
	return strings.Join(clean, "/"), true
}
