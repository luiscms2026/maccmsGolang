package resolve

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagination"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// The synthetic home is the page served when the database is empty or the home
// list has no business data. Every field below is derived from a constant or
// the request's page number — never from the database — so the SSR can render
// a readable, navigable first screen with no business storage (F00 退出条件
// 「SSR 无 DB 权限仍显示合成首页」).
const (
	syntheticTitle       = "合成首页"
	syntheticDescription = "内部页面最小链路验证：标题、正文摘要、可达链接与页码均由请求合成，不依赖数据库。"
	syntheticRobots      = "noindex,follow"
)

// SyntheticHome builds the synthetic home Page model for path and page. The
// page number comes from the request query (pageFromQuery), never from a row
// count, so the pager is stable even with an empty database. The reachable
// links are route-rule URLs, not database rows.
//
// Template is "page.html", the only template currently registered in the SSR
// renderer's trusted set (render.Render's templates/*.html glob); the
// default/kanju/lulu theme dispatch is a separate pending slice.
func SyntheticHome(path string, page int) *Page {
	p := &Page{
		Template:    "page.html",
		Title:       syntheticTitle,
		Description: syntheticDescription,
		Robots:      syntheticRobots,
		Data: PageData{
			Items: []PageItem{
				{Title: "影片", URL: "/vod/1.html"},
				{Title: "分类", URL: "/type/1.html"},
				{Title: "文章", URL: "/art/1.html"},
			},
		},
	}
	if page > 1 {
		p.Data.Prev = seo.PagedCanonical(path, page-1)
	}
	return p
}

// pageFromQuery extracts the validated page number from the request query,
// defaulting to 1 and treating any invalid value as 1 (the v11 pre-clamp).
// It reuses the pagination slice's strict ParsePage rather than re-parsing.
func pageFromQuery(req Request) int {
	vals, ok := req.Query["page"]
	if !ok || len(vals) == 0 {
		return pagination.PageDefault
	}
	p, err := pagination.ParsePage(vals[0])
	if err != nil {
		return pagination.PageDefault
	}
	return p
}
