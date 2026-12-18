// Package userdynamics renders the default theme 我的动态 (my dynamics) member
// page — the JavaScript-free first screen of GET /user/dynamics — as an
// independent Go html/template page that reuses the D11 feed read model: the
// item shape is byte-for-byte the GET /api/feed/me wire item (id, user_id,
// type, mid, rid, pid, text, created_at — `extra` is never exposed), and the
// page carries the cursor (next_cursor) so the internal page API can map the
// feed service output straight in with no per-item reshaping.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/dynamics.twig, driven by
// app/web/controller/UserDynamics.php:32 which renders FeedService::myTimeline
// — the same source as GET /api/feed/me): the first screen — document shell,
// the 我的圈子 hero, the 我的动态 section head, the server-side list of the
// member's own dynamics (author is always 我, the seven v11 type labels, the
// body text, the synthesized action text for the three body-less types
// fav/follow/share, and the created_at time), the empty placeholder and the
// cursor pager — is fully server-rendered. The v11 social tabs (关系/粉丝/私信),
// the 好友动态 sub-view (a separate /api/feed/following fetch), the infinite
// scroll, the per-row profile cards and the message composer are progressive
// enhancement driven by JavaScript and are intentionally absent here so the
// first screen stays readable and navigable without JS.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php), so this model has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write.
//
// URLs are never built by this package: the only links emitted are the fixed
// member-center nav paths and the fixed `/user/dynamics?cursor=N` pager link.
// The per-item 查看内容 content detail link (v11 dynamics.twig
// `url_play/url_vod/url_art/url_manga`) needs the site's url_rule, which is
// owned by the server's D05 UrlRuleService and is not carried by the feed read
// model — that enrichment is left to the integrator (recorded, not wired;
// component ≠ whole site).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/dynamics 由 08-member 的登录守卫 302 到
//     /user/login（v11 MemberPageGuard::LOGIN_PATH），以及已登录身份解析——
//     不在本切片（页壳渲染），依赖 08-member，由整合人在 SSR 路由/守卫层接线。
//  2. 数据源：本页首屏数据与 GET /api/feed/me 同源（FeedService::myTimeline），
//     由整合人把内部 feed 读模型映射进 Items/NextCursor；本切片只定义渲染契约。
//  3. render.Render 的 embed 通配不递归 templates/default/user_dynamics/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package userdynamics

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed user_dynamics.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "user_dynamics.html"))

// Item is one entry in the 我的动态 timeline, mirroring the D11 feed read
// model (server/service/social/feed.Item and GET /api/feed/me) exactly:
// id/user_id/type/mid/rid/pid/text/created_at. The `extra` column is never
// exposed. Every field reaches the browser via html/template contextual
// escaping.
type Item struct {
	// ID is the dynamic row id (the cursor position).
	ID int64 `json:"id"`
	// UserID is the author id; for /user/dynamics it is always the current
	// member (the page renders the author as 我 regardless).
	UserID int64 `json:"user_id"`
	// Type is one of the seven registered dynamic types
	// (fav/comment/reply/follow/share/danmaku/chat).
	Type string `json:"type"`
	// MID is the content module id (1 vod / 2 art / 3 topic / 8 actor /
	// 9 role / 11 website / 12 manga).
	MID int64 `json:"mid"`
	// RID is the content id the dynamic points at (0 when none).
	RID int64 `json:"rid"`
	// PID is the related id (a parent comment id for reply, the followed user
	// id for follow).
	PID int64 `json:"pid"`
	// Text is the body text (may be empty for fav/follow/share dynamics).
	Text string `json:"text"`
	// CreatedAt is the v11 `date('Y-m-d H:i:s')` display time.
	CreatedAt string `json:"created_at"`
}

// TypeLabel returns the zh-Hans display label for the dynamic type, mirroring
// v11 dynamics.twig `_type_text` (fav/comment/reply/follow/share/danmaku/chat).
// An unregistered type returns its raw value as a safe fallback (v11
// `_type_text[item.type]|default(item.type)`).
func (it Item) TypeLabel() string {
	switch it.Type {
	case "fav":
		return "收藏"
	case "comment":
		return "评论"
	case "reply":
		return "回复"
	case "follow":
		return "关注"
	case "share":
		return "分享"
	case "danmaku":
		return "弹幕"
	case "chat":
		return "聊天"
	default:
		return it.Type
	}
}

// ContentLabel returns the zh-Hans label for the content module id, mirroring
// v11 dynamics.twig `_mid_label`. An unknown mid falls back to 内容 (v11
// `_mid_label[item.mid]|default('内容')`).
func (it Item) ContentLabel() string {
	switch it.MID {
	case 1:
		return "影片"
	case 2:
		return "文章"
	case 3:
		return "专题"
	case 8:
		return "演员"
	case 9:
		return "角色"
	case 11:
		return "网站"
	case 12:
		return "漫画"
	default:
		return "内容"
	}
}

// Body returns the first-screen body text: the item's own text when non-empty,
// otherwise the synthesized action text for the three body-less types
// (fav/follow/share). comment/reply/danmaku/chat with empty text yield "" and
// the template omits the body row entirely — mirroring v11 dynamics.twig's
// `_act` gate (empty body and type in fav/follow/share).
func (it Item) Body() string {
	if strings.TrimSpace(it.Text) != "" {
		return it.Text
	}
	switch it.Type {
	case "follow":
		return "关注了用户"
	case "fav":
		return "收藏了" + it.ContentLabel()
	case "share":
		return "分享了" + it.ContentLabel()
	default:
		return ""
	}
}

// Page renders GET /user/dynamics. It has no Canonical field — see the package
// doc. The page is login-gated; the integrator's page guard 302-redirects
// guests before this render runs.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的圈子 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/我的圈子/…). It
	// reuses the existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Items is the first-screen list of the member's own dynamics (the GET
	// /api/feed/me items). It may be empty (renders the empty state).
	Items []Item `json:"items,omitempty"`

	// NextCursor is the feed page's next_cursor: the id of this page's last raw
	// row, or nil at the end of the stream. It is passed back as ?cursor=N for
	// the next page, mirroring the feed cursor pagination contract.
	NextCursor *int64 `json:"next_cursor,omitempty"`
}

// HasNext reports whether there is a next cursor page (NextCursor non-nil).
func (p Page) HasNext() bool { return p.NextCursor != nil }

// NextHref returns the cursor-pager link to the next page, or "" when there is
// no next page (so the template renders a disabled 下一页 instead of a link).
func (p Page) NextHref() string {
	if p.NextCursor == nil {
		return ""
	}
	return "/user/dynamics?cursor=" + strconv.FormatInt(*p.NextCursor, 10)
}

// Render executes the /user/dynamics template into w.
func Render(w io.Writer, p Page) error {
	return templates.Execute(w, p)
}
