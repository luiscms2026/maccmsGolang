// Package pwa implements the PWA 三件套 service slice (D05):
// PwaService.Manifest / ServiceWorker / OfflineHtml, the three v11 routes
// `GET /pwa/manifest.json`, `GET /pwa/sw.js` and `GET /pwa/offline`
// (05-ssr.md A4, trace V25098/V25169/V25208).
//
// It mirrors v11's app/common/service/pwa/PwaService +
// app/web/controller/Pwa (issue #57):
//
//   - the three addresses carry no `:lang` prefix variant and never go
//     through PageCacheGate — the content does not depend on login state or
//     content updates, so browser caching is enough (controller doc);
//   - manifest and offline carry `Cache-Control: public, max-age=3600`; the
//     service worker carries `no-cache` + `Service-Worker-Allowed: /` +
//     `X-Content-Type-Options: nosniff`;
//   - every body is served with `ETag = "sha1(body)"` (a quoted lowercase hex
//     digest) and honours `If-None-Match` with weak comparison (`W/"..."` or
//     `*`) returning 304 (Pwa::cached / ifNoneMatchHits, RFC 9110 §8.8.3.2);
//   - the manifest JSON is emitted with the same escaping PHP's
//     JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES produces (no HTML
//     escaping, raw UTF-8);
//   - the offline shell is a minimal inline-styled page (no external script,
//     no analytics, no SW registration) whose texts and `<html lang>` are
//     resolved from `?lang=` against the allowed-language list.
//
// The package is free of any database, cache, config-store or HTTP
// dependency: the site name and the maskable-icon existence come through two
// small boundaries, and the lang scope is a plain value. The production
// adapters (ConfigService/SiteResolver/lang config), the HTTP handler and the
// route registration (the "no :lang variant" / "no page cache" wiring) are
// the integrator's job, not this package's.
package pwa

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// v11 PwaService constants (issue #57; there is no PWA admin config, the
// constants are fixed).
const (
	ThemeColor      = "#40cc92"
	BackgroundColor = "#ffffff"
	FallbackName    = "maccms"
	IconDir         = "/theme/default/images/pwa/"
	RootDir         = "/"
)

// DefaultLang is v11 config/lang.php `default_lang`'s fallback (env
// lang.default, default "zh-Hans") — the last-resort language resolveLang
// returns when the site default is absent or disallowed.
const DefaultLang = "zh-Hans"

// Cache-Control values for the three endpoints (v11 Pwa controller).
const (
	// CachePublicHour is the manifest/offline Cache-Control (public, 1h).
	CachePublicHour = "public, max-age=3600"
	// CacheNoCache is the service worker Cache-Control (revalidate always).
	CacheNoCache = "no-cache"
	// ServiceWorkerAllowed is the fixed Service-Worker-Allowed header value.
	ServiceWorkerAllowed = "/"
)

// Content-Type values for the three endpoints (v11 Pwa controller).
const (
	ContentTypeManifest = "application/manifest+json; charset=utf-8"
	ContentTypeSW       = "application/javascript; charset=utf-8"
	ContentTypeOffline  = "text/html; charset=utf-8"
)

// Langs is the lang scope resolveLang needs (v11 config/lang.php +
// ConfigService lang scope).
type Langs struct {
	// Allowed is lang.allow_lang_list (the nine language tags). A requested
	// lang not in this list falls back to the site default.
	Allowed []string
	// Default is the site default language (ConfigService lang.default).
	Default string
	// DefaultLang is lang.default_lang (the framework fallback). Empty means
	// DefaultLang ("zh-Hans").
	DefaultLang string
}

// SiteNameProvider resolves the effective site name for a site ID. A nil
// siteID means the default site (v11's config-level site.name). The returned
// name is expected to be trimmed; "" means "no name" and the service applies
// the final maccms fallback. The production adapter owns v11's
// specific-site → global-site.name chain.
type SiteNameProvider interface {
	SiteName(ctx context.Context, siteID *int64) (string, error)
}

// MaskableIconProvider reports whether the theme's 512px maskable icon file
// exists (v11 PwaService: is_file(public . ICON_DIR . icon-512-maskable.png)).
// nil means "absent" — the manifest then carries only the two `any` icons.
type MaskableIconProvider interface {
	MaskableIconExists(ctx context.Context) (bool, error)
}

// Service implements PwaService.
type Service struct {
	sites    SiteNameProvider
	langs    Langs
	maskable MaskableIconProvider
}

// New returns a Service. sites and maskable may be nil and behave as their
// safe empty defaults (no site name → maccms; no maskable icon → two icons);
// langs.DefaultLang of "" resolves to DefaultLang at first use.
func New(sites SiteNameProvider, langs Langs, maskable MaskableIconProvider) *Service {
	return &Service{sites: sites, langs: langs, maskable: maskable}
}

// icon is one manifest icon entry (v11 manifest() icons[]).
type icon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

// manifest is the `GET /pwa/manifest.json` payload. Field order mirrors v11
// manifest()'s array order, so json.Marshal reproduces the same key order.
type manifest struct {
	Name            string `json:"name"`
	ShortName       string `json:"short_name"`
	ID              string `json:"id"`
	Scope           string `json:"scope"`
	StartURL        string `json:"start_url"`
	Display         string `json:"display"`
	HandleLinks     string `json:"handle_links"`
	CaptureLinks    string `json:"capture_links"`
	ThemeColor      string `json:"theme_color"`
	BackgroundColor string `json:"background_color"`
	Icons           []icon `json:"icons"`
}

