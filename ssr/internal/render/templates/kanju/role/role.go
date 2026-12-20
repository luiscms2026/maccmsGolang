// Package role renders the kanju theme 角色列表页 (/role and /:lang/role) as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/role/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/i18n.twig): role/index.twig only sets
// seo_module=role and page_title=T.t('pt_role', lang) ("角色"), then reuses the
// generic list shell. Because it sets no module/card_module/page_mod, the
// generic shell drops the movie year filter and infinite scroll, keeps the
// plain "k-page" shell (no book/module suffix), and renders each role through
// content_card.twig with an empty card_module. The first screen — the "角色"
// title in the page bar and <h1>, the role card grid and the pager (or the
// empty/error state) — is fully server-rendered. The theme's htmx/fragment and
// infinite-scroll scripts are progressive enhancement and are intentionally
// absent here so the first screen stays readable and navigable without
// JavaScript.
//
// Card links follow v11 content_card.twig with card_module == "": the role
// list item (RolePublicService::formatListItem) carries no url field, so the
// href resolves through the `elseif _id` branch to url_play(id, 1, 1) — the
// factory-default url_rule.play shape /play/{id}/1/1.html (ConfigService.php
// url_rule.play default "/play/{id}/{sid}/{nid}.html"). It does NOT go through
// url_role (that helper exists in ThemeExtension but content_card.twig never
// calls it); the kanju list card has no role-aware branch. This is reproduced
// verbatim per B02. Because this slice cannot reach the server-side url_rule
// engine, the fallback uses the v11 factory-default play rule; when a site
// overrides url_rule the internal page API must pre-resolve Card.URL (the
// fallback only applies when URL is empty).
//
// The role list item carries name/pic/remarks (plus a boolean name_fallback
// flag) but no sub/blurb/year/area, so the v11 content_card renders only the
// name title and the remarks badge — there is no secondary (meta) line (the
// actor card in the same theme reads blurb/area as a meta line; the role card
// does not).
//
// v11 route: GET /role and GET /:lang/role -> Role::index
// (app/web/route/route.php:161-162; app/web/controller/Role.php:119).
//
// This package is a self-contained feature slice: it owns the typed role-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// The document-shell extras that live in layout/base.twig (favicon, CSS/JS
// bundles, sidebar/topnav/tabbar, theme ads) belong to the shared shell and are
// intentionally out of this slice's scope; only the per-page head essentials
// (title, description, keywords, canonical, robots, hreflang alternates) are
// rendered here.
package role

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_role', 'zh-Hans') — the v11 role list page
	// title ("角色").
	DefaultTitle = "角色"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 _generic/list.twig empty_text default.
	DefaultEmptyText = "暂无内容"
	// DefaultThemeColor is the kanju layout/base.twig theme-color meta value.
	DefaultThemeColor = "#111214"
	// PlaceholderPoster is the built-in kanju placeholder poster asset rendered
	// when a card has no portrait (v11 content_card.twig asset('images/
	// placeholder/poster-1.svg') resolved against the built-in kanju pack).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju theme 角色列表页 first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the card items and the pagination are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title) rendered in the page bar and <h1>, and
	// the base of the document <title>; v11 default T.t('pt_role', lang)
	// ("角色").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig: the role
	// seo_module description, falling back to the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the fixed literal /role or /{lang}/role (v11
	// page.canonical — the role list address is a fixed literal path, not
	// resolved through UrlRuleService, per Role::index()).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for every enabled language
	// (v11 page.alternates; the role list always lists all enabled languages
	// with the same filter query string).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Items are the current page role cards (v11 items).
	Items []Card `json:"items,omitempty"`
	// Pagination is {page, per_page, total, total_pages} (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the grid or the empty state.
	// v11 surfaces a failed role list query as an HTTP error (HttpException)
	// rather than in-band; this slice renders the failure in-band so the first
	// screen stays readable, and the list query's 422/404 rejections are still
	// answered by the resolver with the corresponding HTTP status, not this
	// field.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one role card in the grid (v11 content_card.twig consuming a
// PublicRoleListItem). It mirrors the fields content_card.twig reads for the
// role list view. The role list item carries name/pic/remarks and no
// sub/blurb/year/area/pic_thumb/vip/coin fields, so only those present are
// modelled; the `name_fallback`/`remarks_fallback` keys returned by
// formatListItem are boolean flags (true = using the default-language value),
// not display strings, and are therefore not part of this model.
type Card struct {
	// ID is the role id (v11 it.id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// Name is the card title (v11 it.name, the resolved display name).
	Name string `json:"name,omitempty"`
	// URL is the explicit card link (v11 it.url). The role list item has no
	// url, so this is normally empty and the url_play fallback applies; the
	// internal page API sets it when a site overrides url_rule.
	URL string `json:"url,omitempty"`
	// Pic is the role portrait (v11 it.pic); the role list item has no
	// pic_thumb, so this is the only portrait source.
	Pic string `json:"pic,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
}

// Pagination is the server-rendered pager state (v11 pagination). Page and
// TotalPages drive the pager; PerPage/Total are carried through for the wire
// contract. The kanju role list page is not a vod page, so it renders the
// _generic/list.twig plain k-pager branch (no infinite scroll), and pager
// links are plain "?page=N" with the data-k-page progressive-enhancement hook.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Render executes the kanju role index template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_role "角色").
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// CardHref returns the card target following v11 content_card.twig with an
// empty card_module: the explicit URL when set, otherwise url_play(id,1,1) —
// the factory-default url_rule.play shape /play/{id}/1/1.html — when id > 0,
// otherwise "#". It never emits an empty href.
func (c Card) CardHref() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return DefaultPlayURL(c.ID)
	}
	return "#"
}

// DisplayName returns the resolved card title (v11 _name = it.name).
func (c Card) DisplayName() string { return c.Name }

// Poster returns the card portrait URL (v11 _pic = it.pic; the role list item
// has no pic_thumb field).
func (c Card) Poster() string { return c.Pic }

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}

// HasPages reports whether the pager must render (more than one page,
// v11 `_pg.total_pages > 1`).
func (p Pagination) HasPages() bool { return p.TotalPages > 1 }

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`).
func (p Pagination) PageValue() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PrevPage returns the previous page number, clamped to >= 1.
func (p Pagination) PrevPage() int {
	if p.PageValue() <= 1 {
		return 1
	}
	return p.PageValue() - 1
}

// NextPage returns the next page number, clamped to <= TotalPages.
func (p Pagination) NextPage() int {
	pg := p.PageValue()
	if p.TotalPages <= 0 || pg >= p.TotalPages {
		return pg
	}
	return pg + 1
}
