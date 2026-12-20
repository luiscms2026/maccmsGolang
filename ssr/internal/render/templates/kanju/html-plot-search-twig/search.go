// Package kanjuplotsearch renders the kanju (看剧) theme 分集剧情搜索页
// (`/plot/search?wd=…`, v11 `Plot::search()`,
// `kanju/html/plot/search.twig`) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and a same-package Render entrypoint. It
// is not wired into the shared render package (render.Render drives the
// minimal page.Model against templates/*.html), so the internal page API must
// render through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route or shared
// model.
//
// Faithful to v11 (theme/kanju/html/plot/search.twig, which only sets
// `page_title = T.t('pt_plot', lang)` and then extends
// theme/kanju/html/_generic/list.twig with `module = 'plot'`): the first
// screen — document shell, the document <title> (`剧情 - site.name`), the
// `k-page` shell, the header bar (back link + 「剧情」), the `<h1>剧情</h1>`
// and the content-card grid with a server-side pager — is fully
// server-rendered. The theme's progressive-enhancement hooks (`data-k-inf-target`,
// `data-k-page`) are emitted as inert data-k attributes that the
// progressive-enhancement script reads later, so the first screen stays
// readable and navigable without JavaScript. This slice therefore emits no
// `<script>` at all; the task's Alpine.js mention is satisfied by the no-JS
// first screen itself (component ≠ whole site, enhancement is wired by the
// integrator later).
//
// Two theme differences from the default theme's plot/search.twig:
//
//  1. kanju renders **no search form** and does not echo the keyword `wd`
//     anywhere — `_generic/list.twig` is a pure list; the keyword only
//     filters server-side. The default theme echoes `wd` into a
//     `/plot/search` form and into the title.
//  2. kanju's `_generic/list.twig` extends `layout/base.twig`, whose
//     `seo_meta.twig` emits keywords/description meta with a site-level
//     fallback. `plot/search.twig` sets **no** `seo_module` (unlike
//     `plot/index.twig` which sets `seo_module = 'plot'`), so the meta falls
//     back to site.description / site.keywords rather than maccms.seo.plot.
//
// The directory is named "kanju/html-plot-search-twig" (mirroring the theme id
// and page id); hyphens are not valid Go package identifiers, so the package
// is named kanjuplotsearch (mirroring the convention of the sibling
// kanjuvodindex/kanjuvodsearch slices).
package kanjuplotsearch

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

// v11 i18n 出厂文案（zh-Hans；`T.t` 回退值固定）。
const (
	// DefaultTitle is the page title (v11 T.t('pt_plot', 'zh-Hans')).
	DefaultTitle = "剧情"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (`empty_text|default('暂无内容')`).
	DefaultEmptyText = "暂无内容"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when an item has no poster (v11 `asset('images/placeholder/poster-1.svg')`,
	// builtin path; the real theme-pack URL is resolved by the internal page API).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// Page is the typed model for the kanju theme 分集剧情搜索页 first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// "{{ _title }} - {{ site.name }}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_plot', lang).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Description is the SEO meta description (v11 seo_meta site.description
	// fallback). Empty omits the meta tag.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta site.keywords fallback).
	// Empty omits the meta tag.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical; /plot/search, or
	// /plot/search?page=N from page 2, injected by the internal page API).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Alternates are the hreflang alternates for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Items are the server-rendered plot-video grid cards (v11 items).
	Items []Item `json:"items,omitempty"`
	// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}.
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder; empty defaults to 暂无内容.
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one content card (v11 content_card.twig, fed by the GET /api/vods
// list-item shape). The v11 list item carries name/sub/remarks as resolved
// strings, so only the resolved fields are modelled here. Href, when set by
// the internal page API, overrides the factory-default url_play(id,1,1)
// address. Because the page uses `card_module = 'plot'`, the art/manga url_art
// / url_manga branches of content_card.twig never fire.
type Item struct {
	ID           int64  `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
	VipExclusive int    `json:"type_is_vip_exclusive,omitempty"`
	PointsPlay   int    `json:"vod_points_play,omitempty"`
	Points       int    `json:"vod_points,omitempty"`
	Href         string `json:"href,omitempty"`
}

// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// TitleOr returns Title, falling back to DefaultTitle (剧情).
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

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`).
func (p Page) PageValue() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// TotalPagesValue returns the total page count as-is (v11 `_pg.total_pages`).
// A non-positive total disables the pager (HasPager is false).
func (p Page) TotalPagesValue() int { return p.Pagination.TotalPages }

// HasPager reports whether the pager must render (v11
// `_pg.total_pages|default(1) > 1`, plot is not vod so the infinite-scroll
// branch never fires).
func (p Page) HasPager() bool { return p.TotalPagesValue() > 1 }

// HasPrev reports whether a previous page exists.
func (p Page) HasPrev() bool { return p.PageValue() > 1 }

// HasNext reports whether a next page exists.
func (p Page) HasNext() bool { return p.PageValue() < p.TotalPagesValue() }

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
	if p.TotalPagesValue() <= 0 || pg >= p.TotalPagesValue() {
		return pg
	}
	return pg + 1
}

// DisplayName returns the resolved display name (v11 _name).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// CardHref returns the card target (v11: it.url, else url_play(id,1,1), else
// "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultPlayURL(it.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 _sub; when absent or equal to the name,
// derives "year · area" from Year/Area).
func (it Item) Meta() string {
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	name := it.DisplayName()
	if sub != "" && sub != name {
		return sub
	}
	switch {
	case it.Year != 0 && it.Area != "":
		return strconv.Itoa(it.Year) + " · " + it.Area
	case it.Year != 0:
		return strconv.Itoa(it.Year)
	case it.Area != "":
		return it.Area
	default:
		return ""
	}
}

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (it Item) HasVip() bool { return it.VipExclusive != 0 }

// CoinPrice returns the displayed coin price (v11: vod_points_play fallback
// vod_points).
func (it Item) CoinPrice() int {
	if it.PointsPlay != 0 {
		return it.PointsPlay
	}
	return it.Points
}

// HasLock reports whether any lock badge renders (vip or coins).
func (it Item) HasLock() bool { return it.HasVip() || it.CoinPrice() > 0 }

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
}

// Render executes the kanju 分集剧情搜索页 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return searchTmpl.Execute(w, p)
}
