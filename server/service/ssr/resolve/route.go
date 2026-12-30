package resolve

import (
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
)

// Route kinds recognized by the minimal internal link. Home is the only kind
// that renders the synthetic page on empty data; every other kind is a detail
// route whose id must come from business content.
const (
	RouteHome = "home"
)

// detailKinds is the subset of v11 core routes (05-ssr.md E) this slice can
// match by kind/id shape. It deliberately does not enumerate the full 12-page
// url_rule table — that is the UrlRuleService slice's job. A kind absent from
// this set is simply an unknown route -> 404.
var detailKinds = map[string]bool{
	"vod":     true,
	"art":     true,
	"type":    true,
	"topic":   true,
	"actor":   true,
	"role":    true,
	"manga":   true,
	"live":    true,
	"plot":    true,
	"website": true,
	"play":    true,
	"down":    true,
}

// langTags is the nine language tags v11 recognizes in a /:lang prefix
// (05-ssr.md A6). Only enabled ones route; the rest fall through to 404.
var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

// defaultLang is the factory single-language default (zh-Hans enabled only).
const defaultLang = "zh-Hans"

// Route is a parsed, language-stripped page route.
type Route struct {
	Standalone bool
	Historical bool
	Kind       string // RouteHome or a detail kind from detailKinds
	ID         string // the detail id segment (empty for home)
	Lang       string
	SID, NID   int
}

// isPageMethod reports whether the resolve endpoint should serve the method.
// Pages are fetched with GET/HEAD; anything else is an API mutation and is
// rejected 405 before any site or content work.
func isPageMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead
}

// normalizeHost normalizes the raw request Host exactly once, reusing the
// DomainNormalizer slice (domains.Normalize). An illegal or empty Host maps to
// "" — the v11 fallback "no main domain configured" — rather than an error, so
// a poisoned Host can never turn into a rejection by itself.
func normalizeHost(raw string) string {
	normalized, ok := domains.Normalize(raw)
	if !ok {
		return ""
	}
	return normalized
}

// splitLang splits a leading language prefix from path. It returns the language
// tag, the remaining path (always beginning with "/"), and whether a prefix was
// present. "/" and "" yield ("", "/", false); "/zh-Hans" and "/zh-Hans/vod/42"
// yield a zh-Hans prefix; "/vod/42" has no prefix. A segment is only treated as
// a language when it is one of the nine known tags, so a content id named like
// a language cannot be mistaken for one.
func splitLang(path string) (lang, rest string, hasPrefix bool) {
	if path == "" {
		return "", "/", false
	}
	if path == "/" {
		return "", "/", false
	}
	trimmed := strings.TrimPrefix(path, "/")
	first := trimmed
	if i := strings.IndexByte(trimmed, '/'); i >= 0 {
		first = trimmed[:i]
	}
	if !langTags[first] {
		return "", path, false
	}
	rest = trimmed[len(first):]
	if rest == "" {
		rest = "/"
	}
	return first, rest, true
}

// Language is the shared layout policy, separate from per-object alternates.
type Language struct {
	Lang    string   `json:"lang"`
	Default string   `json:"default"`
	Enabled []string `json:"enabled"`
	Theme   string   `json:"theme"`
	Routed  bool     `json:"routed"`
}

func languageFor(site *Site, lang string) *Language {
	if site == nil {
		site = &Site{}
	}
	def := site.DefaultLang
	if !langTags[def] {
		def = defaultLang
	}
	if lang == "" {
		lang = def
	}
	return &Language{Lang: lang, Default: def, Enabled: enabledLangs(site), Theme: site.Template, Routed: true}
}

// enabledLangs returns the enabled languages for a site, defaulting to the
// single factory language zh-Hans for an unconfigured site (empty database).
func enabledLangs(site *Site) []string {
	if site != nil && len(site.Langs) > 0 {
		return site.Langs
	}
	if site != nil && langTags[site.DefaultLang] {
		return []string{site.DefaultLang}
	}
	return []string{defaultLang}
}

// langEnabled reports whether lang is among the site's enabled languages.
func langEnabled(site *Site, lang string) bool {
	for _, l := range enabledLangs(site) {
		if l == lang {
			return true
		}
	}
	return false
}

// singleSegmentListRoutes are the one-segment list routes (no id). They map to
// a Route with an empty ID so the content resolver dispatches them to their
// list service (e.g. /actor -> Route{Kind:"actor", ID:""}).
var singleSegmentListRoutes = map[string]bool{
	"actor": true,
}

// matchRoute parses a language-stripped path into a Route. It returns the
// route, an optional canonical redirect target, and ok. ok=false means the
// path does not match any known route (-> 404).
//
// Shapes matched:
//
//	""  "/"                -> home
//	"/{kind}"               -> single-segment list (actor)
//	"/{kind}/{id}"         -> detail (bare, redirects to /{kind}/{id}.html)
//	"/{kind}/{id}.html"    -> detail (canonical, no redirect)
//
// The bare-detail redirect is the factory url_rule default ({kind}/{id}.html);
// the full 12-page-type url_rule and alias history are the UrlRuleService
// slice, not this minimal link.
func matchRoute(path string) (Route, string, bool) {
	if path == "" || path == "/" {
		return Route{Kind: RouteHome}, "", true
	}
	if !strings.HasPrefix(path, "/") {
		return Route{}, "", false
	}
	// A trailing slash is valid only on the bare root; any other path with a
	// trailing slash is a different (unknown) route, so /vod/42/ must not be
	// conflated with /vod/42.
	if strings.HasSuffix(path, "/") {
		return Route{}, "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) == 1 {
		if singleSegmentListRoutes[parts[0]] {
			return Route{Kind: parts[0], ID: ""}, "", true
		}
		return Route{}, "", false
	}
	if len(parts) != 2 {
		return Route{}, "", false
	}
	kind, idPart := parts[0], parts[1]
	if !detailKinds[kind] {
		return Route{}, "", false
	}
	id, bare := stripHTMLExt(idPart)
	if id == "" {
		return Route{}, "", false
	}
	r := Route{Kind: kind, ID: id}
	if bare {
		// v11 gives actor (and role/topic/website/live) an explicit `:id` route
		// that serves the bare numeric path with 200 (the canonical stays the
		// url_rule .html form); only the legacy detail kinds keep the 301
		// redirect to canonical.
		if kind == "actor" {
			return r, "", true
		}
		return r, "/" + kind + "/" + id + ".html", true
	}
	return r, "", true
}

// stripHTMLExt removes a trailing ".html" suffix and reports whether the input
// was bare (no suffix). "42.html" -> ("42", false); "42" -> ("42", true).
func stripHTMLExt(s string) (id string, bare bool) {
	if strings.HasSuffix(s, ".html") {
		return strings.TrimSuffix(s, ".html"), false
	}
	return s, true
}
