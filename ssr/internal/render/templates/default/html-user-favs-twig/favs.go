// Package userfavs renders the default theme 会员中心「我的收藏」(my favorites)
// page — the server-rendered first screen of the login-gated GET /user/favs —
// as an independent Go html/template page that carries the member's favorite
// rows as the `data-records-json` island, exactly like v11
// theme/default/html/user/favs.twig.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/favs.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserRecords.php:47
// favs() which reads UserRecordService::list(type=2)): the first screen — the
// document shell, the resolved title (我的收藏 - site.name), the member-center
// shell, the mobile back-to-member-center header with the 清空 button, the
// `data-mac-user-ulog` mount (data-api-base/data-ulog-del-ico/data-ulog-type=
// 2/data-page=favs/data-is-guest=0/data-url-login), the mid filter tabs
// (全部/视频/文章/专题/漫画), the bulk action bar (全选/反选/删除/清空), the
// empty `data__list` list, the `data-records-json` island, the 加载中~ loading
// hint and the server-side member pager with the `mid` query preserved — is
// fully server-rendered. The per-row favorite list itself, the select/delete/
// clear actions, the mid tab switch and the checkbox toggles are progressive
// enhancement driven by user-records-api.js and are intentionally inert here
// (empty <ul class="data__list">), exactly matching v11's SSR output.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), and /user/favs is a
//     per-user private list, so this package performs no cache read/write.
//
// Escaping contract: the `data-records-json` island is built with encoding/json
// (which HTML-escapes < > & to \u003c/\u003e/\u0026) and marked template.JS so
// html/template does not re-escape it inside the script island — no record
// string can break out of the island via "</script>". Every other field (title,
// site name, nav labels/URLs) is escaped contextually by html/template,
// including neutralising unsafe URL schemes such as javascript:.
//
// The v11 `data-lang="..."` i18n keys are omitted here: this slice is the
// zh-Hans first screen (D1b 先做 zh-Hans) and renders the default text directly,
// the same convention as the sibling member slices (user/user_comment/user_gbook/
// user_dynamics). The `data-mid` tab attributes and the `data-mac-user-ulog`/
// `data-records-json` functional attributes are preserved verbatim because the
// theme script reads them.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/favs 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）—— 不在本切片，由整合人在 SSR 路由/守卫层
//     接线（依赖 08-member 身份）。favs 恒为登录态（type=2），data-is-guest 恒 0。
//  2. 数据源：UserRecordService::list(type=2) 的 records（{items,total,page,
//     per_page}，item 为 format() 的 {id,mid,type,rid,sid,nid,position,duration,
//     percent,finished,created_at}）由整合人在 server 侧实现并把结果经内部页面
//     API 传入本包的 Page.Records；本包不直连业务库。
//  3. render.Render 的 embed 通配目前不递归 templates/default/html-user-favs-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package userfavs

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed favs.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "favs.html"))

// Record is one favorite record, mirroring the v11 UserRecordService::format()
// output for a type=2 (收藏) row field-for-field: id/mid/type/rid/sid/nid/
// position/duration/percent/finished/created_at. It is carried verbatim into the
// data-records-json island (the integrator maps UserRecordService::list items
// 1:1); the page never dereferences these fields itself.
type Record struct {
	ID        int64  `json:"id"`
	Mid       int8   `json:"mid"`
	Type      int8   `json:"type"`
	Rid       int32  `json:"rid"`
	Sid       int    `json:"sid"`
	Nid       int    `json:"nid"`
	Position  int    `json:"position"`
	Duration  int    `json:"duration"`
	Percent   int    `json:"percent"`
	Finished  bool   `json:"finished"`
	CreatedAt string `json:"created_at"`
}

