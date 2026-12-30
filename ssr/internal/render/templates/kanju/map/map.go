// Package kanjumap renders the kanju (看剧) theme HTML map page (/map and
// /:lang/map) as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/map/index.twig + layout/base.twig +
// widget/seo_meta.twig): the document title/SEO head (title, description and
// keywords from the site config, plus the canonical URL and hreflang
// alternates), the back bar, the "最近更新" heading, the total count
// ("共 N 部"), the ordered list of every category's vod (newest-update first)
// and the prev/next pager are all rendered server-side. The v11 shell's theme
// toggle, i18n-routing, htmx and app scripts are progressive enhancement and
// are intentionally absent here, so the first screen stays readable and
// navigable without JavaScript (05-ssr.md A5's no-JS first-screen
// requirement).
//
// Error state: v11 Map::index turns a read failure into an HttpException and
// mappage.Build turns an out-of-bounds page into a 422 validation_failed, so
// the map page's error states are HTTP status codes emitted above this slice,
// never an in-page HTML error state. This slice therefore renders exactly two
// in-page states — the item list (with pager) and the empty placeholder — and
// surfaces template-execution failures only as the Render error return.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It reuses the map
// service model (server/service/ssr/map, package mappage) rather than
// re-deriving it: Page mirrors mappage.Model's template half (module,
// channel_base, lang, items, pagination) and its cache-gate half (page_type
// "category", tags [home], route "/map", allowed_keys [page]) so the
// integrator can hand mappage.Model's JSON straight to this template. The
// cache gate and the VodPublic read adapter that feed mappage.Model stay in
// the server module; this slice only renders.
//
// Item mirrors mappage.Item exactly (id, name, updated_at) plus three optional
// enrichments (type_name, time_label, link) that v11's map/index.twig reads
// defensively with Twig's |default empty-string fallback. In v11 these three are empty for the map
// page (VodPublicService::formatListItem returns neither type_name nor a
// time/time_label field), so a faithful render shows only idx + name + link.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归 `templates/kanju/map/*.html`，
//     本模板尚未进入受信模板集，render.Render 以 "index.html" 查不到它。
//  2. 内部页面 API 需在 kanju 主题 /map、/:lang/map 命中 "miss" 时返回本包
//     Page 模型 JSON，并按主题分派到本包的 Render 入口。
//  3. /map、/:lang/map 的 HTTP 路由、cachegate（页型 category、HOME_TAG）
//     与 licence 接入由整合人串行接线；VodLister 生产适配器属 D02/D04。
package kanjumap

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed index.html
var pageFS embed.FS

// pageTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "index.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/map/*.html.
var pageTmpl = template.Must(template.ParseFS(pageFS, "index.html"))

// Defaults mirroring the v11 kanju zh-Hans i18n labels (widget/i18n.twig) and
// the mappage service constants (server/service/ssr/map/mappage.go). The page
// matrix currently only enables zh-Hans, so the fixed labels are faithful; a
// Lang field is still carried on the model for the <html lang> attribute.
const (
	// DefaultTitle is T.t('map_title', 'zh-Hans') — the v11 map page title.
	DefaultTitle = "站点地图"
	// DefaultRecent is T.t('map_recent', 'zh-Hans') — the h1 heading.
	DefaultRecent = "最近更新"
	// DefaultEmptyText is T.t('map_empty', 'zh-Hans') — the empty-list text.
	DefaultEmptyText = "暂无内容"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link aria-label.
	DefaultBackLabel = "返回"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultChannelBase is the constant channel_base for /map (Map::index).
	DefaultChannelBase = "/map"

	// PerPage mirrors mappage.PerPage (Map::PER_PAGE = 120): the fixed page
	// size of the HTML map page.
	PerPage = 120

	// PageCategory mirrors cachepolicy.PageCategory, the page type v11's /map
	// controller passes to PageCacheGate::remember (05-ssr.md A5: page type
	// "category", not "map").
	PageCategory = "category"
	// HomeTag mirrors mappage.HomeTag (PageCacheInvalidator::HOME_TAG): the
	// invalidation tag the map page shares with the home/listing pages.
	HomeTag = "home"
	// AllowedPageKeys mirrors mappage.AllowedKeys: the query-key whitelist that
	// survives into the map page's cache key.
	AllowedPageKeys = "page"
)

