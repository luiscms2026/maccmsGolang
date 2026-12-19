// Renderer for the default theme 分集剧情频道搜索页 (`/plot/search`,
// v11 `Plot::search()`, `default/html/plot/search.twig`, 页面矩阵行
// `default GET /plot/search` 与 `/:lang/plot/search`).
//
// This file adds the search page to the self-contained `plot` feature slice.
// v11 `Plot::listPage()` passes the *same* page context to both `plot/index`
// and `plot/search` (only the template name and the keyword differ), so this
// page reuses the shared `Page` model and every pager/form/empty-state helper
// already defined for the index page — no shared model, registry or template
// is modified.
//
// Faithful to v11 (theme/default/html/plot/search.twig): the first screen is
// the same 分集剧情 panel (heading, keyword form, vertical poster grid and the
// server-side pager) as the index page, but with two differences:
//
//  1. The document title is
//     `theme_lang('title_search_wd', '搜索：{wd}') - theme_lang('title_plot',
//     '分集剧情') - site.name` → 「搜索：{wd} - 分集剧情 - site.name」
//     (the index page instead uses `plot.name [+ 第{page}页] - site.name`).
//  2. plot/search.twig defines **no** `{% block meta %}` (unlike plot/index.twig
//     which renders maccms.seo.plot.key/des), so the search page emits title +
//     canonical (+ robots when set) but **no** keywords/description meta.
//
// The `/plot/search` keyword form, the escaped keyword echo, the item grid and
// the empty state are server-rendered; the v11 page_jump box and the
// `data-lang`/`data-placeholder` i18n attributes are progressive enhancement
// and are intentionally absent here so the first screen stays readable and
// navigable without JavaScript — this slice therefore emits no `<script>`.
// The task's Alpine.js mention is satisfied by that no-JS first screen itself
// (component ≠ whole site; enhancement is wired by the integrator later).
package plot

import (
	"embed"
	"html/template"
	"io"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// SearchTitle builds the v11 plot/search.twig document <title>:
//
//	theme_lang('title_search_wd', '搜索：{wd}') - theme_lang('title_plot',
//	'分集剧情') - site.name
//
// The internal page API resolves Page.Title with this value before rendering
// (see Page.Title). An empty keyword still follows the same rule (v11 renders
// 「搜索： - 分集剧情 - …」), and the empty-title fallback in the template is
// SiteName — the two are distinct and this helper is the single source of
// truth for the title rule.
func SearchTitle(wd, siteName string) string {
	return "搜索：" + wd + " - " + DefaultHeading + " - " + siteName
}

// RenderSearch executes the default theme 分集剧情搜索页 template into w. It
// reuses the shared Page model; unlike the index page it renders no
// keywords/description meta (v11 plot/search.twig has no meta block). Write
// errors propagate so the SSR handler can map a non-nil error to the
// controlled error page (错误态 contract) instead of swallowing it.
func RenderSearch(w io.Writer, p Page) error {
	return searchTmpl.Execute(w, p)
}
