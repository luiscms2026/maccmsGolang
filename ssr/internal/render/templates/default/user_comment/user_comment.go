// Package usercomment renders the default theme 会员中心「我的评论」page —
// the JavaScript-free first screen of GET /user/comment — as an independent Go
// html/template page that reuses the comment read model's listMine shape
// (aggregate of the member's own comments across every target).
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/comment.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserSocialPage.php:40):
// the first screen — document shell, the resolved title, the left member
// navigation, the mobile back-to-member-center header, the comment list
// (content + per-comment time) and the server-side member pager — is fully
// server-rendered. The v11 em_replace shortcode expansion
// ([em:NN] → <img src="/static/images/face/NN.gif">, ThemeExtension.php) and
// friendly_date_i18n relative-date span are display/i18n transforms; they are
// deliberately absent here so the content stays a single html/template-escaped
// text node (no double escaping, no raw HTML) and the first screen stays
// readable and navigable without JavaScript. The integrator resolves the
// friendly date string before populating CommentItem.CreatedAt.
//
// 复用 comment 读模型（聚合本人评论）: CommentItem mirrors the field shape of
// v11 CommentService::listMine() (app/common/service/social/CommentService.php:197)
// — id/mid/rid/pid/content/status/up/down/created_at — a subset of the Go
// comment read model's Comment row (server/service/social/comment). The
// cross-target "my comments" aggregation query itself is a new v11 capability
// (v11 lists it as 新增能力，非复刻) and is not part of the comment read
// model's Repository; it is the integrator's data-source wiring, mapped 1:1
// into this page model.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package likewise performs no
//     cache read/write; the renderer is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 登录守卫：未登录访问 /user/comment 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）—— 不在本切片，由整合人在 SSR 路由/守卫层
//     接线（依赖 08-member 身份）。
//  2. 数据源：「聚合本人评论」查询（按 user_id 跨 mid/rid 汇总）是对应 read
//     model 尚未暴露的新能力，由整合人实现 GORM 查询并映射到本包 Page 模型。
//  3. render.Render 的 embed 通配不递归 templates/default/user_comment/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部
//     页面 API 直接调用本包的 Render。
package usercomment

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed user_comment.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "user_comment.html"))

// CommentItem is one aggregated "my comment" entry. It mirrors the v11
// CommentService::listMine() DTO field-for-field (id/mid/rid/pid/content/
// status/up/down/created_at), which is a subset of the Go comment read model's
// Comment row. Every field reaches the browser via html/template contextual
// escaping; Content is the restored (raw) text rendered once — no double
// escaping — and CreatedAt is the integrator-resolved friendly date string
// (v11 friendly_date_i18n).
type CommentItem struct {
	ID      int64  `json:"id"`
	Mid     int8   `json:"mid"`
	Rid     int32  `json:"rid"`
	PID     int64  `json:"pid"`
	Content string `json:"content"`
	Status  int8   `json:"status"`
	Up      int32  `json:"up"`
	Down    int32  `json:"down"`
	// CreatedAt is the pre-formatted display time (v11 friendly_date_i18n).
	CreatedAt string `json:"created_at"`
}

// Pager is the member-center pagination, mirroring v11 listMine's envelope
// (comment.page/comment.total/comment.per_page) and the user/_pager.twig
// inputs (pg_page/pg_count). TotalPages is derived from Total/PerPage.
type Pager struct {
	// Page is the current 1-based page (v11 comment.page).
	Page int `json:"page"`
	// Total is the total number of the member's comments (v11 comment.total).
	Total int `json:"total"`
	// PerPage is the page size (v11 comment.per_page, default 20).
	PerPage int `json:"per_page"`
}

// TotalPages returns the total page count = ceil(Total/PerPage). A missing
// Total or non-positive PerPage yields 0 (no pager), mirroring the twig
// `(comment.total / (comment.per_page ?: 20))|round(0,'ceil')` guard.
func (p Pager) TotalPages() int {
	if p.PerPage <= 0 || p.Total <= 0 {
		return 0
	}
	return (p.Total + p.PerPage - 1) / p.PerPage
}

// HasPages reports whether the member pager must render (more than one page),
// mirroring user/_pager.twig's `{% if pg_count > 1 %}` gate.
func (p Pager) HasPages() bool { return p.TotalPages() > 1 }

// CurrentPage returns the current page clamped to [1, TotalPages], defaulting
// to 1 when there is no pagination data.
func (p Pager) CurrentPage() int {
	total := p.TotalPages()
	if total <= 0 {
		return 1
	}
	if p.Page < 1 {
		return 1
	}
	if p.Page > total {
		return total
	}
	return p.Page
}

// PrevPage returns the previous page number, clamped to 1.
func (p Pager) PrevPage() int {
	if cur := p.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages.
func (p Pager) NextPage() int {
	cur := p.CurrentPage()
	if total := p.TotalPages(); cur < total {
		return cur + 1
	}
	return p.TotalPages()
}

// Pages returns the page-number window around the current page, faithful to
// user/_pager.twig: `_from = max(1, cur-2)`, `_to = min(count, _from+4)`,
// then `_from = max(1, _to-4)` — a window of up to five pages clamped so it
// always stays within [1, count]. It is empty when there is nothing to page.
func (p Pager) Pages() []int {
	total := p.TotalPages()
	if total <= 0 {
		return nil
	}
	cur := p.CurrentPage()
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

// Page renders GET /user/comment. The page is login-gated: the integrator's
// page guard 302-redirects guests to /user/login before this render runs, so
// the comment list is the member's own aggregated comments. It has no Canonical
// field — see the package doc.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的评论 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// Comments is the aggregated "my comments" list (v11 comment.items).
	Comments []CommentItem `json:"comments,omitempty"`
	// Pager is the member-center pagination (v11 comment.page/total/per_page).
	Pager Pager `json:"pager,omitempty"`
}

// Render executes the default theme 我的评论 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "user_comment.html", p)
}
