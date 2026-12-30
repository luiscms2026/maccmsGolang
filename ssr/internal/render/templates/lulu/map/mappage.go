// Package mappage renders the lulu (噜噜视频) theme HTML map page
// (v11 theme/lulu/html/map/index.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed map-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme/page — that wiring is pending integration (待联调).
//
// The data half of the page is already implemented by the server map service
// (server/service/ssr/map/mappage.go). This slice reuses that model's shape
// one-for-one: Item{ID, Name, UpdatedAt} and Pagination{Page, PerPage, Total,
// TotalPages} carry the same field names as mappage.Item / mappage.Pagination,
// and Module / ChannelBase mirror mappage.Model.Module /
// mappage.Model.ChannelBase, so the integrator can map a built model straight
// into this Page. The fixed page contract — updated_at descending, 120 per
// page, page type "category" and the HOME_TAG invalidation tag — lives in the
// map service, not here; this slice only renders whatever ordered list it is
// handed.
//
// Faithful to v11 theme/lulu/html/map/index.twig (+ widget/icon.twig +
// widget/browse_pager.twig + layout/base.twig document-shell essentials): the
// first screen (back bar, "站点地图" bar title, "最近更新" heading, the
// "共 N 部" total, the ordered listing with per-row index/name/type/time and
// the server-rendered pager) is fully server-rendered. The pager's jump input
// and any lazy-loading scripts are progressive enhancement: the jump controls
// render as server-side markup (v11 browse_pager.twig) but only act with
// JavaScript, so the first screen stays readable and navigable without it.
//
// Row links follow v11 map/index.twig: a row with an id whose type is a series
// type links to /series/:id; any other id links to url_play(id,1,1) (the
// default url_rule /play/{id}/1/1.html); a row with no id falls back to its
// pre-resolved link (it.link), and only a row with neither link nor id falls
// back to "#". The pager links are v11-hardcoded to /map?page=N
// (map/index.twig page_url '/map?page=PAGELINK'), so a lang-prefixed
// /:lang/map page keeps pointing its pager at /map?page=N exactly like v11.
package mappage

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Fixed page constants mirroring v11 app/web/controller/Map.php and the
// server map service (server/service/ssr/map/mappage.go).
const (
	// PerPage is the fixed page size of the HTML map page (Map::PER_PAGE = 120).
	PerPage = 120

	// DefaultBase is the canonical map page base (mappage.Route = "/map"),
	// the v11 page_url base the pager links are built from.
	DefaultBase = "/map"

	// DefaultModule mirrors mappage.Model.Module ("map").
	DefaultModule = "map"

	// pagingHalf is the v11 browse_pager.twig page window half
	// (mac_paging({half: 5}) → PageBuilderMacPaging::pageParam(..., 5)).
	pagingHalf = 5
)

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang      = "zh-Hans"
	defaultMapTitle  = "站点地图" // v11 i18n map_title
	defaultRecent    = "最近更新" // v11 i18n map_recent
	defaultEmptyText = "暂无内容" // v11 i18n map_empty
	defaultPageNum   = 1
)

