// Package publishgate renders the default theme 站点发布门闸 (site publish gate)
// pages — GET /site-publish/enter (the gate first screen) and
// GET /site-publish/group/:id (the domain-group detail page) — as server-side,
// JavaScript-free first screens.
//
// This package is a self-contained feature slice: it owns the typed page
// models, the embedded html/template set and the two render entrypoints. It is
// not wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render these two pages
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/index/publish_gate.twig +
// publish_group.twig, driven by app/web/controller/Index.php enter/publishGroup
// and app/common/util/PublishGate.php): the first screen — document shell,
// <title> (site.name for the gate; group title - site.name for the group),
// the noindex robots meta, canonical + hreflang alternates, the gate heading
// ("本站已启用地址访问门闸…"), the permanent-address link, the domain-group
// card grid (or the legacy name|url tag list) and the "进入本站" link — is
// fully server-rendered and readable without JavaScript. The v11 base layout's
// scripts, stylesheets, theme switching and lazy-loading are progressive
// enhancement and are intentionally absent here.
//
// The models re-declare the render half of server/service/ssr/publishgate
// (S60510 复用 publishgate.Service 的 GatePage/GroupPage 语义): field names,
// types and meanings mirror server publishgate.GatePage / GroupPage
// (Enter → GatePage, PublishGroup → GroupPage). Because the SSR module and the
// server module are separate Go modules, this package re-declares the model
// instead of importing it; the integrator maps server publishgate.GatePage /
// GroupPage straight into these structs.
//
// 门闸链接经 SanitizeURL：every gate link the page renders — the permanent
// address, each domain-group card href, each legacy link URL and each group
// address URL — passes through SanitizeURL (the exact v11 PublishGate::
// sanitizeUrl rule: http(s) absolute or site-relative "/" / "." only; javascript:,
// data:, protocol-relative "//host" and "/\host" are rejected). A URL that
// sanitizes to empty is dropped, so a configured value can never emit a
// javascript: or data: href. EnterHref and BackHref are internal route
// constants (never user data) and are rendered directly with a constant
// fallback. Canonical/alternate hrefs are metadata rendered with html/template
// contextual escaping like the sibling slices.
package publishgate

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

// EnterHref and GroupHrefPrefix mirror the server publishgate constants
// (server/service/ssr/publishgate/gate.go): the gate "进入本站" link target and
// the group detail link prefix.
const (
	EnterHref       = "/site-publish/enter"
	GroupHrefPrefix = "/site-publish/group/"
)

// backHomeHref is the default back-home link the group page uses when the
// integrator leaves BackHref empty (v11 publish_back_href = "/").
const backHomeHref = "/"

//go:embed publish_gate.html publish_group.html
var templatesFS embed.FS

var templates = template.Must(template.New("publish_gate.html").Funcs(template.FuncMap{
	"sanitizeURL": SanitizeURL,
}).ParseFS(templatesFS, "publish_gate.html", "publish_group.html"))

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// GateGroup is one group entry rendered on the gate page card grid
// (server publishgate.GateGroup: id, title, href).
type GateGroup struct {
	// ID is the group id (validated [a-z0-9_-]{1,32} on the server).
	ID string `json:"id"`
	// Title is the group display name (1..80 UTF-8 chars on the server).
	Title string `json:"title"`
	// Href is the group detail link (GroupHrefPrefix + ID).
	Href string `json:"href"`
}

// Link is one legacy publish link (server publishgate.Link: display text +
// sanitized URL, the site.publish_links "name|url" fallback).
type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// GatePage is the typed model for the default theme publish gate first screen
// (server publishgate.GatePage, served for GET /site-publish/enter). Every
// field that reaches the browser is escaped contextually by html/template;
// every gate link is additionally sanitized with SanitizeURL.
type GatePage struct {
	// SiteName is site.name (v11 site.name): the document <title> and the
	// detail-head title.
	SiteName string `json:"site_name,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// EnabledLangs is the enabled language set (informational; the page is
	// served without a :lang variant).
	EnabledLangs []string `json:"enabled_langs,omitempty"`
	// Lang is the active document language; empty falls back to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, "/" for the gate).
	Canonical string `json:"canonical,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// EnterHref is the "进入本站" link target; empty falls back to EnterHref.
	EnterHref string `json:"enter_href,omitempty"`
	// HasPermanent / PermanentText / PermanentURL are the permanent-address
	// display fields (v11 publish_has_permanent / publish_permanent_text /
	// publish_permanent_url).
	HasPermanent  bool   `json:"has_permanent,omitempty"`
	PermanentText string `json:"permanent_text,omitempty"`
	PermanentURL  string `json:"permanent_url,omitempty"`
	// HasGroups selects the domain-group card grid over the legacy links.
	HasGroups bool `json:"has_groups,omitempty"`
	// Groups is the domain-group card grid (v11 publish_groups).
	Groups []GateGroup `json:"groups,omitempty"`
	// Links is the legacy publish link list (v11 publish_links, the
	// HasGroups=false fallback).
	Links []Link `json:"links,omitempty"`
}

