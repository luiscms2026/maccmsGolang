// Package vod_show renders the kanju (看剧) theme "全部影片" module list page
// (`/vod/show`) as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/vod/show.twig + _generic/list.twig +
// widget/content_card.twig): the first screen — document title, the type and
// year filter chips, the card grid and the load-more/infinite-scroll markers —
// is fully server-rendered. The v11 shell's theme toggle, i18n-routing inline
// scripts and htmx infinite-scroll payloads are progressive enhancement and are
// intentionally absent here so the first screen stays readable without JS. The
// `data-k-*` attributes are inert markup hooks, not executable JavaScript.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not yet wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must either render
// through this package directly or the shared renderer must learn to dispatch
// by theme — that wiring is pending integration (待联调).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/kanju/*/*.html`，
//     因此本模板尚未进入受信模板集，`render.Render` 以 `show.html` 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题 `/vod/show` 命中 "miss" 时返回
//     `template: "show.html"`（与 render 的 ParseFS 基名一致），而非 `page.html`。
//  3. 卡片封面比例 style（v11 cover.style_attr 读 `mac_type_cover(type_id)`）、
//     VIP/积分锁与 `pic`/`name` 的 i18n 预解析均需上游内部 API 提供；本包
//     已留 `CardItem.CoverW/CoverH`、`VodPointsPlay/TypeIsVipExclusive` 与
//     `PicThumb/NameFallback` 字段，缺省时与 v11 列表项（`formatListItem`
//     不含这些字段）一致地不渲染。
package vod_show

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed show.html
var showFS embed.FS

// showTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "show.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/vod_show/*.html.
var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// defaultPageTitle is the v11 `T.t('show_vod', lang)` label for zh-Hans
// (theme/kanju/html/vod/show.twig). The page matrix currently only enables
// zh-Hans, so the fixed label is faithful; a Lang field is still carried on the
// model for the <html lang> attribute.
const defaultPageTitle = "全部影片"

// defaultChannelBase is the v11 ModuleShow `$cachePath` for the vod module
// (`/vod/show`), used when the internal page API does not pass channel_base.
const defaultChannelBase = "/vod/show"

// defaultPerPage is the v11 `pagination.per_page|default(20)` fallback.
const defaultPerPage = 20

// placeholderPoster is the server-rendered poster placeholder. v11 uses
// `asset('images/placeholder/poster-1.svg')`; the SSR process does not resolve
// theme asset packs, so it emits the stable static path.
const placeholderPoster = "/static/images/placeholder/poster-1.svg"

// ShowPage is the typed model for the kanju vod/show first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type ShowPage struct {
	// SiteName is the site/brand name appended to the document <title>
	// (v11 `_title ~ ' - ' ~ site.name`).
	SiteName string `json:"site_name,omitempty"`
	// PageTitle is the page heading shown in <title>/<h1> and the top bar.
	// Empty falls back to defaultPageTitle ("全部影片").
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig, falling
	// back to site.description for the vod module list).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig, falling back
	// to site.keywords for the vod module list).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// ChannelBase is the base URL for the filter chip links. Empty falls back
	// to "/vod/show" (v11 ModuleShow always passes channel_base='/vod/show').
	ChannelBase string `json:"channel_base,omitempty"`

	// Children are the type filter chips (v11 children, resolved from the
	// public type tree). The year filter only renders when Children is
	// non-empty, matching v11 `_is_vod and children|length`.
	Children []TypeChip `json:"children,omitempty"`

	// Years is an explicit year-filter override. When nil/empty the renderer
	// emits v11's fixed 10-year window (current year down 9 years) via
	// FilterYears, so the year navigation is never silently empty for a vod
	// module list.
	Years []int `json:"years,omitempty"`

	// Items are the server-rendered card list (v11 items from
	// VodPublicService::list / formatListItem).
	Items []CardItem `json:"items,omitempty"`

	// Pagination carries page/per_page/total/total_pages (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`

	// EmptyText is the empty-list placeholder; empty falls back to "暂无内容".
	EmptyText string `json:"empty_text,omitempty"`
}

