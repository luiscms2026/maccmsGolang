// Package publishgroup renders the kanju (看剧) theme publish-group detail page
// (地址访问门闸域名组详情页, served at GET /site-publish/group/:id — v11
// Index::publishGroup → theme/kanju/html/index/publish_group.twig) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/kanju/html-index-publish_group-twig/*), so the internal page API
// must render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/kanju/html/index/publish_group.twig — a three-line
// template that extends kanju/html/_generic/list.twig and sets
// page_title = T.t('pt_home', lang) = "首页"): the group detail page — the
// document shell (<title> "{首页} - {site}", the SEO description/keywords from
// the base seo_meta.twig resolution falling back to the site config, canonical
// "/site-publish/group/{id}" + hreflang alternates), the k-page back bar, the
// k-page__title heading and the server-rendered empty state (暂无内容) — is
// fully server-rendered and readable without JavaScript. Unlike the default
// theme, the kanju publish group page is a placeholder: it does NOT render the
// group title, the group hint, the available-address list or the permanent
// address even though Index::publishGroup passes publish_group_title /
// publish_group_hint / publish_group_urls / publish_has_permanent /
// publish_permanent_text / publish_permanent_url / publish_back_href into the
// theme context (the kanju/lulu group templates ignore them and fall through
// to the generic list shell, which has no items for the group, hence the empty
// state). This is reproduced verbatim per B02 按 v11 现状复现 — the group
// resolution and 404 semantics themselves live in server/service/ssr/
// publishgate (Group/ParseGroups/FindGroup), and this package only renders the
// faithful kanju group shell; the un-rendered group data is a known v11 theme
// gap, listed here rather than silently "fixed".
//
// The model is self-contained (the SSR and server modules are separate Go
// modules): the integrator maps the server publishgate.GroupPage fields
// SiteName/DefaultLang/EnabledLangs/Lang/Canonical/Alternates straight into
// this Page (DefaultLang→Lang, which falls back to "zh-Hans"; Canonical is the
// group URL "/site-publish/group/{id}"; EnabledLangs is informational and not
// rendered). The group-specific fields (GroupTitle/GroupHint/GroupURLs/
// BackHref/HasPermanent/PermanentText/PermanentURL) are intentionally absent
// from the render model because the v11 kanju group stub never renders them.
// The page is served with no-store headers (server publishgate NoStoreHeaders)
// and is never written to PageCache; the HTML itself carries no robots meta
// because the kanju stub never overrides the base meta block (unlike the
// default theme's publish_group.twig, which sets noindex).
package publishgroup

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_home (zh-Hans) "首页", the page_title the
	// kanju publish group stub sets.
	defaultPageTitle = "首页"
	// defaultEmptyText is v11 _generic/list.twig empty_text default.
	defaultEmptyText = "暂无内容"
	// defaultBackHref is the k-page back bar link target (v11 list.twig
	// k-page__back href, always "/").
	defaultBackHref = "/"

	// GroupHrefPrefix mirrors server/service/ssr/publishgate GroupHrefPrefix:
	// the group detail link prefix. It is documented here for the integrator;
	// the canonical URL itself is supplied by the caller through Page.Canonical.
	GroupHrefPrefix = "/site-publish/group/"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Page is the typed model for the kanju theme publish-group detail page. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates) are produced by the internal page API before rendering (the SSR
// process never talks to business storage). PageTitle and EmptyText default to
// the v11 zh-Hans values on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// list.twig title block "{page_title} - {site.name}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, the group URL
	// "/site-publish/group/{id}" for the group page).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 kanju group page renders
	// none (its stub never overrides the base meta block), so this is normally
	// empty; it is carried for wire parity with the sibling kanju slices and
	// rendered only when non-empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates; the group
	// page lists only the default language with the group URL).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the k-page bar title and <h1> text (v11 page_title =
	// T.t('pt_home', lang) = "首页" in zh-Hans); empty defaults to "首页".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 _generic/list.twig empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the optional server-side error state. When non-empty the
	// heading + empty state are replaced by a single escaped error notice, so
	// the integrator can render a friendly first screen for a failed group
	// render instead of a bare HTTP error. The v11 kanju group page has no
	// error branch (a malformed/unknown group id is a 404 before rendering),
	// so this is a render-half convenience carried for parity with the sibling
	// slices.
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "首页" (v11 pt_home).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "首页" when empty).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无内容".
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// Render executes the kanju publish-group template into w. Defaults are applied
// to a local copy (language, page title and empty text) so the embedded
// template can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	return indexTmpl.Execute(w, p)
}
