// Package userdowns renders the lulu (噜噜视频) theme download-history page
// (v11 GET /user/downs → UserRecords::downs(),
// theme/lulu/html/user/downs.twig) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/downs.twig — a five-line template that
// extends lulu/html/_generic/member.twig, sets
// page_title = T.t('member_downs', lang) = "下载记录" and
// empty_text = T.t('downs_empty', lang) = "还没有下载记录", and sets
// tab_active = 'history'): the first screen — the document shell
// (<title> "{下载记录} - {site}", the site-level SEO description), the k-page
// shell (header bar with the page title, no back link) and the server-rendered
// empty rail — is fully server-rendered and readable without JavaScript.
//
// v11 fidelity notes (B02 按 v11 现状复现):
//
//   - The lulu downs.twig does NOT render the download-record list.
//     UserRecords::downs() resolves the user's type=5 下载历史 rows and injects
//     `records` (items/total/page/per_page), `list` (v10 ulog rows with a
//     `data` sub-slice), `param` (mid/page/limit) and `__PAGING__` into the
//     theme context, but _generic/member.twig reads only `items` / `body_html`
//     / `empty_text` — none of which the downs controller sets (it never
//     produces `items`, only `list`). The page therefore always falls through
//     to the member shell's empty rail, rendered with the downs_empty copy
//     "还没有下载记录". This is reproduced verbatim rather than "fixed": the
//     default theme's downs.twig renders the records shell (data-mac-user-ulog,
//     records JSON and a pager, driven by user-records-api.js), but the lulu
//     theme does not. The controller's own doc records 下载历史目前只有影片
//     一种来源 (download history currently has only one source: vod).
//   - Unlike _generic/list.twig (used by the sibling lulu gate slices), the
//     member shell's header bar renders no `k-page__back` link and no
//     `k-page__title` <h1>; it is a bare bar with the page title only.
//   - downs.twig sets tab_active = 'history' (the bottom-tabbar nav channel in
//     the base layout). This slice renders the minimal document shell without
//     the base layout's topnav/side-rail/bottom-tabbar chrome, so the
//     tab_active value has no rendered output here — it is the integrator's
//     theme-shell concern, not this render slice.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical"> or hreflang
//     alternates. v11 MemberPageController.baseEnvelope() omits page.canonical
//     and page.alternates for every member page
//     (app/web/controller/MemberPageController.php:39), so this model has no
//     Canonical/Alternates field and the template structurally cannot render
//     one. Acceptance G08: member pages render with no page.canonical.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate (opt-in),
//     so the pages are per-user and structurally uncacheable. This package
//     performs no cache read/write either; render is stateless. The integrator
//     must serve the page with no-store headers.
//
// The /user/downs route is login-gated (会员态/私有, page-matrix.tsv): v11
// MemberPageGuard 302-redirects guests to /user/login before this render runs
// (downs, unlike favs/plays, has no guest branch — issue #1300 lists only
// buy/plays/upgrade/checkin as guest-open). That guard and the route
// registration are the integrator's concern, not this render slice.
//
// v11 route: GET /user/downs → UserRecords/downs
// (app/web/route/route.php:251, app/web/controller/UserRecords.php:59,
// docs/reference/raw/routes.tsv:974, page-matrix.tsv「lulu /user/downs」).
package userdowns

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n member_downs (zh-Hans) "下载记录", the
	// page_title the lulu downs template sets.
	defaultPageTitle = "下载记录"
	// defaultEmptyText is v11 i18n downs_empty (zh-Hans) "还没有下载记录", the
	// empty_text the lulu downs template sets.
	defaultEmptyText = "还没有下载记录"
)

//go:embed downs.html
var downsFS embed.FS

// downsTmpl parses the embedded template; ParseFS names it by its base name
// ("downs.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/lulu/html-user-downs-twig/*.
var downsTmpl = template.Must(template.ParseFS(downsFS, "downs.html"))

// Page is the typed model for the lulu theme download-history first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description) are produced by the internal page
// API before rendering (the SSR process never talks to business storage).
// PageTitle and EmptyText default to the v11 zh-Hans values on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block:
	// "{_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback); rendered only when non-empty.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// PageTitle is the k-page bar title (v11 page_title =
	// T.t('member_downs', lang) = "下载记录" in zh-Hans); empty defaults to
	// "下载记录".
	PageTitle string `json:"page_title,omitempty"`
	// EmptyText overrides the empty-rail placeholder; empty defaults to
	// "还没有下载记录" (v11 empty_text = T.t('downs_empty', lang)).
	EmptyText string `json:"empty_text,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "下载记录" (v11 member_downs).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "下载记录" when empty).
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

// EmptyTextOr returns the empty-rail placeholder, defaulting to
// "还没有下载记录" (v11 downs_empty).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// Render executes the lulu theme download-history template into w. Defaults are
// applied to a local copy (language and page title) so the embedded template
// can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return downsTmpl.Execute(w, p)
}
