// Package mappage renders the default theme HTML map page (/map and
// /:lang/map) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed map page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/map/index.twig + widget/vod_box.twig +
// widget/type_paging.twig): the first screen — document title
// (title_map「网站地图」- site.name), the "最近更新 / 最近 N 个更新" heading,
// the vod poster grid (vod_box variant "show", one entry per vod) and the
// server-side pager (channel_base "/map", "?page=N") — is fully
// server-rendered. The theme's lazy-loaded poster, hover detail card, serial
// badge and pager jump box are progressive enhancement driven by JavaScript
// and are intentionally absent here so the first screen stays readable and
// navigable without JavaScript.
//
// SEO metadata follows the sibling default-theme slices (type_index,
// vod_index): Description/Keywords/Robots are rendered only when set, so an
// empty description (the v11 map page carries none) omits the tag verbatim
// instead of emitting an empty <meta>. A non-empty Error renders a no-JS,
// escaped error state in place of the listing and the pager; v11 map/index has
// no error branch (build failures surface as HTTP status), so this is a
// Go-side extension for the integrator to degrade to a readable page.
//
// The model reuses the server-side map service model (S0504
// server/service/ssr/map mappage.Model): Module, ChannelBase and Pagination
// mirror its field names and values (PerPage=120, Module="map",
// ChannelBase="/map", pagination page/per_page/total/total_pages), and Item
// carries its ID/Name/UpdatedAt identity. Because the SSR module and the
// server module are separate Go modules, this package re-declares the
// render-half of that model instead of importing it; the integrator maps
// mappage.Model (plus the URL/Thumb/Remarks/Sub card fields the v11 vod_box
// needs) straight into Page. Ordering (updated_at desc) and the 120-per-page
// window are the service's responsibility; the template renders the list in
// the order it receives.
package mappage

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

// PerPage, Module and ChannelBase mirror the server-side map service model
// (S0504 server/service/ssr/map/mappage.go): the fixed page size of /map is
// 120 (v11 Map::PER_PAGE = 120) and the page renders as module "map" with
// pager base "/map" (v11 Map::index channel_base).
const (
	PerPage     = 120
	Module      = "map"
	ChannelBase = "/map"
)

//go:embed index.html
var mapFS embed.FS

