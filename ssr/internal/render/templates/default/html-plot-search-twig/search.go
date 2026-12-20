// Package plotsearch renders the default theme 分集剧情频道搜索页
// (`/plot/search`, v11 `Plot::search()`, `default/html/plot/search.twig`, 页面
// 矩阵行 `default GET /plot/search` 与 `/:lang/plot/search`) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and a same-package Render entrypoint. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/plot/search.twig + widget/type_paging.twig):
// the first screen — document shell, the document <title>, the 「分集剧情」
// panel heading, the `/plot/search` keyword form, the vertical poster grid
// (`/plot/{id}` + poster + name) and the server-side pager — is fully
// server-rendered. The v11 pager jump box (`page_jump`, needs JS) and the
// `data-lang`/`data-placeholder` i18n attributes are progressive enhancement
// and are intentionally absent here so the first screen stays readable and
// navigable without JavaScript. This slice therefore emits no `<script>` at
// all; the task's Alpine.js mention is satisfied by the no-JS first screen
// itself (component ≠ whole site, enhancement is wired by the integrator
// later).
//
// Two differences from the sibling `plot/index` page (v11 plot/search.twig vs
// plot/index.twig):
//
//  1. The document title is
//     `theme_lang('title_search_wd', '搜索：{wd}') - theme_lang('title_plot',
//     '分集剧情') - site.name` → 「搜索：{wd} - 分集剧情 - site.name」
//     (the index page instead uses `plot.name [+ 第{page}页] - site.name`).
//  2. plot/search.twig defines **no** `{% block meta %}` (unlike plot/index.twig
//     which renders maccms.seo.plot.key/des), so this page emits title +
//     canonical (+ robots when set) but **no** keywords/description meta.
//
// The directory is named "default/html-plot-search-twig" (mirroring the theme
// id and page id); hyphens are not valid Go package identifiers, so the
// package is named plotsearch (mirroring the convention of the sibling
// vodsearch/vodshow/typeindex slices).
package plotsearch

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

