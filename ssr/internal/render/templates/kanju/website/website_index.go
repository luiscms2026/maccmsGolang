// Package website_index renders the kanju theme 网址列表页 (/website) — the
// website (friendly-link / navigation) list — as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11 theme/kanju/html/website/index.twig, a three-line wrapper
// over kanju/html/_generic/list.twig + widget/i18n.twig that only overrides
// page_title = T.t('pt_website', lang) (= "网址" for zh-Hans). Because the
// website module carries no `module` value, the generic list's vod-only
// branches (year chips, infinite scroll) and the content-type tree all stay
// off; the first screen is exactly:
//
//   - the k-page shell with a back link to "/",
//   - the h1 title "网址",
//   - the server-rendered content-card grid (content_card.twig with an empty
//     card_module), and
//   - the pager (total_pages > 1) or the empty state (暂无内容).
//
// The base layout's theme/i18n inline scripts are progressive enhancement and
// are intentionally absent here, so the first screen stays readable and
// navigable without JavaScript. The generic list's unconditional
// `data-k-inf-target` attribute and the pager's `data-k-page` attributes are
// preserved as inert progressive-enhancement hooks (not executable code).
//
// Card link: the literal kanju content_card.twig fallback for a website item
// (which has no `url` field) is url_play(id,1,1) — a bug, because a website
// has no sid/nid. Following the default theme's website index
// (theme/default/html/website/index.twig uses url_website(item.id)) and the
// delivered kanju topic_index precedent, this slice deliberately uses the
// factory-default url_rule.website address /website/{id}.html instead; a custom
// url_rule must be supplied by the internal page API through the optional Href
// field.
//
// Card meta line: the v11 content_card.twig `_sub` derivation for a website
// item (sub, falling back to the year·area derivation where year is always 0
// for a website) renders the website subtitle `sub`, else the region `area`.
//
// Empty vs. error state: the empty state (no items / missing data) is rendered
// server-side as the v11 `k-rail-empty` placeholder ("暂无内容"). The error
// state (an upstream 4xx/5xx, or a 502 when the internal page API is
// unreachable) is NOT this component's concern — the v11 kanju generic list
// renders no error state; it is the SSR handler's reject/controlledError path
// (ssr/internal/ssr.Handler). This render slice deliberately does not simulate
// 404/502 pages.
//
// This package is a self-contained feature slice: it owns the typed page model
// (mirroring the wire contract of WebsitePublicService::list()/formatListItem()
// item shape) and the render entrypoint. It is not yet wired into the shared
// render package (render.Render drives the minimal page.Model against
// templates/*.html); that dispatch-by-theme wiring is pending integration
// (待联调).
package website_index

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var pageFS embed.FS