var mapTmpl = template.Must(template.ParseFS(mapFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// ResolvesPageContext::pageContext for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one vod in the map list. It reuses the server-side map model's item
// identity (ID/Name/UpdatedAt, S0504 mappage.Item) and adds the fields the v11
// vod_box.twig card needs for a server-side poster: URL link target, Thumb
// poster, Remarks status badge and Sub subtitle.
type Item struct {
	// ID is the vod id (S0504 mappage.Item.ID).
	ID uint32 `json:"id"`
	// Name is the vod display name / link text (S0504 mappage.Item.Name).
	Name string `json:"name"`
	// UpdatedAt is the pre-formatted update time (S0504 mappage.Item carries
	// time.Time; the render slice carries the formatted string, like the
	// sibling type_index/vod_search slices). The v11 vod_box card does not
	// display an update-time line, but the field is kept so the integrator can
	// map mappage.Item losslessly and pages can opt into showing it.
	UpdatedAt string `json:"updated_at,omitempty"`
	// URL is the detail/play link target (v11 url_vod(item.id) or
	// theme('playlink').btn ? url_play(...)). Supplied by the internal page API.
	URL string `json:"url,omitempty"`
	// Thumb is the poster / cover image URL (v11 pic_thumb|default(pic)).
	Thumb string `json:"thumb,omitempty"`
	// Remarks is the poster status badge text (v11 pic_text).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the vod subtitle (v11 vod_box sub).
	Sub string `json:"sub,omitempty"`
}

// Pagination is the map page pagination (v11 pagination), mirroring the
// server-side map model (S0504 mappage.Pagination).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Page is the typed model for the default theme map page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the document <title> suffix and header brand.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11 title_map「网站地图」- site.name).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo des). The v11 map
	// page carries none, so this is empty in practice and the <meta> is omitted;
	// the field exists so the integrator can pass a site-wide SEO description
	// without the slice inventing one.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo key); omitted when empty.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, PagedCanonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive; omitted when empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Module mirrors the server-side map model (v11 module = "map").
	Module string `json:"module,omitempty"`
	// ChannelBase mirrors the server-side map model (v11 channel_base = "/map");
	// the pager builds page URLs as ChannelBase + "?page=N".
	ChannelBase string `json:"channel_base,omitempty"`

	// Items is the server-rendered vod grid (v11 items + widget/vod_box).
	Items []Item `json:"items,omitempty"`
	// Pagination is the map page pagination (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`

	// Error is an optional pre-resolved error message. When non-empty the
	// template renders a no-JS, escaped error state instead of the listing and
	// the pager. v11 map/index has no error branch (build failures surface as
	// HTTP status via Map.php), so this is a Go-side extension: the integrator
	// sets it when mappage.Service.Build fails and the page should still return
	// a readable document rather than a blank body. Empty renders the listing.
	Error string `json:"error,omitempty"`
}

// CurrentPage returns the 1-based current page, defaulting to 1.
func (p Page) CurrentPage() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// Total returns the total page count, defaulting to 1 so a pager never renders
// for a page with no pagination data (v11 type_paging _total = 0).
func (p Page) Total() int {
	if p.Pagination.TotalPages < 1 {
		return 1
	}
	return p.Pagination.TotalPages
}

// HasPager reports whether the pager must render (more than one page).
func (p Page) HasPager() bool { return p.Total() > 1 }

// base returns the pagination base URL, defaulting to ChannelBase ("/map").
func (p Page) base() string {
	if p.ChannelBase == "" {
		return ChannelBase
	}
	return p.ChannelBase
}

// pageURL builds the no-JS page URL for page n (v11 type_paging fallback href).
func (p Page) pageURL(n int) string {
	return p.base() + "?page=" + strconv.Itoa(n)
}

// FirstURL is the link to page 1.
func (p Page) FirstURL() string { return p.pageURL(1) }

// LastURL is the link to the last page.
func (p Page) LastURL() string { return p.pageURL(p.Total()) }

// PrevURL is the link to the previous page (clamped to 1).
func (p Page) PrevURL() string {
	cur := p.CurrentPage()
	if cur > 1 {
		return p.pageURL(cur - 1)
	}
	return p.pageURL(1)
}

// NextURL is the link to the next page (clamped to the last page).
func (p Page) NextURL() string {
	cur := p.CurrentPage()
	if cur < p.Total() {
		return p.pageURL(cur + 1)
	}
	return p.pageURL(p.Total())
}

// PageURL returns the no-JS page URL for page n.
func (p Page) PageURL(n int) string { return p.pageURL(n) }

// PageNumbers returns the window of page numbers shown by the pager, faithful
// to v11 type_paging (`_first = max(1, cur-2)`, `_last = min(total, cur+2)`).
// It is empty when there is nothing to page.
func (p Page) PageNumbers() []int {
	total := p.Total()
	if total <= 1 {
		return nil
	}
	cur := p.CurrentPage()
	first := cur - 2
	if first < 1 {
		first = 1
	}
	last := cur + 2
	if last > total {
		last = total
	}
	nums := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		nums = append(nums, n)
	}
	return nums
}

// ShowLeadingEllipsis reports whether a leading "…" must be rendered before
// the page window (v11 `_cur > 3 and _first > 1`).
func (p Page) ShowLeadingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[0] > 1
}

// ShowTrailingEllipsis reports whether a trailing "…" must be rendered after
// the page window (v11 `_last < _total`).
func (p Page) ShowTrailingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[len(nums)-1] < p.Total()
}

// Render executes the default theme map page template into w.
func Render(w io.Writer, p Page) error {
	return mapTmpl.Execute(w, p)
}
