// Package vodindex renders the default theme 影片首页（全站影片筛选列表，
// `/vod`，v11 中与 `/vod/show` 共用同一套筛选外壳，仅标题不同）as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model against
// templates/*.html), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/vod/index.twig + widget/vod_box.twig +
// widget/type_paging.twig): the first screen — document shell, SEO metadata
// (maccms.seo.vod.name/key/des resolved into the title/keywords/description),
// the video grid and the server-side pager — is fully server-rendered and does
// not need JavaScript to be readable or navigable.
//
// Progressive enhancement (the v11 jQuery filter-collapse toggle and the
// lazy-load loading/error/empty state machine) is reproduced as Alpine.js: the
// root catalog carries an x-data state ({collapsed, loading, error}), the
// filter toggle flips collapsed with @click and the loading/error panels are
// x-cloak-hidden server-rendered elements that Alpine reveals via x-show. The
// filter form itself (v11 widget/type_filter_head.twig + type_filter.twig +
// tagwall.twig) and the lazy-loaded poster are separate widgets and are
// deliberately out of scope here — only the drawer container is reserved.
// Alpine is loaded as a deferred external script ("defer src"), so a raw HTTP
// or script-disabled browser still gets the full server-rendered first screen.
//
// The v11 title rule is `seo.vod.name [+ " - 第{page}页"] - site.name`; the
// internal page API resolves it into Title. When Title is empty the template
// falls back to SiteName, mirroring the sibling home slices.
package vodindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed vod_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "vod_index.html"))

// IndexPage is the typed model for the default theme 影片首页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type IndexPage struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// maccms.seo.vod.name [+ " - 第{page}页"] - site.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo.vod.key).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo.vod.des).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Page is the current 1-based page number (v11 pagination.page).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages).
	TotalPages int `json:"total_pages,omitempty"`
	// PageBase is the pagination base URL (v11 channel_base, e.g. "/vod").
	// Page URLs are built as PageBase + "?page=N" — the no-JS server-side
	// fallback; filter parameters are re-applied by the theme's pager script.
	PageBase string `json:"page_base,omitempty"`

	// Items is the server-rendered video grid (v11 `items` + widget/vod_box).
	Items []page.Item `json:"items,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// CurrentPage returns the 1-based current page, defaulting to 1.
func (p IndexPage) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// Total returns the total page count, defaulting to 1 so a pager never renders
// for a page with no pagination data.
func (p IndexPage) Total() int {
	if p.TotalPages < 1 {
		return 1
	}
	return p.TotalPages
}

// HasPager reports whether the pager must render (more than one page).
func (p IndexPage) HasPager() bool { return p.Total() > 1 }

// HasPrev reports whether a previous page exists.
func (p IndexPage) HasPrev() bool { return p.CurrentPage() > 1 }

// HasNext reports whether a next page exists.
func (p IndexPage) HasNext() bool { return p.CurrentPage() < p.Total() }

// pageBase returns the pagination base URL, defaulting to "/vod".
func (p IndexPage) pageBase() string {
	if p.PageBase == "" {
		return "/vod"
	}
	return p.PageBase
}

// pageURL builds the no-JS page URL for page n (v11 type_paging fallback href).
func (p IndexPage) pageURL(n int) string {
	return p.pageBase() + "?page=" + strconv.Itoa(n)
}

// FirstURL is the link to page 1.
func (p IndexPage) FirstURL() string { return p.pageURL(1) }

// LastURL is the link to the last page.
func (p IndexPage) LastURL() string { return p.pageURL(p.Total()) }

// PrevURL is the link to the previous page (clamped to 1).
func (p IndexPage) PrevURL() string {
	cur := p.CurrentPage()
	if cur > 1 {
		return p.pageURL(cur - 1)
	}
	return p.pageURL(1)
}

// NextURL is the link to the next page (clamped to the last page).
func (p IndexPage) NextURL() string {
	cur := p.CurrentPage()
	if cur < p.Total() {
		return p.pageURL(cur + 1)
	}
	return p.pageURL(p.Total())
}

// PageURL returns the no-JS page URL for page n.
func (p IndexPage) PageURL(n int) string { return p.pageURL(n) }

// PageNumbers returns the window of page numbers shown by the pager, faithful
// to v11 type_paging (`_first = max(1, cur-2)`, `_last = min(total, cur+2)`).
// It is empty when there is nothing to page.
func (p IndexPage) PageNumbers() []int {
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
func (p IndexPage) ShowLeadingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[0] > 1
}

// ShowTrailingEllipsis reports whether a trailing "…" must be rendered after
// the page window (v11 `_last < _total`).
func (p IndexPage) ShowTrailingEllipsis() bool {
	nums := p.PageNumbers()
	return len(nums) > 0 && nums[len(nums)-1] < p.Total()
}

// Render executes the default theme 影片首页 template into w.
func Render(w io.Writer, p IndexPage) error {
	return indexTmpl.Execute(w, p)
}
