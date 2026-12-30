// Package userbenefits renders the default theme 我的权益 page — the
// JavaScript-free first screen of the login-gated GET /user/benefits — as an
// independent Go html/template page that reuses the existing page.Item list
// model for the left member navigation.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/benefits.twig, driven by
// app/web/controller/UserGroupPage.php::benefits()): the first screen — the
// document shell, the mobile m-nav fallback header, the VIP/guest hero branch,
// the three quick-entry cards (金币充值/每日签到/分享推广), the three
// benefit sections (观影特权/播放体验/功能权益, four cells each) and the
// 会员权益说明 notes — is fully server-rendered and readable without
// JavaScript. The left member navigation is server-rendered from the shared
// page.Item list; the v11 progressive-enhancement scripts (left-nav toggle,
// profile card, theme switching) are intentionally absent here (no <script>,
// no javascript: URLs).
//
// Structural guarantee mirroring v11 exactly: benefits.twig does NOT override
// the user_left_attrs/user_right_attrs blocks of _user_layout.twig, so the
// #left and #right containers render WITHOUT the dl-bl / dr-no classes that
// only the member home page (user/index.twig) sets. Those two classes are the
// mobile-layout switch between "show the left nav" and "show the sub-page
// content"; adding them to a sub-page would keep the left rail visible and
// hide the benefits content on narrow screens. The template below therefore
// emits bare <div id="left"> and <div id="right"> with no class attribute.
//
// Member-center pages never emit <link rel="canonical"> and never enter the
// page cache (v11 MemberPageController omits page.canonical for every member
// page and never opts into PageCacheGate), so this package performs no
// canonical output and no cache read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/benefits 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH），归 SSR 路由/守卫层。
//  2. render.Render 的 embed 通配不递归 templates/default/html-user-benefits-twig/*，
//     需整合人扩展 render 分发或让内部页面 API 直调本包 Render。
//  3. Page.User 需内部页面 API 从 UserProfileService::summary() 映射
//     primary_group.id/name 与 vip_end_at。
//  4. 主题静态资源 user-benefits.css 与三组快捷入口图由主题资源管线接线。
package userbenefits

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed benefits.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "benefits.html"))

// User is the logged-in member summary rendered by /user/benefits. Its shape
// mirrors the v11 UserGroupPage::benefits() envelope: the primary member group
// (primary_group.id/name, resolved by UserProfileService::summary()) and the
// paid-group expiry (vip_end_at, "Y-m-d H:i:s" or empty). Every field reaches
// the browser via html/template contextual escaping.
type User struct {
	// GroupID is the primary member group id (v11 primary_group.id); free
	// groups are 1/2, paid groups are >=3.
	GroupID int `json:"group_id"`
	// GroupName is the resolved primary group display name (v11
	// primary_group.name).
	GroupName string `json:"group_name"`
	// VipEndAt is the paid-group expiry (v11 vip_end_at, "Y-m-d H:i:s"); empty
	// for free groups and members without an expiry.
	VipEndAt string `json:"vip_end_at,omitempty"`
}

// IsVIP reports whether the member is in a paid group (group_id >= 3), which
// selects the VIP hero branch — faithful to v11 benefits.twig `_gid >= 3`.
func (u User) IsVIP() bool { return u.GroupID >= 3 }

// VipEndDay returns the date part of VipEndAt (first 10 characters) the way
// v11 `_vip_end|slice(0, 10)` does, so the VIP hero renders 有效期：{date} 到期.
// The value is normally an ASCII "Y-m-d H:i:s" datetime, but the slice is done
// on runes (Twig slices by character) so any value is never cut mid-rune; a
// value shorter than 10 characters is returned whole and an empty value is "".
func (u User) VipEndDay() string {
	runes := []rune(u.VipEndAt)
	if len(runes) <= 10 {
		return u.VipEndAt
	}
	return string(runes[:10])
}

// Page renders GET /user/benefits. The page is login-gated: the integrator's
// page guard 302-redirects guests to /user/login before this render runs, so
// User is a required value, not a pointer. It has no Canonical field — see the
// package doc.
type Page struct {
	// SiteName is site.name, used as the document <title> fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的权益 - site.name, the
	// internal page API resolves the full title); empty falls back to
	// DocumentTitle().
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// User is the logged-in member summary.
	User User `json:"user"`
}

// DocumentTitle resolves the document <title>: the API-resolved Title wins,
// otherwise 我的权益 - site.name (or 我的权益 when SiteName is empty) — the
// v11 `user_title` block followed by ` - {{ site.name }}`.
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "我的权益 - " + p.SiteName
	}
	return "我的权益"
}

// Render executes the default theme 我的权益 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "benefits.html", p)
}