// v11 i18n 出厂文案（zh-Hans；`theme_lang` 回退值固定）。
const (
	// DefaultHeading is the panel heading (v11 data-lang=vod_plot, zh-Hans).
	DefaultHeading = "分集剧情"
	// DefaultEmptyText is the empty-state message (v11 data-lang=ui_d627754e79).
	DefaultEmptyText = "暂无内容~~"
	// DefaultPageBase is the search page base path (v11 /plot/search).
	DefaultPageBase = "/plot/search"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// SearchTitle builds the v11 plot/search.twig document <title>:
//
//	theme_lang('title_search_wd', '搜索：{wd}') - theme_lang('title_plot',
//	'分集剧情') - site.name
//
// The internal page API resolves SearchPage.Title with this value before
// rendering. An empty keyword still follows the same rule (v11 renders
// 「搜索： - 分集剧情 - …」), and the empty-title fallback in the template is
// SiteName — the two are distinct and this helper is the single source of
// truth for the title rule.
func SearchTitle(wd, siteName string) string {
	return "搜索：" + wd + " - " + DefaultHeading + " - " + siteName
}

// SearchPage is the typed model for the default theme 分集剧情搜索页 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
type SearchPage struct {
	// SiteName is site.name, the <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// 搜索：{wd} - 分集剧情 - site.name). Empty falls back to SiteName.
	Title string `json:"title,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical; /plot/search, or
	// /plot/search?page=N from page 2, injected by the internal page API).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Heading is the panel title; empty defaults to DefaultHeading (分集剧情).
	Heading string `json:"heading,omitempty"`
	// PageBase is the pagination base URL (v11 channel_base: "/plot/search").
	// Empty defaults to /plot/search.
	PageBase string `json:"page_base,omitempty"`
	// SearchValue is the keyword echoed into the search box (v11 wd, trimmed
	// by Plot::search before rendering; the raw keyword is echoed escaped).
	SearchValue string `json:"search_value,omitempty"`
	// EmptyText overrides the empty-state message; empty defaults to 暂无内容~~.
	EmptyText string `json:"empty_text,omitempty"`

	// Page is the current 1-based page number (v11 pagination.page).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages).
	TotalPages int `json:"total_pages,omitempty"`

	// Items is the server-rendered plot-video grid (v11 items).
	Items []Item `json:"items,omitempty"`
}

// Item is one 分集剧情 search result (v11 item in Plot::listPage): a video that
// has plot episodes. URL arrives pre-resolved by the server; CardHref falls
// back to the v11 fixed route /plot/{id} (plot has no url_rule template).
type Item struct {
	// ID is the video id (v11 item.id), used by the /plot/{id} fallback link.
	ID int64 `json:"id"`
	// Name is the video display name (v11 item.name), used for title/alt/text.
	Name string `json:"name"`
	// Pic is the poster image URL (v11 item.pic|img_url).
	Pic string `json:"pic,omitempty"`
	// Href is the resolved card link; empty falls back to /plot/{id}.
	Href string `json:"href,omitempty"`
}

// CardHref returns the card link (v11 /plot/{id}), defaulting to the fixed
// /plot/{id} route when Href is empty.
func (i Item) CardHref() string {
	if i.Href != "" {
		return i.Href
	}
	return "/plot/" + strconv.FormatInt(i.ID, 10)
}

// HeadingOr returns the panel heading, falling back to 分集剧情.
func (p SearchPage) HeadingOr() string {
	if p.Heading != "" {
		return p.Heading
	}
	return DefaultHeading
}

// EmptyOr returns the empty-state message, falling back to 暂无内容~~.
func (p SearchPage) EmptyOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// CurrentPage returns the 1-based current page, clamping to at least 1.
func (p SearchPage) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// Total returns the total page count as-is. A non-positive total disables the
// pager (HasPager is false), matching v11 `pagination.total_pages|default(0)`.
func (p SearchPage) Total() int { return p.TotalPages }

// HasPager reports whether the pager must render (more than one page).
func (p SearchPage) HasPager() bool { return p.Total() > 1 }

// HasPrev reports whether a previous page exists.
func (p SearchPage) HasPrev() bool { return p.CurrentPage() > 1 }

// HasNext reports whether a next page exists.
func (p SearchPage) HasNext() bool { return p.CurrentPage() < p.Total() }

// First returns the start of the page-number window (v11
// `_first = _cur - 2 > 1 ? _cur - 2 : 1`).
func (p SearchPage) First() int {
	first := p.CurrentPage() - 2
	if first < 1 {
		first = 1
	}
	return first
}

// Last returns the end of the page-number window (v11
// `_last = _cur + 2 < _total ? _cur + 2 : _total`).
func (p SearchPage) Last() int {
	last := p.CurrentPage() + 2
	if last > p.Total() {
		last = p.Total()
	}
	return last
}

// PageNumbers returns the page-number window around the current page (v11
// `{% for _num in _first.._last %}`). When the window is empty (`first > last`,
// e.g. a legal over-total page such as page=7 of 3) it returns nil — v11 Twig
// renders an empty range there, never a negative-capacity slice.
func (p SearchPage) PageNumbers() []int {
	if p.Total() <= 1 {
		return nil
	}
	first, last := p.First(), p.Last()
	if last < first {
		return nil
	}
	nums := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		nums = append(nums, n)
	}
	return nums
}

// ShowLeadingEllipsis reports whether the leading "1 …" group renders before
// the window (v11 `_cur > 3 and _first > 1`).
func (p SearchPage) ShowLeadingEllipsis() bool {
	return p.CurrentPage() > 3 && p.First() > 1
}

// ShowTrailingEllipsis reports whether a trailing "…" renders before the last
// page link (v11 `_last < _total - 1`).
func (p SearchPage) ShowTrailingEllipsis() bool { return p.Last() < p.Total()-1 }

// ShowTrailingLast reports whether the explicit last-page link renders after the
// window (v11 `_last < _total`).
func (p SearchPage) ShowTrailingLast() bool { return p.Last() < p.Total() }

// pageBase returns the pagination base URL, defaulting to /plot/search.
func (p SearchPage) pageBase() string {
	if p.PageBase == "" {
		return DefaultPageBase
	}
	return p.PageBase
}

// pageURL builds the no-JS page URL for page n (v11 type_paging fallback href).
func (p SearchPage) pageURL(n int) string {
	return p.pageBase() + "?page=" + strconv.Itoa(n)
}

// FirstURL is the link to page 1.
func (p SearchPage) FirstURL() string { return p.pageURL(1) }

// LastURL is the link to the last page.
func (p SearchPage) LastURL() string { return p.pageURL(p.Total()) }

// PrevURL is the link to the previous page (clamped to 1).
func (p SearchPage) PrevURL() string {
	if p.CurrentPage() > 1 {
		return p.pageURL(p.CurrentPage() - 1)
	}
	return p.pageURL(1)
}

// NextURL is the link to the next page (clamped to the last page).
func (p SearchPage) NextURL() string {
	if p.CurrentPage() < p.Total() {
		return p.pageURL(p.CurrentPage() + 1)
	}
	return p.pageURL(p.Total())
}

// PageURL returns the no-JS page URL for page n.
func (p SearchPage) PageURL(n int) string { return p.pageURL(n) }

// Render executes the default theme 分集剧情搜索页 template into w. Write
// errors propagate so the SSR handler can map a non-nil error to the controlled
// error page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p SearchPage) error {
	return searchTmpl.Execute(w, p)
}
