// Package midnight renders the kanju (看剧) theme midnight-theater ethics
// catalog page (GET /midnight-theater/catalog, v11 Midnight::catalog,
// plugin/kanjutheme/controller/Midnight.php:40, fed by
// MidnightCatalogService::catalog) as a server-side, JavaScript-free first
// screen.
//
// In v11 this route returns JSON only (MidnightCatalogService::catalog →
// ApiResponse::ok) and the ethics tab UI lives inside midnight/index.twig as a
// client-hydrated panel. This slice re-implements the "伦理" tab as a
// standalone, server-rendered HTML page so the first screen — the document
// <title>, the SEO description/canonical, the filter form (search keyword, hot
// vs. new sort, area select, year select, anime toggle) and the first page of
// the vod card grid — is fully readable and navigable without JavaScript.
//
// This package is a self-contained feature slice: it owns the typed catalog
// page model, the embedded html/template and the render entrypoint. It is not
// yet wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src attributes (javascript: becomes #ZgotmplZ). The sort/anime toggles
// are rendered as plain GET links whose query strings are built server-side
// with url.Values.Encode, so the first screen needs no JavaScript to filter or
// page. The v11 client-side hooks (data-k-mid-eth-*) are preserved as inert
// attributes for the integrator's progressive-enhancement runtime (htmx /
// Alpine.js, wired by the integrator), not as executable code.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归
//     `templates/kanju/midnight/*.html`，本模板尚未进入受信模板集。
//  2. 内部页面 API 需为 kanju 主题 /midnight-theater/catalog 命中 "miss" 时
//     返回本包 CatalogPage 模型 JSON（含 items/page/per_page/total/type_ids
//     及过滤参数），并按主题分发到本包的 Render 入口。
//  3. 排序/筛选的 Ajax 行为、无限滚动（data-k-mid-eth-sentinel/more）与
//     封面比例（midnight_eth_cover）依赖前端运行时，本页只出无 JS 首屏与
//     no-JS 分页链接，不在 SSR 里执行这些脚本。
package midnight

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CatalogPath is the canonical base path of the ethics catalog page (v11
// KanjuThemePlugin routes: /midnight-theater/catalog). The integrator prefixes
// "/:lang" for a non-default language and makes canonical absolute.
const CatalogPath = "/midnight-theater/catalog"

// DefaultTitle is the ethics-catalog heading/title fallback ("伦理片库"),
// matching the v11 "伦理 tab：午夜分类片库" semantics (mid_tab_ethics = "伦理").
const DefaultTitle = "伦理片库"

// DefaultLang is the html lang fallback (the only enabled language this phase).
const DefaultLang = "zh-Hans"

// DefaultPerPage is the v11 MidnightCatalogService::PER_PAGE_DEFAULT (24).
const DefaultPerPage = 24

// PerPageMax is the v11 MidnightCatalogService::PER_PAGE_MAX (60); the server
// clamps the per_page request parameter into [1, PerPageMax].
const PerPageMax = 60

// DefaultEmptyTitle is the v11 mid_empty_ethics zh-Hans value ("暂无符合条件的影片").
const DefaultEmptyTitle = "暂无符合条件的影片"

// DefaultEmptyHint is the v11 mid_ethics_hint zh-Hans value.
const DefaultEmptyHint = "试试其他关键词，或清空搜索查看影片。"

// DefaultErrorTitle is the server-rendered error-state heading.
const DefaultErrorTitle = "加载失败"

// EndHint is the v11 mid_eth_no_more zh-Hans value ("已加载全部影片"), shown as
// the inert end-of-list hint on the last page.
const EndHint = "已加载全部影片"

// placeholderPoster is the built-in poster fallback used when an item has no
// resolved image (v11 asset('images/placeholder/poster-1.svg')).
const placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"

// playURLFmt is the v11 default `url_rule.play` template
// (`/play/{id}/{sid}/{nid}.html`); url_play(id, 1, 1) is the card-link
// fallback used when an item carries an id but no explicit URL.
const playURLFmt = "/play/%d/1/1.html"

// EthicsYearWindow is the number of descending year options the ethics year
// filter renders (v11 midnight/index.twig `for i in 0..40` → the current year
// and the 40 preceding years, 41 options total).
const EthicsYearWindow = 41

// Areas is the v11 MidnightCatalogService::AREAS fixed region list rendered by
// the ethics area filter.
var Areas = []string{
	"中国大陆", "中国香港", "中国台湾", "日本", "韩国", "美国",
	"英国", "法国", "德国", "泰国", "印度", "其他",
}

// yearFunc returns the current calendar year used to derive the ethics year
// filter options. It is a variable (not a const) so tests can pin it and
// assert the derived window deterministically without depending on the wall
// clock.
var yearFunc = func() int { return time.Now().Year() }

//go:embed catalog.html
var catalogFS embed.FS

var catalogTmpl = template.Must(template.ParseFS(catalogFS, "catalog.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by the
// page service for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one ethics-catalog vod card (v11 MidnightCatalogService::catalog
// items[] entries: id, type_id, type_id_1, name, sub, pic, pic_thumb, remarks,
// year, area, hits). Only the display fields reach the browser; hits is carried
// for the wire contract (the sort key) but not rendered.
type Item struct {
	// ID is the vod id (v11 id); drives the url_play(id,1,1) href fallback
	// when Href is empty.
	ID int64 `json:"id,omitempty"`
	// TypeID is the primary category id (v11 type_id).
	TypeID int64 `json:"type_id,omitempty"`
	// TypeID1 is the secondary category id (v11 type_id_1).
	TypeID1 int64 `json:"type_id_1,omitempty"`
	// Name is the card title (v11 name).
	Name string `json:"name"`
	// Sub is the subtitle/meta line (v11 sub).
	Sub string `json:"sub,omitempty"`
	// Pic is the resolved poster image URL (v11 pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail poster URL (v11 pic_thumb), used when Pic is
	// empty.
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the badge text (v11 remarks, e.g. "更新至第X集").
	Remarks string `json:"remarks,omitempty"`
	// Year is the release year (v11 year), used in the meta-line fallback.
	Year int `json:"year,omitempty"`
	// Area is the region (v11 area), used in the meta-line fallback.
	Area string `json:"area,omitempty"`
	// Hits is the heat value (v11 hits), the default sort key.
	Hits int `json:"hits,omitempty"`
	// Href overrides the card link when supplied by the internal page API
	// (resolved url_play); empty falls back to playURLFmt(id) or "#".
	Href string `json:"href,omitempty"`
}

// CatalogPage is the typed model for the kanju theme midnight-theater ethics
// catalog first screen. Every field that reaches the browser is escaped
// contextually by html/template.
type CatalogPage struct {
	// SiteName is site.name, the document <title> suffix (v11
	// "{{title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>/heading. When empty, TitleOr
	// falls back to DefaultTitle.
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (config-driven, optional).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical = /midnight-theater/catalog
	// or /:lang/midnight-theater/catalog, made absolute by the integrator).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Keyword is the search keyword (v11 wd, server-truncated to 80 chars).
	Keyword string `json:"keyword,omitempty"`
	// Order is the sort key: "hits" (hot, default) or "time" (new).
	Order string `json:"order,omitempty"`
	// Area is the selected region filter (v11 area, one of Areas or empty).
	Area string `json:"area,omitempty"`
	// Year is the selected release-year filter (v11 year; 0 = all).
	Year int `json:"year,omitempty"`
	// Anime is the anime filter (v11 anime: "" | "only" | "exclude").
	Anime string `json:"anime,omitempty"`

	// Items are the first page of the catalog grid, rendered server-side.
	Items []Item `json:"items,omitempty"`
	// Page is the current 1-based page (v11 page).
	Page int `json:"page,omitempty"`
	// PerPage is the page size (v11 per_page, clamped to [1, 60]).
	PerPage int `json:"per_page,omitempty"`
	// Total is the matching item count (v11 total).
	Total int `json:"total,omitempty"`
	// TotalPages is the number of pages (v11 total, derived), carried for the
	// wire contract and the no-JS pager.
	TotalPages int `json:"total_pages,omitempty"`
	// TypeIDs are the configured midnight ethics category ids (v11 type_ids),
	// carried for the wire contract; empty means the catalog pool is not
	// configured and the page renders the empty state.
	TypeIDs []int64 `json:"type_ids,omitempty"`

	// EmptyTitle overrides the empty-state title (v11 mid_empty_ethics); empty
	// falls back to DefaultEmptyTitle.
	EmptyTitle string `json:"empty_title,omitempty"`
	// EmptyHint overrides the empty-state hint (v11 mid_ethics_hint); empty
	// falls back to DefaultEmptyHint.
	EmptyHint string `json:"empty_hint,omitempty"`

	// Error is the server-rendered error state. When non-empty the page
	// renders a friendly error notice instead of the filters/grid (the SSR must
	// not leak internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// TitleOr returns the page heading/title, falling back to DefaultTitle.
func (p CatalogPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// DocumentTitle resolves the document <title>: an explicit Title wins
// verbatim (it is the full document title); otherwise it mirrors the v11 title
// block "{DefaultTitle} - {SiteName}", and the bare default title when no site
// name is present.
func (p CatalogPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return DefaultTitle + " - " + p.SiteName
	}
	return DefaultTitle
}

// LangAttr resolves the html lang attribute, defaulting to DefaultLang.
func (p CatalogPage) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HasError reports whether the page must render the error state.
func (p CatalogPage) HasError() bool { return p.Error != "" }

// ErrorTitle returns the error-state heading (v11 internal_error friendly
// heading).
func (p CatalogPage) ErrorTitle() string { return DefaultErrorTitle }

// EndHint returns the end-of-list hint text (v11 mid_eth_no_more).
func (p CatalogPage) EndHint() string { return EndHint }

// HasItems reports whether the server has any items to render.
func (p CatalogPage) HasItems() bool { return len(p.Items) > 0 }

// EmptyTitleOr returns the empty-state title, falling back to DefaultEmptyTitle.
func (p CatalogPage) EmptyTitleOr() string {
	if p.EmptyTitle != "" {
		return p.EmptyTitle
	}
	return DefaultEmptyTitle
}

// EmptyHintOr returns the empty-state hint, falling back to DefaultEmptyHint.
func (p CatalogPage) EmptyHintOr() string {
	if p.EmptyHint != "" {
		return p.EmptyHint
	}
	return DefaultEmptyHint
}

// OrderValue resolves the sort key, defaulting to "hits" (v11
// `order === 'time' ? 'time' : 'hits'`).
func (p CatalogPage) OrderValue() string {
	if p.Order == "time" {
		return "time"
	}
	return "hits"
}

// IsOrderTime reports whether the "最新" (time) sort is active.
func (p CatalogPage) IsOrderTime() bool { return p.OrderValue() == "time" }

// IsAnimeOnly reports whether the "仅看动漫" (only) filter is active.
func (p CatalogPage) IsAnimeOnly() bool { return p.Anime == "only" }

// IsAnimeExclude reports whether the "排除动漫" (exclude) filter is active.
func (p CatalogPage) IsAnimeExclude() bool { return p.Anime == "exclude" }

// HasAnimeFilter reports whether any anime filter is active (v11
// `anime in ['only', 'exclude']`).
func (p CatalogPage) HasAnimeFilter() bool { return p.IsAnimeOnly() || p.IsAnimeExclude() }

// PageValue resolves the current page, defaulting to 1 (v11 `max(1, page)`).
func (p CatalogPage) PageValue() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PerPageValue resolves the page size, defaulting to DefaultPerPage and
// clamping to [1, PerPageMax] (v11 `max(1, min(60, per_page))`).
func (p CatalogPage) PerPageValue() int {
	if p.PerPage <= 0 {
		return DefaultPerPage
	}
	if p.PerPage > PerPageMax {
		return PerPageMax
	}
	return p.PerPage
}

// TotalPagesValue resolves the total page count, falling back to a derivation
// from Total and PerPageValue, and never below 1.
func (p CatalogPage) TotalPagesValue() int {
	if p.TotalPages > 0 {
		return p.TotalPages
	}
	if p.Total > 0 {
		per := p.PerPageValue()
		n := (p.Total + per - 1) / per
		if n < 1 {
			n = 1
		}
		return n
	}
	return 1
}

// HasMore reports whether there is a next page (v11 infinite-scroll/load-more
// gate: page < total_pages).
func (p CatalogPage) HasMore() bool {
	return p.PageValue() < p.TotalPagesValue()
}

// NextPage returns the next page number, clamped to <= TotalPagesValue.
func (p CatalogPage) NextPage() int {
	pg := p.PageValue()
	total := p.TotalPagesValue()
	if total <= 0 || pg >= total {
		return pg
	}
	return pg + 1
}

// NextURL returns the no-JS "下一页" link, preserving the active filters and
// advancing the page by one.
func (p CatalogPage) NextURL() string {
	return buildQuery(p.Keyword, p.Area, p.OrderValue(), p.Anime, p.Year, p.NextPage())
}

// AreaOptions returns the ethics area filter options (the fixed v11 AREAS list).
func (p CatalogPage) AreaOptions() []string { return Areas }

// YearOptions returns the ethics year filter options: the current year and the
// 40 preceding years, descending (41 options), matching v11 midnight/index.twig
// `for i in 0..40` (2026..1986 at the time of the v11 snapshot).
func (p CatalogPage) YearOptions() []int {
	now := yearFunc()
	ys := make([]int, 0, EthicsYearWindow)
	for y := now; y >= now-EthicsYearWindow+1; y-- {
		ys = append(ys, y)
	}
	return ys
}

// SortURL returns the catalog link that switches the sort order to `order`
// ("hits" or "time") while preserving every other active filter.
func (p CatalogPage) SortURL(order string) string {
	return buildQuery(p.Keyword, p.Area, order, p.Anime, p.Year, 0)
}

// AnimeURL returns the catalog link that switches the anime filter to `anime`
// ("" / "only" / "exclude") while preserving every other active filter. An
// empty anime clears the filter.
func (p CatalogPage) AnimeURL(anime string) string {
	return buildQuery(p.Keyword, p.Area, p.OrderValue(), anime, p.Year, 0)
}

// buildQuery serializes the given filter values into a catalog query string,
// omitting parameters at their default (empty/zero) values and resetting the
// page to the first page (page=0 → omitted) so a filter change never lands on
// a stale page. A zero year means "all years"; an order of "" or "hits" is the
// default and omitted.
func buildQuery(wd, area, order, anime string, year, page int) string {
	v := url.Values{}
	if wd != "" {
		v.Set("wd", wd)
	}
	if area != "" {
		v.Set("area", area)
	}
	if year != 0 {
		v.Set("year", strconv.Itoa(year))
	}
	if order != "" && order != "hits" {
		v.Set("order", order)
	}
	if anime != "" {
		v.Set("anime", anime)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return CatalogPath
	}
	// url.Values.Encode uses '+' for spaces (form encoding); replace with %20
	// so the query is RFC 3986 (matching v11 Twig url_encode) and html/template
	// does not turn '+' into &#43; when escaping the href attribute.
	return CatalogPath + "?" + strings.ReplaceAll(v.Encode(), "+", "%20")
}

// PosterURL resolves the poster image URL in v11 order (`pic|default(pic_thumb)`
// then the asset placeholder fallback).
func (it Item) PosterURL() string {
	if it.Pic != "" {
		return it.Pic
	}
	if it.PicThumb != "" {
		return it.PicThumb
	}
	return placeholderPoster
}

// CardHref resolves the card link (v11 `it.url|default(url_play(id,1,1))`): the
// explicit Href wins, then the default play URL /play/{id}/1/1.html when ID is
// set, otherwise "#".
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID != 0 {
		return fmt.Sprintf(playURLFmt, it.ID)
	}
	return "#"
}

// HasBadge reports whether the remarks badge renders (v11 `remarks` non-empty).
func (it Item) HasBadge() bool { return it.Remarks != "" }

// MetaLine resolves the card subtitle (v11 `sub|default("")`): Sub wins, then
// a derived "year · area" line, then the empty string.
func (it Item) MetaLine() string {
	if it.Sub != "" {
		return it.Sub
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

// Render executes the kanju theme midnight ethics catalog template into w.
func Render(w io.Writer, p CatalogPage) error {
	return catalogTmpl.Execute(w, p)
}