// Page is the typed model for the lulu map page first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// The Items/Pagination/Module/ChannelBase fields reuse the server map service
// model's shape one-for-one; the remaining fields are the document shell and
// the lulu display extras the map service model does not carry (SEO metadata,
// i18n labels, series-type ids and the live tabbar switch).
type Page struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocTitle falls back to
	// "{MapTitle} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// MapTitle is the back-bar title and the <title> seed (v11 map_title,
	// zh-Hans "站点地图"); empty defaults to "站点地图".
	MapTitle string `json:"map_title,omitempty"`
	// RecentTitle is the in-page heading (v11 map_recent, zh-Hans "最近更新");
	// empty defaults to "最近更新".
	RecentTitle string `json:"recent_title,omitempty"`
	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 map_empty).
	EmptyText string `json:"empty_text,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose rows link to /series/:id instead of /play/:id/1/1.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Module mirrors mappage.Model.Module ("map").
	Module string `json:"module,omitempty"`
	// ChannelBase mirrors mappage.Model.ChannelBase ("/map"). v11 passes
	// channel_base='/map' to the renderer but map/index.twig hardcodes the
	// back link "/" and the pager page_url '/map?page=PAGELINK'; this slice
	// reproduces those hardcoded values and keeps ChannelBase only for
	// model-shape parity with the map service.
	ChannelBase string `json:"channel_base,omitempty"`

	// Items are the map listing rows, newest-update first (order=time). The
	// ordering is the map service's responsibility; this slice renders them
	// in the order given.
	Items []Item `json:"items,omitempty"`

	// Pagination is the page metadata (v11 pagination), reusing the map
	// service Pagination shape.
	Pagination Pagination `json:"pagination"`

	// LiveEnabled controls the 直播 entry in the bottom tabbar (issue #2322).
	// A nil pointer means "not configured" and, matching the Twig guard
	// "lulu_live_enabled is not defined or lulu_live_enabled", the entry is
	// shown.
	LiveEnabled *bool `json:"live_enabled,omitempty"`
}

// Item is one row in the map listing. ID/Name/UpdatedAt reuse the server map
// service Item shape one-for-one (mappage.Item); the remaining fields are the
// richer display shape the public-vod read adapter maps onto the row at the
// boundary (v11 map/index.twig).
type Item struct {
	ResolvedURL string    `json:"-"`
	ID          uint32    `json:"id"`
	Name        string    `json:"name"`
	UpdatedAt   time.Time `json:"updated_at"`
	// TypeID selects the /series/:id derivation (v11 it.type_id). 0 means the
	// row is not a series type.
	TypeID int64 `json:"type_id,omitempty"`
	// TypeName is the category display name (v11 it.type.name / type_name).
	TypeName string `json:"type_name,omitempty"`
	// TimeLabel is the pre-formatted friendly update time (v11 it.time_label
	// / it.time). The <time> element is omitted when empty.
	TimeLabel string `json:"time_label,omitempty"`
	// Link is the pre-resolved row URL (v11 it.link). v11 only consults it
	// when the row has no id: a row with an id always links via the id
	// derivation (/series/:id or url_play(id,1,1)).
	Link string `json:"link,omitempty"`
}

// Pagination is the map page metadata, reusing the server map service
// Pagination shape one-for-one (page/per_page/total/total_pages).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// DocTitle builds the document <title> (v11 "{map_title} - {_doc_site}").
// An explicit Title wins; otherwise the map title is joined with SiteName.
// v11's title block always emits the " - " separator (even when the site name
// is empty), so the empty-site-name case yields "{MapTitle} - " verbatim.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	mt := p.MapTitle
	if mt == "" {
		mt = defaultMapTitle
	}
	return mt + " - " + p.SiteName
}

// ItemHref returns the row link (v11 map/index.twig):
//
//	if id > 0 and the row's type is a series type → /series/{id};
//	else if id > 0 → url_play(id,1,1) (default url_rule /play/{id}/1/1.html);
//	else → it.link (or "#" when empty).
//
// v11 derives the href from the id first and only consults it.link when the
// row has no id, so a pre-resolved link never wins over an id.
func (p Page) ItemHref(it Item) string {
	if it.ResolvedURL != "" {
		return it.ResolvedURL
	}
	if it.ID > 0 {
		if p.hasSeriesType(it.TypeID) {
			return fmt.Sprintf("/series/%d", it.ID)
		}
		return fmt.Sprintf("/play/%d/1/1.html", it.ID)
	}
	if it.Link != "" {
		return it.Link
	}
	return "#"
}

// Idx returns the 1-based global row index for the i-th (0-based) item:
// loop.index + (page-1)*per_page (v11 map/index.twig). With PerPage=120 the
// second page starts at 121.
func (p Page) Idx(i int) int {
	page := p.Pagination.Page
	if page < 1 {
		page = 1
	}
	per := p.Pagination.PerPage
	if per <= 0 {
		per = PerPage
	}
	return i + 1 + (page-1)*per
}

// TotalCount returns the "共 N 部" count. v11 computes
// `pagination.total|default(items|length)` and pagination.total is always set
// by Map.php (paginationOf($result)), so it is always the real total — 0 for
// an empty database — and the item-count fallback never triggers.
func (p Page) TotalCount() int {
	return p.Pagination.Total
}

// PagerURL returns the page link for the pager (v11 map/index.twig hardcodes
// page_url '/map?page=PAGELINK' → mac_url_page → '/map?page=N').
func (p Page) PagerURL(n int) string {
	return "/map?page=" + strconv.Itoa(n)
}

// LiveShown reports whether the 直播 tabbar entry must be rendered. A nil
// LiveEnabled means "not configured" and defaults to shown, matching the v11
// live_enabled default of true.
func (p Page) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

func (p Page) hasSeriesType(tid int64) bool {
	if tid <= 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == tid {
			return true
		}
	}
	return false
}

// HasPages reports whether the pager must render (more than one page).
func (p Pagination) HasPages() bool { return p.TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1.
func (p Pagination) PrevPage() int {
	if p.Page > 1 {
		return p.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pagination) NextPage() int {
	if p.Page < p.TotalPages {
		return p.Page + 1
	}
	return p.TotalPages
}

// Window returns the page-number window shown by the pager, mirroring v11
// PageBuilderMacPaging::pageParam(total, limit=1, page, pageurl, half=5) as
// called by browse_pager.twig mac_paging({half: 5}):
//
//	total <= 5        → 1..total
//	cur  <= 2         → 1..5
//	cur  >  total-5   → (total-5)..total
//	otherwise         → (cur-2)..(cur+2)
//
// browse_pager.twig then renders a "1"/"…" prefix and an "…"/"total" suffix
// around this window (see WindowMin/WindowMax and the Show* helpers below).
func (p Pagination) Window() []int {
	total := p.TotalPages
	if total < 1 {
		return nil
	}
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}

	if total <= pagingHalf {
		out := make([]int, 0, total)
		for i := 1; i <= total; i++ {
			out = append(out, i)
		}
		return out
	}

	left := pagingHalf / 2
	right := total - pagingHalf
	var first, last int
	switch {
	case cur <= left:
		first, last = 1, pagingHalf
	case cur > right:
		first, last = right, total
	default:
		first, last = cur-left, cur+left
	}
	if last < first {
		last = first
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// WindowMin returns the smallest page number in the window (v11
// page_num_min), or 1 when the window is empty.
func (p Pagination) WindowMin() int {
	w := p.Window()
	if len(w) == 0 {
		return 1
	}
	return w[0]
}

// WindowMax returns the largest page number in the window (v11
// page_num_max), or 1 when the window is empty.
func (p Pagination) WindowMax() int {
	w := p.Window()
	if len(w) == 0 {
		return 1
	}
	return w[len(w)-1]
}

// ShowFirstPage reports whether a "1" link precedes the window
// (v11 page_num_min > 1).
func (p Pagination) ShowFirstPage() bool { return p.WindowMin() > 1 }

// ShowFirstEllipsis reports whether a "…" separates the leading "1" link from
// the window (v11 page_num_min > 2).
func (p Pagination) ShowFirstEllipsis() bool { return p.WindowMin() > 2 }

// ShowLastPage reports whether a "total" link follows the window
// (v11 page_num_max < total).
func (p Pagination) ShowLastPage() bool { return p.WindowMax() < p.TotalPages }

// ShowLastEllipsis reports whether a "…" separates the window from the
// trailing "total" link (v11 page_num_max < total-1).
func (p Pagination) ShowLastEllipsis() bool { return p.WindowMax() < p.TotalPages-1 }

// Render executes the lulu map page template into w. Defaults are applied to
// a local copy (language, map/recent/empty labels, base, module, page size
// and page bounds) so the embedded template can read fields directly without
// mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.MapTitle == "" {
		p.MapTitle = defaultMapTitle
	}
	if p.RecentTitle == "" {
		p.RecentTitle = defaultRecent
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	if p.ChannelBase == "" {
		p.ChannelBase = DefaultBase
	}
	if p.Module == "" {
		p.Module = DefaultModule
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = defaultPageNum
	}
	if p.Pagination.PerPage <= 0 {
		p.Pagination.PerPage = PerPage
	}
	if p.Pagination.TotalPages < 1 {
		p.Pagination.TotalPages = 1
	}
	return indexTmpl.Execute(w, p)
}