var pageTmpl = template.Must(template.ParseFS(pageFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first) and the
// v11 website list-page strings.
const (
	// DefaultTitle is T.t('pt_website', 'zh-Hans') — the v11 website list
	// title ("网址").
	DefaultTitle = "网址"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 kanju empty-list placeholder (kanju
	// _generic/list.twig `empty_text|default('暂无内容')`).
	DefaultEmptyText = "暂无内容"
	// DefaultPerPage is the v11 website list per_page default (Website::
	// index() via WebsitePublicService::list(), default 20).
	DefaultPerPage = 20
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when a website has no poster (content_card.twig fallback). The real
	// asset URL is theme-pack dependent and is resolved by the internal page
	// API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju 网址列表页 first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Lang/Canonical/Alternates mirror the shared page.Model shell
// (internal/page); the list-specific data lives in Items and Pagination.
type Page struct {
	// SiteName is the site.name used as the <title> suffix (v11
	// "{{_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. Empty falls back to DefaultTitle
	// (v11 T.t('pt_website', lang)).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig fallback to
	// site_config().description for the list page).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig fallback to
	// site_config().keywords for the list page).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the pre-resolved canonical URL (/website or /{lang}/website,
	// with the sorted query string from the second page onward).
	Canonical string `json:"canonical,omitempty"`
	// Alternates is the hreflang list for every enabled language (v11
	// page.alternates; website does support multiple languages).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Items are the current page's website cards (the GET /api/websites
	// list-item shape, WebsitePublicService::formatListItem).
	Items []Website `json:"items,omitempty"`
	// Pagination is {page, per_page, total, total_pages}.
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item:
// {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Website is one website card (v11 items item — the GET /api/websites
// list-item shape: id, type_id, type_id_1, name, sub, en, letter, color, pic,
// area, lang, score, hits, hits_day, hits_week, hits_month, updated_at). The
// *_fallback flags are boolean markers, not display values, so only the
// resolved string fields are modelled. Href, when set by the internal page
// API, overrides the factory-default url_website(id) address.
type Website struct {
	ID        int64   `json:"id,omitempty"`
	TypeID    int64   `json:"type_id,omitempty"`
	TypeID1   int64   `json:"type_id_1,omitempty"`
	Name      string  `json:"name,omitempty"`
	Sub       string  `json:"sub,omitempty"`
	En        string  `json:"en,omitempty"`
	Letter    string  `json:"letter,omitempty"`
	Color     string  `json:"color,omitempty"`
	Pic       string  `json:"pic,omitempty"`
	Area      string  `json:"area,omitempty"`
	Lang      string  `json:"lang,omitempty"`
	Score     float64 `json:"score,omitempty"`
	Hits      int64   `json:"hits,omitempty"`
	HitsDay   int64   `json:"hits_day,omitempty"`
	HitsWeek  int64   `json:"hits_week,omitempty"`
	HitsMonth int64   `json:"hits_month,omitempty"`
	UpdatedAt string  `json:"updated_at,omitempty"`
	// Href is the API-resolved website detail link (url_website(id)). Empty
	// falls back to DefaultWebsiteURL(ID).
	Href string `json:"href,omitempty"`
}

// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Render executes the kanju website index template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_website).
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

// HasPager reports whether the pager renders (v11 `pagination.total_pages > 1`).
func (p Page) HasPager() bool {
	return p.Pagination.TotalPages > 1
}

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`).
func (p Page) PageValue() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// PrevPage returns the previous page number, clamped to >= 1.
func (p Page) PrevPage() int {
	if p.PageValue() <= 1 {
		return 1
	}
	return p.PageValue() - 1
}

// NextPage returns the next page number, clamped to <= TotalPages.
func (p Page) NextPage() int {
	pg := p.PageValue()
	if p.Pagination.TotalPages <= 0 || pg >= p.Pagination.TotalPages {
		return pg
	}
	return pg + 1
}

// PerPageOr returns PerPage, falling back to DefaultPerPage.
func (p Pagination) PerPageOr() int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return DefaultPerPage
}

// DisplayName returns the website display name (v11 _name).
func (w Website) DisplayName() string { return w.Name }

// Poster returns the website poster (v11 _pic). Website list items carry a
// `pic` but no `pic_thumb`, so the fallback is the empty string (which the
// template replaces with the placeholder poster).
func (w Website) Poster() string { return w.Pic }

// CardHref returns the card target: the API-resolved Href, else the
// factory-default url_website(id) address, else "#". The url_website default
// is the factory url_rule.website shape /website/{id}.html; a custom url_rule
// must be supplied by the internal page API via Href. (The literal kanju
// content_card.twig fallback for a website item is url_play(id,1,1) — a bug;
// see the package comment.)
func (w Website) CardHref() string {
	if w.Href != "" {
		return w.Href
	}
	if w.ID > 0 {
		return DefaultWebsiteURL(w.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 content_card.twig `_sub`): the website
// subtitle `sub`, falling back to the region `area` when sub is empty or equal
// to the name. Website list items carry no year, so the year·area derivation
// never fires (the year branch is always skipped and only area can remain).
func (w Website) Meta() string {
	sub := w.Sub
	name := w.DisplayName()
	if sub != "" && sub != name {
		return sub
	}
	return w.Area
}

// DefaultWebsiteURL returns the factory-default url_rule.website address:
// /website/{id}.html (ConfigService.php url_rule.website default).
func DefaultWebsiteURL(id int64) string {
	return "/website/" + strconv.FormatInt(id, 10) + ".html"
}
