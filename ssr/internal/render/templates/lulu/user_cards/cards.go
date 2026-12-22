// Package user_cards renders the lulu (噜噜视频) theme member-cards page
// (v11 GET /user/cards → UserCards::cards(),
// theme/lulu/html/user/cards.twig) as a server-side, JavaScript-free first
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
// Faithful to v11 (theme/lulu/html/user/cards.twig — a three-line template
// that extends lulu/html/_generic/member.twig and sets
// page_title = T.t('pt_cards', lang) = "卡券" in zh-Hans): the first screen —
// the document shell (<title> "{卡券} - {site}", the site-level SEO
// description), the k-page shell (header bar with the page title, no back
// link) and the server-rendered empty rail — is fully server-rendered and
// readable without JavaScript.
//
// v11 fidelity notes (B02 按 v11 现状复现):
//
//   - The lulu cards.twig does NOT render the card list or a redeem form.
//     UserCards::cards() injects a `cards` payload (items/total/page/per_page
//     from CardService::listOwn()) into the theme context, but
//     theme/lulu/html/user/cards.twig ignores it entirely and falls through to
//     _generic/member.twig's empty rail — member.twig reads the top-level
//     `items` / `body_html` context keys, neither of which the controller sets
//     for this page, so it renders `k-rail-empty` = "这里会显示你的" ~ 卡券.
//     This is reproduced verbatim rather than "fixed" (the default theme's
//     cards.twig has the full card-no/status/money/points list, the redeem
//     form and the pager, but the lulu theme does not).
//   - Unlike _generic/list.twig (used by the sibling lulu gate slices), the
//     member shell's header bar renders no `k-page__back` link and no
//     `k-page__title` <h1>; it is a bare bar with the page title only.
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
// The /user/cards route is login-gated (会员态/私有, page-matrix.tsv): v11
// MemberPageGuard 302-redirects guests to /user/login before this render runs.
// That guard and the route registration are the integrator's concern, not this
// render slice.
//
// v11 route: GET /user/cards → UserCards/cards
// (app/web/route/route.php:310, app/web/controller/UserCards.php:36,
// docs/reference/raw/routes.tsv:1014, page-matrix.tsv「lulu /user/cards」).
package user_cards

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_cards (zh-Hans) "卡券", the page_title
	// the lulu cards template sets.
	defaultPageTitle = "卡券"
	// emptyTextPrefix is v11 _generic/member.twig's empty_text default prefix
	// ("这里会显示你的" ~ _title).
	emptyTextPrefix = "这里会显示你的"
)

//go:embed cards.html
var cardsFS embed.FS

// cardsTmpl parses the embedded template; ParseFS names it by its base name
// ("cards.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/lulu/html-user-cards-twig/*.
var cardsTmpl = template.Must(template.ParseFS(cardsFS, "cards.html"))

// Page is the typed model for the lulu theme member-cards first screen.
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
	// PageTitle is the k-page bar title (v11 page_title = T.t('pt_cards', lang)
	// = "卡券" in zh-Hans); empty defaults to "卡券".
	PageTitle string `json:"page_title,omitempty"`
	// EmptyText overrides the empty-rail placeholder; empty defaults to
	// "这里会显示你的" + PageTitle (v11 _generic/member.twig empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "卡券" (v11 pt_cards).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "卡券" when empty).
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
// "这里会显示你的" + PageTitle (v11 _generic/member.twig empty_text).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return emptyTextPrefix + p.PageTitleOr()
}

// Render executes the lulu theme member-cards template into w. Defaults are
// applied to a local copy (language and page title) so the embedded template
// can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return cardsTmpl.Execute(w, p)
}