// Manifest returns the manifest JSON body and its ETag. siteID is the site
// resolved by the upstream DomainResolver (nil for the default site); dir is
// the install directory (`/` or `/a/`), "" meaning `/`.
func (s *Service) Manifest(ctx context.Context, siteID *int64, dir string) ([]byte, string, error) {
	dir = normalizeDir(dir)

	name, err := s.siteName(ctx, siteID)
	if err != nil {
		return nil, "", err
	}
	maskable, err := s.maskableExists(ctx)
	if err != nil {
		return nil, "", err
	}

	iconDir := prefixPath(IconDir, dir)
	icons := []icon{
		{Src: iconDir + "icon-192.png", Sizes: "192x192", Type: "image/png", Purpose: "any"},
		{Src: iconDir + "icon-512.png", Sizes: "512x512", Type: "image/png", Purpose: "any"},
	}
	if maskable {
		icons = append(icons, icon{Src: iconDir + "icon-512-maskable.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"})
	}

	m := manifest{
		Name:            name,
		ShortName:       shortName(name),
		ID:              dir,
		Scope:           dir,
		StartURL:        dir + "?utm_source=pwa",
		Display:         "standalone",
		HandleLinks:     "not-preferred",
		CaptureLinks:    "none",
		ThemeColor:      ThemeColor,
		BackgroundColor: BackgroundColor,
		Icons:           icons,
	}

	// json.Encoder with SetEscapeHTML(false) reproduces PHP's
	// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES (no HTML escaping, no
	// slash escaping, raw UTF-8).
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&m); err != nil {
		return nil, "", err
	}
	// Encode appends a trailing "\n"; v11 json_encode does not.
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))

	return body, ETag(body), nil
}

// ServiceWorker returns the service worker script body and its ETag. dir is
// the install directory (`/` or `/a/`), "" meaning `/`. The script is the
// fixed v11 template with the `__CACHE_VERSION__` placeholder replaced by the
// first 12 hex chars of sha1(template) and `__MAC_PATH__` replaced by dir; the
// ETag is computed from the final content, exactly like the other two bodies.
func (s *Service) ServiceWorker(dir string) ([]byte, string, error) {
	dir = normalizeDir(dir)
	version := sha1Hex(serviceWorkerSource)[:12]
	content := strings.NewReplacer(
		versionPlaceholder, version,
		pathPlaceholder, dir,
	).Replace(serviceWorkerSource)

	return []byte(content), ETag([]byte(content)), nil
}

// OfflineHtml returns the offline shell HTML body and its ETag. requestedLang
// is the raw `?lang=` query value ("" when absent); the effective language is
// resolved by ResolveLang and the matching inline-styled shell (with the four
// translated texts) is rendered. No install-dir prefix is applied to the
// internal `/` home link or the icon path, mirroring v11 offlineHtml().
func (s *Service) OfflineHtml(requestedLang string) ([]byte, string, error) {
	lang := s.ResolveLang(requestedLang)
	texts := offlineTextsFor(lang)

	body := offlineHTML(lang, texts)
	return []byte(body), ETag([]byte(body)), nil
}

// ResolveLang resolves the offline shell language (v11 PwaService::resolveLang):
// `?lang=` is honoured only when it is in the allowed list; otherwise the site
// default (when allowed) is used, and finally lang.default_lang (DefaultLang).
func (s *Service) ResolveLang(requested string) string {
	if requested != "" && contains(s.langs.Allowed, requested) {
		return requested
	}
	if s.langs.Default != "" && contains(s.langs.Allowed, s.langs.Default) {
		return s.langs.Default
	}
	if s.langs.DefaultLang != "" {
		return s.langs.DefaultLang
	}
	return DefaultLang
}

// siteName resolves the effective site name with the final maccms fallback.
func (s *Service) siteName(ctx context.Context, siteID *int64) (string, error) {
	name := ""
	if s.sites != nil {
		n, err := s.sites.SiteName(ctx, siteID)
		if err != nil {
			return "", err
		}
		name = strings.TrimSpace(n)
	}
	if name == "" {
		return FallbackName, nil
	}
	return name, nil
}

func (s *Service) maskableExists(ctx context.Context) (bool, error) {
	if s.maskable == nil {
		return false, nil
	}
	return s.maskable.MaskableIconExists(ctx)
}

// normalizeDir treats an empty install directory as the root "/".
func normalizeDir(dir string) string {
	if dir == "" {
		return RootDir
	}
	return dir
}

// shortName returns the first 12 characters (runes) of name, v11
// mb_substr($name, 0, 12).
func shortName(name string) string {
	r := []rune(name)
	if len(r) > 12 {
		r = r[:12]
	}
	return string(r)
}

// prefixPath mirrors v11 InstallDir::prefix(): it prepends the install
// directory to a single-slash-leading app-relative path, leaving root,
// already-prefixed, protocol-relative and non-slash-leading paths untouched.
func prefixPath(path, dir string) string {
	if dir == RootDir || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return path
	}
	head := strings.TrimRight(dir, "/")
	if path == head || strings.HasPrefix(path, dir) ||
		strings.HasPrefix(path, head+"?") || strings.HasPrefix(path, head+"#") {
		return path
	}
	return dir + strings.TrimLeft(path, "/")
}

// contains reports whether list contains s (v11 in_array(..., true)).
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