// Records is the server-rendered favorites envelope (v11 UserRecordService::
// list() return shape): the items plus the pagination metadata consumed by the
// member pager (v11 user/_pager.twig pg_page/pg_count).
type Records struct {
	Items   []Record `json:"items"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	PerPage int      `json:"per_page"`
}

// TotalPages returns the total page count = ceil(Total/PerPage). A missing
// Total or non-positive PerPage yields 0 (no pager), mirroring the twig
// `(_rec.total|default(0) / (_rec.per_page|default(20) ?: 20))|round(0,'ceil')`
// guard.
func (r Records) TotalPages() int {
	if r.PerPage <= 0 || r.Total <= 0 {
		return 0
	}
	return (r.Total + r.PerPage - 1) / r.PerPage
}

// HasPages reports whether the member pager must render (more than one page),
// mirroring user/_pager.twig's `{% if pg_count > 1 %}` gate.
func (r Records) HasPages() bool { return r.TotalPages() > 1 }

// CurrentPage returns the current page clamped to [1, TotalPages], defaulting
// to 1 when there is no pagination data (v11 pg_page|default(1) clamped in
// _pager.twig).
func (r Records) CurrentPage() int {
	total := r.TotalPages()
	if total <= 0 {
		return 1
	}
	if r.Page < 1 {
		return 1
	}
	if r.Page > total {
		return total
	}
	return r.Page
}

// PrevPage returns the previous page number, clamped to 1.
func (r Records) PrevPage() int {
	if cur := r.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (r Records) NextPage() int {
	cur := r.CurrentPage()
	if total := r.TotalPages(); cur < total {
		return cur + 1
	}
	return r.TotalPages()
}

// Pages returns the page-number window around the current page, faithful to
// user/_pager.twig: `_from = max(1, cur-2)`, `_to = min(count, _from+4)`, then
// `_from = max(1, _to-4)` — a window of up to five pages clamped to [1, count].
// It is empty when there is nothing to page.
func (r Records) Pages() []int {
	total := r.TotalPages()
	if total <= 0 {
		return nil
	}
	cur := r.CurrentPage()
	first := cur - 2
	if first < 1 {
		first = 1
	}
	last := first + 4
	if last > total {
		last = total
	}
	first = last - 4
	if first < 1 {
		first = 1
	}
	out := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		out = append(out, n)
	}
	return out
}

// Page renders GET /user/favs. The page is login-gated: the integrator's page
// guard 302-redirects guests to /user/login before this render runs, so the
// records are always the current member's own favorites (data-is-guest is
// hardcoded 0). It has no Canonical field — see the package doc.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的收藏 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Records is the server-rendered favorites envelope (v11 records).
	Records Records `json:"records,omitempty"`

	// MID is the active module filter (v11 `mid` query param: 0=all,
	// 1=视频/2=文章/3=专题/12=漫画). It only drives the pager URL's mid prefix.
	MID int `json:"mid,omitempty"`
}

// recordsJSONPayload is the exact wire shape of the data-records-json island
// (v11 `records|json_encode`): {items, total, page, per_page}.
type recordsJSONPayload struct {
	Items   []Record `json:"items"`
	Total   int      `json:"total"`
	Page    int      `json:"page"`
	PerPage int      `json:"per_page"`
}

// RecordsJSON marshals the favorites envelope for the data-records-json island.
// encoding/json's default HTML escaping turns < > & into \u003c/\u003e/\u0026
// and the result is marked template.JS so html/template does not re-escape it
// inside the script island — no record string can close the island early via
// "</script>". An empty Items slice serializes as [] (v11 `default({items: []})`),
// never null.
func (p Page) RecordsJSON() template.JS {
	items := p.Records.Items
	if items == nil {
		items = []Record{}
	}
	b, err := json.Marshal(recordsJSONPayload{
		Items:   items,
		Total:   p.Records.Total,
		Page:    p.Records.Page,
		PerPage: p.Records.PerPage,
	})
	if err != nil {
		// recordsJSONPayload holds only an int/bool/string slice; marshal cannot
		// fail. The fallback mirrors the v11 records|default({items: []}) empty.
		return template.JS(`{"items":[],"total":0,"page":1,"per_page":20}`)
	}
	return template.JS(b)
}

// PagerBase returns the no-JS member pager URL prefix, mirroring v11 pg_url:
// '/user/favs?' plus, when mid > 0, the 'mid=' + mid + '&' filter prefix.
func (p Page) PagerBase() string {
	if p.MID > 0 {
		return "/user/favs?mid=" + strconv.Itoa(p.MID) + "&"
	}
	return "/user/favs?"
}

// Render executes the default theme 我的收藏 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "favs.html", p)
}
