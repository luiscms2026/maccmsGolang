// Package usercomment renders the default theme 会员中心「我的评论」page
// (GET /user/comment, v11 `UserSocialPage::comment`,
// theme/default/html/user/comment.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and a same-package Render entrypoint. It is not
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/comment.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserSocialPage.php:40):
// the first screen — the document shell, the resolved title
// (我的评论 - site.name), the mobile back-to-member-center header, the
// comment list (content + per-comment time) and the server-side member pager —
// is fully server-rendered and readable without JavaScript. The left member
// navigation is rendered from the integrator-supplied Nav slice (a shared
// member-center layout concern owned by the integrator, not by this template
// slice — component ≠ whole site).
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template. The v11 comment.twig renders the comment body
// through the em_replace filter and |raw: em_replace expands the [em:NN]
// emoticon shortcode to raw HTML (ThemeExtension::emReplace →
// `<img src="/static/images/face/NN.gif">`) and |raw then re-opens the HTML
// context for user-authored comment text. Because |raw re-opens the HTML
// context, this slice deliberately does NOT expand [em:NN] and instead renders
// the restored text as a single html/template-escaped text node (no double
// escaping, no raw HTML, no markup injection).
// The v11 friendly_date_i18n relative-date transform is likewise absent here:
// the integrator resolves the friendly date string before populating
// CommentItem.CreatedAt.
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
//  2. 数据源：「聚合本人评论」查询（v11 CommentService::listMine，按 user_id
//     跨 mid/rid 汇总）由整合人实现并映射到本包 Page 模型；friendly date 也
//     由整合人在映射时解析进 CommentItem.CreatedAt。
//  3. render.Render 的 embed 通配不递归 templates/default/*，本包模板尚未进入
//     受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用
//     本包的 Render。
package usercomment

import (
	"embed"
	"html/template"
	"io"
)

// v11 i18n 出厂文案（zh-Hans；`theme_lang` 回退值固定）。
const (
	// DefaultNavTitle is the document-title fragment, mobile nav title and the
	// content heading (v11 data-lang=ui_919e4e188b, zh-Hans: 我的评论).
	DefaultNavTitle = "我的评论"
	// DefaultEmptyText is the empty-state message (v11 data-lang=ui_f3e5107c2f,
	// zh-Hans: 暂无评论).
	DefaultEmptyText = "暂无评论"
	// DefaultPageBase is the member pager base URL (v11 pg_url = '/user/comment?').
	DefaultPageBase = "/user/comment"
)

//go:embed comment.html
var commentFS embed.FS

var commentTmpl = template.Must(template.ParseFS(commentFS, "comment.html"))

// CommentTitle builds the v11 html/user/comment.twig document <title>:
//
//	theme_lang('title_user_comment', '我的评论') - site.name
//	→ 「我的评论 - site.name」
//
// (comment.twig overrides the user_title block, so the member-center default
// 「{name}中心 / 会员中心」 is not used here). The internal page API resolves
// Page.Title with this value before rendering.
func CommentTitle(siteName string) string {
	return DefaultNavTitle + " - " + siteName
}

// NavItem is one left member-navigation entry (v11 user/_user_layout.twig
// show-pc list). It is supplied by the integrator because the member-center
// left nav is a shared layout concern, not a per-template slice.
type NavItem struct {
	// Title is the nav label (v11 span data-lang text).
	Title string `json:"title"`
	// URL is the nav href (v11 <a href>).
	URL string `json:"url"`
}

// CommentItem is one aggregated "my comment" entry as rendered by the v11
// html/user/comment.twig template: id (data-id), content (em_replace|raw,
// restored text) and created_at (friendly_date_i18n, pre-formatted). The v11
// CommentService::listMine() DTO additionally carries mid/rid/pid/status/up/
// down, none of which this template renders, so they are not part of this
// render model; the integrator maps the read-model rows into the three fields
// below.
type CommentItem struct {
	// ID is the comment id (v11 item.id, the data-id attribute).
	ID int64 `json:"id"`
	// Content is the restored comment text (v11 item.content); rendered once as
	// an escaped text node, [em:NN] is NOT expanded (see package doc).
	Content string `json:"content"`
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
// to 1 when there is no pagination data, mirroring the twig
// `pg_page < 1 ? 1 : (pg_page > pg_count ? pg_count : pg_page)`.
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

// PrevPage returns the previous page number, clamped to 1 (v11
// `_cur > 1 ? _cur - 1 : 1`).
func (p Pager) PrevPage() int {
	if cur := p.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages (v11
// `_cur < pg_count ? _cur + 1 : pg_count`).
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

	// Nav is the left member navigation (我的资料/消息中心/…), supplied by the
	// integrator because it is shared across all member-center pages.
	Nav []NavItem `json:"nav,omitempty"`
	// Comments is the aggregated "my comments" list (v11 comment.items).
	Comments []CommentItem `json:"comments,omitempty"`
	// Pager is the member-center pagination (v11 comment.page/total/per_page).
	Pager Pager `json:"pager,omitempty"`
}

// Render executes the default theme 我的评论 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return commentTmpl.ExecuteTemplate(w, "comment.html", p)
}
