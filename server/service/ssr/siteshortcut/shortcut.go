// Package siteshortcut implements the D05 Windows InternetShortcut download
// slice (v11 app/common/service/tools/SiteShortcutService, route
// GET /api/site/shortcut — trace V10361).
//
// Download(name, url, host) reproduces the v11 behavior 1:1:
//
//   - assertName/assertUrl reject any byte in the ASCII control range
//     \x00-\x1F plus DEL \x7F (v11 `preg_match('/[\x00-\x1f\x7f]/')`, a
//     byte-level check without the /u modifier), mapping to 422
//     validation_failed — this closes both the header-injection
//     (name) and body-injection (url) surfaces;
//   - an empty name (PHP empty() semantics: "" and "0") falls back to the
//     site scope config (site.name / site.url), then to https://{host} when
//     site.url is empty, re-validating the resolved values;
//   - a URL that does not start with "http" gets "http://" prepended;
//   - the filename strips `"`, `/` and `\` from the name and falls back to
//     "download" when nothing remains;
//   - the result is the [InternetShortcut] text plus the RFC 6266
//     Content-Disposition header the HTTP adapter emits alongside
//     Content-Type: application/octet-stream.
//
// The package owns no HTTP, database or config dependency: the site scope
// config is supplied through a one-method SiteConfig boundary (wired by the
// integrator to the Go ConfigService), so the tests back it with a fake and
// the package stays free of real config reads.
package siteshortcut

import (
	"context"
	"errors"
	"strings"
)

// ErrValidationFailed mirrors v11 ErrorCode::ValidationFailed (422
// validation_failed) for a name or URL carrying control bytes.
var ErrValidationFailed = errors.New("siteshortcut: validation_failed")

// CodeValidationFailed is the v11 machine code an HTTP adapter maps to 422.
const CodeValidationFailed = "validation_failed"

// Code returns the v11 machine code for err, or "" when err is not one of
// this package's known errors.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}

// SiteConfig is the configuration boundary for the empty-name fallback,
// mirroring v11 ConfigService::get('site'): it returns the site scope
// `name` and `url` keys (05-ssr.md §B 配置侧). The integrator wires this to
// the Go ConfigService; tests back it with a fake.
type SiteConfig interface {
	Site(ctx context.Context) (name, url string, err error)
}

// Result carries the download payload the HTTP adapter streams out:
// Content is the .url body, Filename the sanitized name with the .url
// extension, and Disposition the already-built Content-Disposition header
// value (an attachment with a percent-encoded UTF-8 filename* parameter).
type Result struct {
	Content     string
	Filename    string
	Disposition string
}

// Service builds Windows InternetShortcut (.url) downloads.
type Service struct {
	config SiteConfig
}

// New returns a Service. config may be nil, which is treated exactly like an
// unset site scope (empty name/url): the URL then falls back to https://host
// and the filename to "download.url".
func New(config SiteConfig) *Service {
	return &Service{config: config}
}

// header/footer of the .url body (v11 SiteShortcutService::download). The
// only variable part is the URL line.
const (
	shortcutHeader = "[InternetShortcut]\r\nURL="
	shortcutFooter = "\r\nIDList=\r\nIconIndex=1\r\n[{000214A0-0000-0000-C000-000000000046}]\r\nProp3=19,2\r\n"
)

// dispositionPrefix is the fixed RFC 6266 prefix of the Content-Disposition
// header: an ASCII-safe fallback filename plus the UTF-8 parameter whose
// value is percent-encoded (PHP rawurlencode).
const dispositionPrefix = "attachment; filename=\"download.url\"; filename*=UTF-8''"

// Download renders the .url payload for (name, url, host), mirroring
// SiteShortcutService::download. host is the HTTP Host the caller resolved
// (used only when name is empty and site.url is unset); it is never otherwise
// interpreted. The only error is ErrValidationFailed; a site-config read
// failure is returned verbatim so the caller can map it, never silently
// degraded.
func (s *Service) Download(ctx context.Context, name, url, host string) (Result, error) {
	if err := assertName(name); err != nil {
		return Result{}, err
	}
	if err := assertURL(url); err != nil {
		return Result{}, err
	}

	if isEmptyName(name) {
		siteName, siteURL, err := s.site(ctx)
		if err != nil {
			return Result{}, err
		}
		name, url = siteName, siteURL
		if url == "" {
			url = "https://" + host
		}
		if err := assertName(name); err != nil {
			return Result{}, err
		}
		if err := assertURL(url); err != nil {
			return Result{}, err
		}
	}

	if !strings.HasPrefix(url, "http") {
		url = "http://" + url
	}

	name = cleanFilename(name)
	filename := name + ".url"
	if name == "" {
		filename = "download.url"
	}

	return Result{
		Content:     shortcutHeader + url + shortcutFooter,
		Filename:    filename,
		Disposition: dispositionPrefix + rawURLEncode(filename),
	}, nil
}

// site resolves the site scope config; a nil config is an unset site scope.
func (s *Service) site(ctx context.Context) (string, string, error) {
	if s.config == nil {
		return "", "", nil
	}
	return s.config.Site(ctx)
}

// assertName mirrors SiteShortcutService::assertName.
func assertName(name string) error {
	if hasControlByte(name) {
		return ErrValidationFailed
	}
	return nil
}

// assertURL mirrors SiteShortcutService::assertUrl.
func assertURL(url string) error {
	if hasControlByte(url) {
		return ErrValidationFailed
	}
	return nil
}

// isEmptyName mirrors PHP empty($name): both the empty string and the
// string "0" are empty, so either triggers the site-config fallback (v11
// `empty($name)`; the HTTP test runs both an empty name and the string 0).
func isEmptyName(name string) bool {
	return name == "" || name == "0"
}

// hasControlByte reports whether s contains any ASCII control byte (\x00-\x1F)
// or DEL (\x7F) — the exact byte-level equivalent of v11's
// `preg_match('/[\x00-\x1f\x7f]/', $s)` without the /u modifier.
func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if b := s[i]; b <= 0x1F || b == 0x7F {
			return true
		}
	}
	return false
}

// cleanFilename strips the double-quote, forward-slash and backslash bytes
// from the name (v11 str_replace with an empty replacement string).
func cleanFilename(name string) string {
	return strings.NewReplacer(`"`, "", `/`, "", `\`, "").Replace(name)
}

// rawURLEncode mirrors PHP rawurlencode: every byte except the RFC 3986
// unreserved set [A-Za-z0-9-_.~] is percent-encoded with uppercase hex,
// so UTF-8 bytes survive and the dot in "download.url" stays literal.
func rawURLEncode(s string) string {
	const upperhex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperhex[c>>4])
		b.WriteByte(upperhex[c&0x0F])
	}
	return b.String()
}
