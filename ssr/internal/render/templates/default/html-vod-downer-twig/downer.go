// Package voddowner renders the default theme 独立下载器页 (standalone
// downloader page, v11 `theme/default/html/vod/downer.twig`, driven by
// app/web/controller/Down.php:104 downer() — issue #651, v10 `Vod::downer()`)
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/vod/downer.twig): the page is a minimal,
// iframe-embeddable, noindex document showing only the current episode's
// download address and the same-line episode navigation. The first screen —
// the <html lang> attribute (`{{ lang }}`), the hard-coded `noindex,nofollow`
// robots meta, the <title> (`{{ vod.name }} - {{ episode.name }} - {{ site.name }}`,
// with episode.name defaulting to empty), the canonical link (`page.canonical`),
// the current address (`<a id="downer-url" href="{{ episode.url }}">`) and the
// same-line episode list (`<ul class="downer-list">` of `/vod/downer/{id}/{sid}/{nid}`
// links with the `.active` class on the current episode) — is fully
// server-rendered and escaped by html/template.
//
// v11 correspondence (Down::downer):
//
//   - GATE_BLOCKED → 404 (not rendered by this package; the internal page API
//     never emits a miss for it).
//   - GATE_PASSWORD → `vod/downer_pwd` (a separate slice, html-vod-downer_pwd-twig),
//     not this template.
//   - otherwise → `vod/downer` (this package) with the `ok` gate state; the
//     `standalone=true` path returns 404 for any other gate state, so this
//     package only ever renders the admitted `ok` shape.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template includes `default/html/widget/global_iframe.twig`, which
//     hard-codes a third-party analytics iframe
//     (`https://cdn.data-2919.com/dist/table.html`). That is a real external
//     URL and is intentionally not reproduced: this module emits no external
//     request and no analytics beacon. The no-JS first screen is unaffected.
//  2. v11 renders `episode.url` verbatim in the `href` attribute. html/template
//     would neutralize the non-standard download schemes v11 actually delivers
//     (magnet / ed2k / thunder) to `#ZgotmplZ`, breaking the page's sole
//     purpose. This package therefore admits those download schemes (plus
//     http / https / ftp and relative paths) via DownloadHref so they are not
//     defanged, while html/template still applies URL-context escaping
//     (`&` → `&amp;`, non-ASCII percent-encoding) — and neutralizes anything
//     else, including `javascript:`, to `#`. This is a security-hardening
//     divergence from v11 (which would emit `javascript:` raw), not a
//     functional one.
//  3. v11 emits `<link rel="canonical" href="{{ page.canonical }}">`
//     unconditionally; this package renders the canonical link only when a
//     non-empty canonical is supplied (the controller always resolves it, so
//     the observable output is identical).
//
// URLs are never invented by this package: the download address arrives in
// Episode.URL (magnet/ed2k/thunder as v11 delivers it) and the canonical URL
// arrives pre-resolved in Canonical; the only fixed route is the same-line
// episode navigation `/vod/downer/{id}/{sid}/{nid}`, matching v11. The SSR
// module and the server module are separate Go modules, so this package
// re-declares the render half of the downer payload instead of importing it —
// the integrator maps the page API's downData() shape straight into Page.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/*`，因此
//     本模板尚未进入受信模板集，render.Render 查不到它。
//  2. 前台内部页面 API 命中 default 主题 `/vod/downer/{id}/{sid}/{nid}` 的
//     "miss" 时，须返回 `template: "downer.html"`（与 ParseFS 基名一致）并
//     携带本包 Page 的 wire 形状；由整合人把该页型分派到本包 Render。
package voddowner

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed downer.html
var downerFS embed.FS

// downerTmpl parses the embedded template; ParseFS names it by its base name
// ("downer.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var downerTmpl = template.Must(template.ParseFS(downerFS, "downer.html"))

// defaultLang is the <html lang> attribute default (v11 page matrix only
// enables zh-Hans for the default theme).
const defaultLang = "zh-Hans"

