// Package manga_show renders the kanju (看剧) theme "全部漫画" module list page
// (/manga/show) as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/manga/show.twig + _generic/list.twig +
// widget/content_card.twig + widget/i18n.twig): manga/show.twig only sets
// page_title=T.t('show_manga'), card_module=art and page_mod=art, then reuses the
// generic list shell. With module=art the generic shell drops the movie year
// filter and infinite scroll, and with page_mod=art it switches to the book
// card layout (aspect-ratio 2/3 posters and the url_manga card fallback). The
// first screen — the "全部漫画" title in the page bar and <h1>, the comic grid
// grid and the page-based pager — is fully server-rendered. The theme's
// htmx/fragment and infinite-scroll scripts are progressive enhancement and are
// intentionally absent here.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not yet wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must either render
// through this package directly or the shared renderer must learn to dispatch
// by theme — that wiring is pending integration (待联调). Card URLs fall back
// to the factory-default url_rule shape (/manga/{id}.html); a custom url_rule
// must instead be supplied by the internal page API through the optional Href
// field.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/kanju/*/*.html`，
//     因此本模板尚未进入受信模板集，`render.Render` 以 `show.html` 查不到它。
//  2. 前台内部页面 API 需在 kanju 主题 `/manga/show` 命中 "miss" 时返回
//     `template: "show.html"`（与 render 的 ParseFS 基名一致），而非 `page.html`。
//  3. 封面比例、VIP/积分锁与 `pic`/`name` 的 i18n 预解析均需上游内部 API
//     提供；本包已留 `VipExclusive`/`PointsPlay`/`Points`/`PicThumb` 字段，
//     缺省时与 v11 列表项（formatListItem 不含这些字段）一致地不渲染。
package manga_show

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed show.html
var showFS embed.FS

// showTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "show.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/manga_show/*.html.
var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('show_manga', 'zh-Hans') — the v11 module list page
	// title ("全部漫画"), distinct from the channel home T.t('pt_manga') ("漫画").
	DefaultTitle = "全部漫画"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (empty_text).
	DefaultEmptyText = "暂无内容"
	// DefaultCanonicalBase is the fixed literal module canonical (ModuleShow
	// art(): canonical = /manga/show or /{lang}/manga/show).
	DefaultCanonicalBase = "/manga/show"
	// DefaultPage is the v11 `pagination.page|default(1)` fallback.
	DefaultPage = 1
	// DefaultPerPage is the v11 `pagination.per_page|default(20)` fallback.
	DefaultPerPage = 20
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// used when an item has no poster. v11 emits `asset('images/placeholder/
	// poster-1.svg')`, which the built-in kanju pack resolves (ThemeExtension
	// ::assetUrl) to `/theme/kanju/asset/images/placeholder/poster-1.svg` —
	// the only path that actually exists under public/theme/kanju/. A custom
	// asset pack URL is theme-pack dependent and is resolved by the internal
	// page API (待联调).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
)

// ShowPage is the typed model for the kanju theme "全部漫画" first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
//
// Field names mirror the wire contract documented for the module show list:
// items is the server-resolved card list and pagination carries
// page/per_page/total/total_pages. module is not a field because it is
// constant for this page (always "art").
type ShowPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('show_manga', lang)
	// ("全部漫画").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords.
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal /manga/show or /{lang}/manga/show
	// (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Items are the server-rendered card list (v11 items from
	// ArtPublicService::list / formatListItem).
	Items []Item `json:"items,omitempty"`
	// Pagination carries page/per_page/total/total_pages (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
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

// Item is one content card (v11 content_card.twig, fed by the GET /api/arts
// list-item shape). The v11 list item carries name/sub/remarks as resolved
// strings (name_fallback/sub_fallback/remarks_fallback are boolean flags, not
// display values), so only the resolved fields are modelled here. Href, when
// set by the internal page API, overrides the factory-default url_manga(id)
// address.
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

// Render executes the kanju manga/show template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 show_manga "全部漫画").
func (p ShowPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p ShowPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p ShowPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// PageValue returns the current page with v11's `|default(1)` fallback.
func (pg Pagination) PageValue() int {
	if pg.Page <= 0 {
		return DefaultPage
	}
	return pg.Page
}

// PerPageValue returns the per-page size with v11's `|default(20)` fallback.
func (pg Pagination) PerPageValue() int {
	if pg.PerPage <= 0 {
		return DefaultPerPage
	}
	return pg.PerPage
}

// HasMore reports whether the pager renders, matching v11
// `_pg.total_pages|default(1) > 1`.
func (pg Pagination) HasMore() bool { return pg.TotalPages > 1 }

// HasPrev reports whether the "上一页" button renders, matching v11
// `_pg.page|default(1) > 1`.
func (pg Pagination) HasPrev() bool { return pg.PageValue() > 1 }

// HasNext reports whether the "下一页" button renders, matching v11
// `_pg.page|default(1) < _pg.total_pages`.
func (pg Pagination) HasNext() bool { return pg.PageValue() < pg.TotalPages }

// PrevPage returns the previous page number (v11 `_pg.page - 1`).
func (pg Pagination) PrevPage() int { return pg.PageValue() - 1 }

// NextPage returns the next page number (v11 `_pg.page + 1`).
func (pg Pagination) NextPage() int { return pg.PageValue() + 1 }

// DisplayName returns the resolved display name (v11 _name).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// CardHref returns the card target (v11 content_card.twig with card_module=art:
// it.url, else url_manga(id), else "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultMangaURL(it.ID)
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

// HasCoins reports whether the coin lock badge renders, matching v11
// `_coin_price > 0` (a non-positive price must not render the badge).
func (it Item) HasCoins() bool { return it.CoinPrice() > 0 }

// HasLock reports whether any lock badge renders (vip or coins > 0).
func (it Item) HasLock() bool { return it.HasVip() || it.HasCoins() }

// DefaultMangaURL returns the factory-default url_rule.art address:
// /manga/{id}.html.
func DefaultMangaURL(id int64) string {
	return "/manga/" + strconv.FormatInt(id, 10) + ".html"
}
