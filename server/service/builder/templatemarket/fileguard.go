package templatemarket

import (
	"path"
	"regexp"
	"strings"
)

// This file mirrors v11 TemplatePackageFileGuard: the file-level whitelist for a
// whole template package extracted from a market zip (a wider allowlist than the
// online-edit TemplateFilePathGuard — it also admits images, fonts, info.ini and
// config.defaults.json). Path safety (.., absolute paths, backslashes, NUL) is
// reused from isSafeRelpath.

// assetExtensions are the extensions allowed under asset/ (v11
// TemplatePackageFileGuard::ASSET_EXTENSIONS).
var assetExtensions = map[string]struct{}{
	"css": {}, "js": {}, "png": {}, "jpg": {}, "jpeg": {}, "gif": {}, "webp": {},
	"ico": {}, "svg": {}, "woff": {}, "woff2": {}, "ttf": {}, "otf": {}, "eot": {},
	"json": {}, "properties": {},
}

// rootFiles are the package-root metadata files allowed verbatim (v11
// TemplatePackageFileGuard::ROOT_FILES).
var rootFiles = map[string]struct{}{
	"info.ini": {}, "config.defaults.json": {}, "config.defaults.json.example": {},
}

// dangerousExtPattern rejects any path segment containing a php-family extension
// (.php/.phtml/.phar/.inc, optionally followed by one digit, then '.' or end of
// segment) — the double-extension blacklist, e.g. x.php.png.
var dangerousExtPattern = regexp.MustCompile(`(?i)\.(?:php\d?|phtml|phar|inc)(?:\.|$)`)

// svgActiveContentPattern rejects active SVG content: <script, on*= handlers and
// javascript: URLs (v11 TemplatePackageFileGuard).
var svgActiveContentPattern = regexp.MustCompile(`(?i)<script|on[a-z]+\s*=|javascript:`)

// serverScriptPattern / hasServerCode reproduce v11 TemplateEditContentGuard
// (the server-code check applied to .xml files, which are served as static
// resources and never executed). It is the same rule templatepkg keeps for the
// online-edit path, re-stated locally (this package must not widen templatepkg's
// surface).
var serverScriptPattern = regexp.MustCompile(`(?i)<script[^>]*language\s*=\s*["']?php`)

// hasServerCode reports whether content contains server-side code (v11
// TemplateEditContentGuard::hasServerCode).
func hasServerCode(content string) bool {
	lower := strings.ToLower(content)
	if serverScriptPattern.MatchString(lower) {
		return true
	}
	if strings.Contains(lower, "<%") {
		return true
	}
	if strings.Contains(lower, "{php}") {
		return true
	}
	return hasPHPOpenTag(lower)
}

// hasPHPOpenTag reports a PHP open tag ("<?") that is not an XML declaration /
// processing instruction, mirroring v11 /<\?(?!xml[\s-])/i.
func hasPHPOpenTag(lower string) bool {
	for i := 0; i+1 < len(lower); i++ {
		if lower[i] != '<' || lower[i+1] != '?' {
			continue
		}
		rest := lower[i+2:]
		if strings.HasPrefix(rest, "xml") {
			after := rest[3:]
			if after == "" {
				return true
			}
			if after[0] == ' ' || after[0] == '\t' || after[0] == '\n' || after[0] == '\r' || after[0] == '-' {
				continue // XML declaration / processing instruction: allowed.
			}
			return true
		}
		return true
	}
	return false
}

// rejectFile returns nil when relpath/content is allowed into a template
// package, otherwise a rejection reason (log-only, never echoed to the caller).
// It is the v11 TemplatePackageFileGuard::reject equivalent.
func rejectFile(relpath, content string) string {
	if !isSafeRelpath(relpath) {
		return "unsafe_path"
	}
	for _, segment := range strings.Split(relpath, "/") {
		if strings.HasPrefix(segment, ".") {
			return "hidden_file"
		}
		if strings.EqualFold(segment, "web.config") {
			return "server_config_file"
		}
		if dangerousExtPattern.MatchString(segment) {
			return "dangerous_extension"
		}
	}

	if _, ok := rootFiles[relpath]; ok {
		return ""
	}

	ext := strings.ToLower(path.Ext(relpath))
	ext = strings.TrimPrefix(ext, ".")

	if ext == "xml" {
		if hasServerCode(content) {
			return "xml_server_code"
		}
		return ""
	}

	if strings.HasPrefix(relpath, "asset/") {
		if _, ok := assetExtensions[ext]; !ok {
			return "extension_not_allowed"
		}
		if ext == "svg" && svgActiveContentPattern.MatchString(content) {
			return "svg_active_content"
		}
		return ""
	}

	if ext == "twig" {
		return ""
	}
	return "extension_not_allowed"
}

// rejectPackage returns "" when the whole package passes, otherwise the first
// rejection reason as "<relpath>: <reason>" or "missing_html". It mirrors v11
// TemplatePackageFileGuard::rejectPackage: every file must pass rejectFile, and
// the package must contain at least one .twig under html/.
func rejectPackage(files map[string]string) string {
	hasHTML := false
	for relpath, content := range files {
		if reason := rejectFile(relpath, content); reason != "" {
			return relpath + ": " + reason
		}
		if strings.HasPrefix(relpath, "html/") {
			hasHTML = true
		}
	}
	if !hasHTML {
		return "missing_html"
	}
	return ""
}

// unwrap strips a single top-level directory when every file lives under that
// same top segment, none lives at the root, and the top segment is not html /
// asset (v11 TemplatePackageFileGuard::unwrap — the zip shipped one extra
// wrapper dir; html/ and asset/ are the package's own structure).
func unwrap(files map[string]string) map[string]string {
	var top string
	for relpath := range files {
		slash := strings.IndexByte(relpath, '/')
		if slash < 0 {
			return files // a top-level file: no unwrap
		}
		segment := relpath[:slash]
		if top != "" && top != segment {
			return files // multiple top segments: no unwrap
		}
		top = segment
	}
	if top == "" || top == "html" || top == "asset" {
		return files
	}
	out := make(map[string]string, len(files))
	for relpath, content := range files {
		out[relpath[len(top)+1:]] = content
	}
	return out
}

// isSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: non-empty, no
// NUL byte, no backslash, no leading/trailing '/', and no empty/./.. segment.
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