// TypeChip is one type-filter chip (v11 children row {id, en, name}).
type TypeChip struct {
	ID   int64  `json:"id"`
	En   string `json:"en,omitempty"`
	Name string `json:"name,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates row).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Pagination is the v11 pagination block. Zero-value Page/PerPage render their
// v11 `|default(1)` / `|default(20)` fallbacks.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// CardItem is one list card. Faithful to v11 content_card.twig fed by
// VodPublicService::formatListItem (which has no `url`, `blurb`, lock or price
// fields), so a bare id/name/pic/year/area renders the url_play(id,1,1) link
// and the "year · area" meta line with no lock badges.
type CardItem struct {
	// ID is the content id; v11 list items carry id but no url, so the card
	// link falls back to url_play(ID,1,1) when URL is empty.
	ID int64 `json:"id,omitempty"`
	// URL, when non-empty, takes precedence over the id-derived link (v11
	// `it.url`).
	URL          string `json:"url,omitempty"`
	Name         string `json:"name,omitempty"`
	NameFallback string `json:"name_fallback,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`

	// TypeIsVipExclusive / VodPointsPlay / VodPoints are the lock-badge inputs
	// (v11 type_is_vip_exclusive / vod_points_play / vod_points). formatListItem
	// never sets them, so they default to no lock; kept for upstream adapters
	// that enrich list items.
	TypeIsVipExclusive bool `json:"type_is_vip_exclusive,omitempty"`
	VodPointsPlay      int  `json:"vod_points_play,omitempty"`
	VodPoints          int  `json:"vod_points,omitempty"`

	// CoverW/CoverH, when both > 0, render the poster aspect-ratio style
	// (v11 cover.style_attr from mac_type_cover). The SSR process cannot read
	// type cover config, so these are resolved upstream and default to no style.
	// The template renders the style attribute as literal CSS with numeric
	// interpolation (html/template would neutralize a pre-built style string).
	CoverW int `json:"cover_w,omitempty"`
	CoverH int `json:"cover_h,omitempty"`
}

// Title returns the page heading: PageTitle or the fixed zh-Hans "全部影片".
func (p ShowPage) Title() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// Base returns the channel base URL for filter links, defaulting to /vod/show.
func (p ShowPage) Base() string {
	if p.ChannelBase != "" {
		return p.ChannelBase
	}
	return defaultChannelBase
}

// ChildChips returns up to the first 16 type-filter entries, matching v11
// `children|slice(0, 16)`.
func (p ShowPage) ChildChips() []TypeChip {
	if len(p.Children) <= 16 {
		return p.Children
	}
	return p.Children[:16]
}

// FilterYears returns the year filter window. It uses the explicit Years when
// provided; otherwise it emits v11's fixed vod window (current year down 9
// years, 10 entries) so the year navigation is never silently empty.
func (p ShowPage) FilterYears() []int {
	if len(p.Years) > 0 {
		return p.Years
	}
	return DefaultYears(time.Now().Year())
}

// DefaultYears returns the v11 vod year filter: the given year and the 9
// preceding years (10 total, descending).
func DefaultYears(year int) []int {
	out := make([]int, 10)
	for i := range out {
		out[i] = year - i
	}
	return out
}

// HasMore reports whether the infinite-scroll/load-more block renders, matching
// v11 `_inf_on = _is_vod and pagination.total_pages > 1`.
func (pg Pagination) HasMore() bool { return pg.TotalPages > 1 }

// PageValue returns the current page with v11's `|default(1)` fallback.
func (pg Pagination) PageValue() int {
	if pg.Page <= 0 {
		return 1
	}
	return pg.Page
}

// PerPageValue returns the per-page size with v11's `|default(20)` fallback.
func (pg Pagination) PerPageValue() int {
	if pg.PerPage <= 0 {
		return defaultPerPage
	}
	return pg.PerPage
}

// NameValue resolves the card name (v11 name|default(name_fallback)).
func (c CardItem) NameValue() string { return firstNonEmpty(c.Name, c.NameFallback) }

// PicValue resolves the poster image (v11 pic|default(pic_thumb)).
func (c CardItem) PicValue() string { return firstNonEmpty(c.Pic, c.PicThumb) }

// SubValue resolves the card meta line per content_card.twig: use sub/blurb,
// or derive "year · area" / year / area when sub is empty or equals the name.
func (c CardItem) SubValue() string {
	s := firstNonEmpty(c.Sub, c.Blurb)
	if s == "" || s == c.NameValue() {
		switch {
		case c.Year != 0 && c.Area != "":
			return fmt.Sprintf("%d · %s", c.Year, c.Area)
		case c.Year != 0:
			return strconv.Itoa(c.Year)
		case c.Area != "":
			return c.Area
		default:
			return ""
		}
	}
	return s
}

// Href returns the card link per content_card.twig for the vod module:
// explicit URL → url_play(id,1,1) → "#".
func (c CardItem) Href() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// CoinPrice returns the coin/points price badge value (v11 vod_points_play
// falling back to vod_points).
func (c CardItem) CoinPrice() int {
	if c.VodPointsPlay > 0 {
		return c.VodPointsPlay
	}
	return c.VodPoints
}

// Locked reports whether any lock badge renders (v11 vip exclusive or coins).
func (c CardItem) Locked() bool { return c.TypeIsVipExclusive || c.CoinPrice() > 0 }

// Render executes the kanju vod/show template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
