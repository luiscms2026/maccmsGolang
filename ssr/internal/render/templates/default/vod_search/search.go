// Package vodsearch implements the default theme (template.active = "default")
// vod search page (default/html/vod/search.twig) as a server-rendered,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed search page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/vod/search.twig + widget/search_meta.twig
// + layout/base.twig): the first screen — the "搜索到与…相关的 N 条结果" summary,
// the 按最新/按最热/按评分 sort links, the server-rendered result list
// (thumbnail, module label, name, remarks, score, updated-at and the detail
// link) and the page pager — is fully server-rendered. The 热播影视 rank rail
// and the 最新 fallback panel are emitted as empty server-side containers whose
// data-vod-rank / data-vod-latest hooks (plus the pager data-page-nav hints)
// the theme's inline script consumes later, so the first screen stays readable
// and navigable without JavaScript. The per-item type-label lookup stays in the
// theme script because the SSR page model carries no type-tree data.
//
// The result item reuses the shared ssr/internal/page.Item model (Title = the
// result name, URL = the primary link) and only adds the search-specific
// display fields, so no shared model is modified.
package vodsearch

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// SearchPage is the typed model for the default theme vod search page first
// screen. Every field that reaches the browser is escaped contextually by
// html/template. The shell SEO fields (Title/Keywords/Description/Canonical/
// Robots/Lang) mirror ssr/internal/page.Model's SEO semantics and are produced
// by the frontend internal page API (POST /internal/v1/pages/resolve) on a
// "miss"; this package never talks to business storage itself.
type SearchPage struct {
	// SiteName is the brand/site name used as the <title> fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title> (v11 title_search_wd「搜索：{wd}」+ site.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/search_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 seo_search_desc).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Alternates are the hreflang alternate links for every enabled language
	// (v11 page.alternates, rendered by layout/base.twig). Empty omits the tags.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Keyword is the submitted search term (v11 wd), rendered escaped in the
	// "搜索到与…相关的" summary.
	Keyword string `json:"keyword,omitempty"`
	// Total is the total number of matching results (v11 pagination.total).
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page number.
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages); the
	// pager renders only when it is greater than 1.
	TotalPages int `json:"total_pages,omitempty"`
	// By is the active sort key: "time", "hits" or "score" (v11 by).
	By string `json:"by,omitempty"`
	// Sort holds the three ready-made sort URLs built by the internal page API.
	Sort SortLinks `json:"sort,omitempty"`

	// Items are the server-rendered search results (v11 fragment block).
	Items []SearchItem `json:"items,omitempty"`
	// Prev is the ready-made previous-page URL (mirrors page.Data.Prev).
	Prev string `json:"prev,omitempty"`
	// Next is the ready-made next-page URL (mirrors page.Data.Next).
	Next string `json:"next,omitempty"`
}

// CurrentBy returns the active sort key, defaulting to "time" — the faithful
// translation of v11's `by|default(”) ?: 'time'`.
func (p SearchPage) CurrentBy() string {
	if p.By == "" {
		return "time"
	}
	return p.By
}

// SortLinks holds the three ready-made sort URLs built by the internal page API
// from the current keyword/module plus the requested by value (v11
// `_sort_q|merge({by: ...})|url_encode`).
type SortLinks struct {
	Time  string `json:"time,omitempty"`
	Hits  string `json:"hits,omitempty"`
	Score string `json:"score,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// SearchItem is one server-rendered search result. It reuses the shared
// ssr/internal/page.Item model (Title = result name, URL = primary link) and
// adds the search-specific display fields.
type SearchItem struct {
	page.Item
	// Module is the v11 item.module key (vod/art/manga/topic/actor/role/website).
	Module string `json:"module,omitempty"`
	// ModuleLabel is the resolved human label (影片/文章/漫画/…); empty falls
	// back to "资源" (v11 module_labels[item.module]|default('资源')).
	ModuleLabel string `json:"module_label,omitempty"`
	// Remarks is the 状态 text (v11 item.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Score is the numeric rating; a value <= 0 renders "暂无" (v11 item.score).
	Score float64 `json:"score,omitempty"`
	// UpdatedAt is the pre-formatted 更新 text (v11 friendly_date_i18n).
	UpdatedAt string `json:"updated_at,omitempty"`
	// Thumb is the thumbnail image URL (v11 pic_thumb|default(pic)).
	Thumb string `json:"thumb,omitempty"`
	// DetailURL is the 详细信息 link (v11 url_vod/url_art/url_manga).
	DetailURL string `json:"detail_url,omitempty"`
}

// Render executes the default theme vod search template into w.
func Render(w io.Writer, p SearchPage) error {
	return searchTmpl.Execute(w, p)
}