// EnterURL returns the "进入本站" link target, falling back to the constant
// EnterHref so a zero-valued model still renders a working enter link.
func (p GatePage) EnterURL() string {
	if p.EnterHref == "" {
		return EnterHref
	}
	return p.EnterHref
}

// GroupPage is the typed model for the default theme publish group detail page
// (server publishgate.GroupPage, served for GET /site-publish/group/:id). Every
// field that reaches the browser is escaped contextually by html/template;
// every gate link is additionally sanitized with SanitizeURL.
type GroupPage struct {
	SiteName     string      `json:"site_name,omitempty"`
	DefaultLang  string      `json:"default_lang,omitempty"`
	EnabledLangs []string    `json:"enabled_langs,omitempty"`
	Lang         string      `json:"lang,omitempty"`
	Canonical    string      `json:"canonical,omitempty"`
	Alternates   []Alternate `json:"alternates,omitempty"`
	// BackHref is the breadcrumb/back-home link target; empty falls back to "/".
	BackHref string `json:"back_href,omitempty"`
	// GroupTitle is the group display name (v11 publish_group_title).
	GroupTitle string `json:"group_title,omitempty"`
	// GroupHint is the optional group hint text (v11 publish_group_hint).
	GroupHint string `json:"group_hint,omitempty"`
	// GroupURLs is the group's available addresses (v11 publish_group_urls,
	// already sanitized by the server, re-sanitized here).
	GroupURLs []string `json:"group_urls,omitempty"`
	// HasPermanent / PermanentText / PermanentURL are the permanent-address
	// display fields (v11 publish_has_permanent / publish_permanent_text /
	// publish_permanent_url).
	HasPermanent  bool   `json:"has_permanent,omitempty"`
	PermanentText string `json:"permanent_text,omitempty"`
	PermanentURL  string `json:"permanent_url,omitempty"`
}

// BackURL returns the back-home link target, falling back to "/" so a
// zero-valued model still renders a working back link.
func (p GroupPage) BackURL() string {
	if p.BackHref == "" {
		return backHomeHref
	}
	return p.BackHref
}

// SanitizeURL mirrors v11 PublishGate::sanitizeUrl (server publishgate.
// SanitizeURL): it allows http(s) absolute URLs and site-relative paths
// starting with "/" or ".", rejects javascript:/data: schemes, and — unlike
// v10 — also rejects the protocol-relative "//host" and "/\host" prefixes so a
// configured URL can never escape the site. An empty result means the URL must
// be dropped by the caller.
func SanitizeURL(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return ""
	}

	lower := asciiLower(url)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return ""
	}

	if isSchemeURL(url) {
		return url
	}

	switch url[0] {
	case '.':
		return url
	case '/':
		if len(url) > 1 && (url[1] == '/' || url[1] == '\\') {
			return ""
		}
		return url
	default:
		return ""
	}
}

// isSchemeURL reports whether url starts with http:// or https:// (ASCII
// case-insensitive), mirroring v11 preg_match('#^https?://#i').
func isSchemeURL(url string) bool {
	if len(url) < 7 {
		return false
	}
	lower := asciiLower(url)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// asciiLower lowercases only A-Z, mirroring PHP strtolower on a byte string.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// RenderGate executes the publish gate page template into w.
func RenderGate(w io.Writer, p GatePage) error {
	return templates.ExecuteTemplate(w, "publish_gate.html", p)
}

// RenderGroup executes the publish group page template into w.
func RenderGroup(w io.Writer, p GroupPage) error {
	return templates.ExecuteTemplate(w, "publish_group.html", p)
}