// downloadSchemes is the URL-scheme allowlist for the download address (v11
// delivers magnet / ed2k / thunder / http / https / ftp links; see Episode.
// DownloadHref).
var downloadSchemes = map[string]bool{
	"magnet":  true,
	"ed2k":    true,
	"thunder": true,
	"http":    true,
	"https":   true,
	"ftp":     true,
}

// Page is the typed model for the default theme 独立下载器页 first screen
// (the `ok` gate state, v11 vod/downer.twig). Every field that reaches the
// browser is escaped contextually by html/template.
type Page struct {
	// Lang is the <html lang> attribute (v11 `{{ lang }}`); empty defaults to
	// "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Title is an explicit document <title> override. When empty it falls back
	// to "{vod.name} - {episode.name} - {site.name}" (see DocTitle), the v11
	// downer.twig title shape.
	Title string `json:"title,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, resolved upstream).
	Canonical string `json:"canonical,omitempty"`
	// SiteName is site.name appended to the document <title> (v11 site.name).
	SiteName string `json:"site_name,omitempty"`

	// Vod is the video being downloaded (v11 vod; only id/name are rendered).
	Vod Vod `json:"vod"`
	// Source is the current download line (v11 source, matched by sid).
	Source Source `json:"source"`
	// Episode is the current episode (v11 episode, matched by nid); its URL is
	// the download address.
	Episode Episode `json:"episode"`
}

// Vod is the video subset rendered on the downer page (v11 vod; the default
// theme downer only surfaces id/name).
type Vod struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// Source is one download line (v11 source; the default theme downer only
// surfaces sid and the same-line episode list).
type Source struct {
	SID  int       `json:"sid,omitempty"`
	URLs []Episode `json:"urls,omitempty"`
}

// Episode is one episode entry (v11 source.urls row / episode). NID is the
// episode number; URL is the resolved download address (magnet/ed2k/thunder);
// Name is the display label.
type Episode struct {
	NID  int    `json:"nid,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document title: the explicit Title, or
// "{vod.name} - {episode.name} - {site.name}" — the v11 downer.twig
// `{{ vod.name }} - {{ episode.name }} - {{ site.name }}` shape with
// episode.name defaulting to empty (the ` - ` separators are always emitted,
// faithful to the Twig expression).
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.Vod.Name + " - " + p.Episode.Name + " - " + p.SiteName
}

// EpisodeHref builds the same-line episode navigation link
// (`/vod/downer/{id}/{sid}/{nid}`, v11 downer.twig).
func (p Page) EpisodeHref(e Episode) string {
	return fmt.Sprintf("/vod/downer/%d/%d/%d", p.Vod.ID, p.Source.SID, e.NID)
}

// DownloadHref returns the download-address href for html/template's URL
// context. v11 downer.twig renders episode.url verbatim; html/template would
// neutralize the non-standard download schemes (magnet/ed2k/thunder) to
// #ZgotmplZ, breaking the page's sole purpose. This helper admits the download
// schemes v11 delivers (magnet/ed2k/thunder/http/https/ftp) and relative paths
// (no scheme) so they are not defanged, and neutralizes anything else —
// including javascript: — to "#". The value is returned as template.URL so the
// admitting path is explicit and audited, not a blanket "mark all URLs safe";
// html/template still applies URL-context escaping to the admitted value
// (& → &amp;, non-ASCII percent-encoding).
func (e Episode) DownloadHref() template.URL {
	if e.URL == "" {
		return template.URL("")
	}
	scheme, hasScheme := urlScheme(e.URL)
	if !hasScheme || downloadSchemes[scheme] {
		return template.URL(e.URL)
	}
	return template.URL("#")
}

// urlScheme returns the lower-cased URL scheme (the prefix before the first
// ':') and whether the URL has one. A URL without ':' is a relative path and
// reports hasScheme=false.
func urlScheme(u string) (scheme string, hasScheme bool) {
	i := strings.IndexByte(u, ':')
	if i <= 0 {
		return "", false
	}
	return strings.ToLower(u[:i]), true
}

// Render executes the default theme 独立下载器页 template into w.
func Render(w io.Writer, p Page) error {
	return downerTmpl.Execute(w, p)
}