// Page is the typed model for the kanju map page first screen. It is a
// faithful superset of mappage.Model: the cache-gate half (PageType/Tags/
// Route/Lang/AllowedKeys) and the template half (Module/ChannelBase/Items/
// Pagination) share mappage.Model's JSON keys, so the integrator can pass the
// map service model through unchanged; the render-only fields (SiteName/Title/
// Recent/EmptyText/BackLabel/Canonical/Alternates) are added on top. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// Cache-gate metadata (mirror mappage.Model; consumed by the cache gate,
	// not rendered by this template).
	PageType    string   `json:"page_type,omitempty"`    // "category"
	Tags        []string `json:"tags,omitempty"`         // ["home"]
	Route       string   `json:"route,omitempty"`        // "/map"
	Lang        string   `json:"lang,omitempty"`         // html lang attribute
	AllowedKeys []string `json:"allowed_keys,omitempty"` // ["page"]

	// Template data (mirror mappage.Model).
	Module      string `json:"module,omitempty"`       // "map"
	ChannelBase string `json:"channel_base,omitempty"` // "/map"

	// Render-only fields (theme labels / SEO head), not in mappage.Model.
	SiteName  string `json:"site_name,omitempty"`  // title suffix " - {site.name}"
	Title     string `json:"title,omitempty"`      // map_title; empty → DefaultTitle
	Recent    string `json:"recent,omitempty"`     // map_recent; empty → DefaultRecent
	EmptyText string `json:"empty_text,omitempty"` // map_empty; empty → DefaultEmptyText
	BackLabel string `json:"back_label,omitempty"` // page_back; empty → DefaultBackLabel
	Canonical string `json:"canonical,omitempty"`  // canonical URL
	// Description/Keywords are the pre-resolved SEO meta values (v11
	// widget/seo_meta.twig falls back to site_config().description/.keywords,
	// meta_text-truncated by the page API before reaching this slice). Both are
	// omitted from the document when empty, exactly like the Twig non-empty
	// guard.
	Description string      `json:"description,omitempty"` // SEO meta description
	Keywords    string      `json:"keywords,omitempty"`    // SEO meta keywords
	Robots      string      `json:"robots,omitempty"`      // robots meta directive
	Alternates  []Alternate `json:"alternates,omitempty"`  // hreflang alternates

	Items      []Item     `json:"items,omitempty"`
	Pagination Pagination `json:"pagination,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one vod in the map list. ID/Name/UpdatedAt mirror mappage.Item (the
// map service model) exactly; TypeName/TimeLabel/Link are optional
// enrichments that v11's map/index.twig reads with Twig's |default
// empty-string fallback and that the v11 data path leaves empty.
type Item struct {
	ID        uint32    `json:"id"`         // mappage.Item.ID
	Name      string    `json:"name"`       // mappage.Item.Name
	UpdatedAt time.Time `json:"updated_at"` // mappage.Item.UpdatedAt (order=time desc sort key)

	TypeName  string `json:"type_name,omitempty"`  // optional enrich (v11 _type, empty in v11)
	TimeLabel string `json:"time_label,omitempty"` // optional enrich (v11 _time, empty in v11)
	Link      string `json:"link,omitempty"`       // optional explicit href (v11 it.link)
}

// Pagination mirrors mappage.Pagination {page, per_page, total, total_pages}.
// Zero-value Page/PerPage render their v11 `|default(1)` / `|default(120)`
// fallbacks.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Render executes the kanju map template into w.
func Render(w io.Writer, p Page) error {
	return pageTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (map_title).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// RecentOr returns Recent, falling back to DefaultRecent (map_recent).
func (p Page) RecentOr() string {
	if p.Recent != "" {
		return p.Recent
	}
	return DefaultRecent
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText (map_empty).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// BackLabelOr returns BackLabel, falling back to DefaultBackLabel (page_back).
func (p Page) BackLabelOr() string {
	if p.BackLabel != "" {
		return p.BackLabel
	}
	return DefaultBackLabel
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// BaseOr returns ChannelBase, falling back to DefaultChannelBase (/map).
func (p Page) BaseOr() string {
	if p.ChannelBase != "" {
		return p.ChannelBase
	}
	return DefaultChannelBase
}

// DocumentTitle returns the <title> text: "{{map_title}} - {{site.name}}"
// (v11 `{% block title %}{{ _title }} - {{ site.name }}{% endblock %}`). When
// SiteName is empty only the map title is returned.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Total returns the "共 N 部" count: pagination.total, falling back to the
// item count (v11 `_pg.total|default(_items|length)`).
func (p Page) Total() int {
	if p.Pagination.Total > 0 {
		return p.Pagination.Total
	}
	return len(p.Items)
}

// Index returns the 1-based display index of the i-th (0-based) item, matching
// v11 `loop.index + ((page - 1) * per_page)`: page 1 starts at 1, page 2 (per
// page 120) starts at 121.
func (p Page) Index(i int) int {
	page := p.Pagination.PageOr()
	perPage := p.Pagination.PerPageOr()
	return i + 1 + (page-1)*perPage
}

// PageHref returns the pager link target. v11 hardcodes `/map?page=N` (the
// language prefix is not carried into pagination links); ChannelBase defaults
// to /map, so this reproduces that literal exactly.
func (p Page) PageHref(n int) string {
	return p.BaseOr() + "?page=" + strconv.Itoa(n)
}

// Href returns the row link target (v11 `_href`): the explicit Link, else
// url_play(id,1,1) → /play/{id}/1/1.html, else "#".
func (it Item) Href() string {
	if it.Link != "" {
		return it.Link
	}
	if it.ID > 0 {
		return DefaultPlayURL(it.ID)
	}
	return "#"
}

// DefaultPlayURL returns the factory-default url_rule.play address for
// sid=1/nid=1: /play/{id}/1/1.html.
func DefaultPlayURL(id uint32) string {
	return "/play/" + strconv.FormatUint(uint64(id), 10) + "/1/1.html"
}

// PageOr returns the current page with v11's `|default(1)` fallback.
func (pg Pagination) PageOr() int {
	if pg.Page <= 0 {
		return 1
	}
	return pg.Page
}

// PerPageOr returns the per-page size with v11's `|default(120)` fallback.
func (pg Pagination) PerPageOr() int {
	if pg.PerPage <= 0 {
		return PerPage
	}
	return pg.PerPage
}

// TotalPagesOr returns the total pages with v11's `|default(1)` fallback.
func (pg Pagination) TotalPagesOr() int {
	if pg.TotalPages <= 0 {
		return 1
	}
	return pg.TotalPages
}

// HasPager reports whether the pager renders (v11 `total_pages|default(1) > 1`).
func (pg Pagination) HasPager() bool { return pg.TotalPagesOr() > 1 }

// HasPrev reports whether the prev button is enabled (v11 `_page > 1`).
func (pg Pagination) HasPrev() bool { return pg.PageOr() > 1 }

// PrevPage returns the previous page number.
func (pg Pagination) PrevPage() int { return pg.PageOr() - 1 }

// HasNext reports whether the next button is enabled (v11 `_page < _pages`).
func (pg Pagination) HasNext() bool { return pg.PageOr() < pg.TotalPagesOr() }

// NextPage returns the next page number.
func (pg Pagination) NextPage() int { return pg.PageOr() + 1 }
