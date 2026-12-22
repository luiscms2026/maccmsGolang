// Package vodshow renders the default theme's /vod/show page — the site-wide
// movie filter list (全站影片筛选列表, v10 `vod/show`, issue #1563) — as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/default/html/vod/show.twig): that template extends
// type/index.twig's channel_base branch — the same list, filter and pager,
// only the title changes to maccms.seo.vod.name. The data is a virtual
// category row (type id=0) with the same channel fields. This package is a
// self-contained feature slice: it owns the typed page model, the embedded
// html/template and a same-package Render entrypoint, and it reuses the shared
// first-screen list/pager model (page.Data / page.Item) for the item grid and
// pager so it does not invent a parallel item type.
//
// The full v11 channel page also ships a JS-driven filter drawer, tag wall,
// lazy-loaded posters and paging-jump scripts. Those are progressive
// enhancement and are intentionally absent here: the first screen (title, SEO
// metadata, the movie name/heading, the server-rendered item grid, the empty
// state, the load-failure error state and the no-JS pager) stays readable
// without any <script>, and every model field is escaped contextually by
// html/template.
//
// The directory is named "default/vod_show" (mirroring the theme id and page
// id), but "default" is a Go reserved keyword, so the package is named vodshow
// (the lulu sibling theme uses package lulu; the default home uses
// defaulttheme).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/vod_show/*`，
//     因此本模板尚未进入受信模板集，`render.Render` 查不到它。
//  2. 前台内部页面 API 命中 /vod/show 的 "miss" 时，须返回本包的 ShowPage
//     形状（title/type_name/keywords/total/page/total_pages + data.items/prev/
//     next），并由整合人把该页型分派到本包 Render；page.Model 当前只有
//     title/description/canonical/robots/data，不含 keywords/type_name，故本页
//     需扩展契约后才能由 render.Render 直接覆盖。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由整合人把本包 Render 接入页面分派（无需改动本包）。
package vodshow

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed show.html
var showFS embed.FS

var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// ShowPage is the typed model for the default theme /vod/show first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type ShowPage struct {
	// Title is the document <title> (v11: maccms.seo.vod.name + optional
	// "第N页" suffix + site.name, resolved by the internal page API).
	Title string `json:"title"`
	// Description is the SEO meta description (v11 type.seo_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 type.seo_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Error is the server-rendered load-failure message (v11 string_load_err,
	// "加载失败，请稍后重试"). When non-empty the template renders the error
	// state instead of the item grid or the empty placeholder; the message is
	// escaped contextually by html/template.
	Error string `json:"error,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// TypeName is the SEO name of the 影片 (movie) virtual channel
	// (v11 maccms.seo.vod.name), rendered as the visible page heading.
	TypeName string `json:"type_name,omitempty"`
	// Total is the matched movie count (v11 pagination.total), rendered as
	// "共有 N 个影片" when greater than zero.
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page number (v11 pagination.page).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages).
	TotalPages int `json:"total_pages,omitempty"`

	// Data reuses the shared first-screen list + pager model (page.Data):
	// Items carries the server-rendered movie grid (Title -> link), and
	// Prev/Next carry the no-JS pager hrefs.
	Data page.Data `json:"data"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// CurrentPage returns the resolved 1-based page number, treating any value
// less than 1 (unset/zero) as page 1, matching v11's `pagination.page ?? 1`.
func (p ShowPage) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// Render executes the default theme /vod/show template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}
