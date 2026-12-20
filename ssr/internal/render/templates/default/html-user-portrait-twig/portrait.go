// Package portrait renders the default theme 修改头像 (change portrait) page —
// the JavaScript-free first screen of the login-gated GET /user/portrait — as
// an independent Go html/template page that reuses the existing page.Item list
// model for the member-center left navigation.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into templates/default/*),
// so the internal page API must render this page through this package directly —
// that wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/portrait.twig, driven by
// app/web/controller/UserCenterPages.php::portrait()): the first screen — the
// document shell, title 修改头像 - {site.name}, the member-center left
// navigation, the mobile back bar, the portrait preview (<img> with the v11
// default placeholder when the member has no custom portrait), and the upload
// form gated by the config switch user.portrait_status (with the 恢复默认头像
// remove button only when a custom portrait is set) — is fully server-rendered
// and readable without JavaScript. When portrait_status is off the upload entry
// is hidden and the 头像上传已关闭 disabled notice is rendered instead, matching
// both the template's `{% if portrait_status %}` branch and the API's
// portrait_disabled 403 gate (server/api/v1/member/portrait).
//
// The v11 upload/remove submit is progressive enhancement driven by JavaScript
// (window.MacUserAuth.apiJson → POST/DELETE /api/user/portrait) and is
// intentionally absent here so the first screen stays readable without JS; the
// form carries the same ids/data-* hooks (macPortraitForm/macPortraitFile/
// macPortraitSubmit/macPortraitRemove/macPortraitTip, data-portrait-upload,
// data-mac-user-portrait-page) so the integrator's theme script can bind them.
//
// Two structural guarantees, both mirroring the sibling default/user member
// center package and v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template renders none.
//  2. Member-center pages never enter the page cache (v11 MemberPageController
//     never calls PageCacheGate), so this page is per-user and structurally
//     uncacheable. This package performs no cache read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/portrait 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）—— 不在本切片（页壳渲染），由整合人在
//     SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/default/*/*.html，本包
//     模板尚未进入受信模板集，需整合人扩展 dispatch 或让内部页面 API 直接
//     调用本包的 Render。
//  3. 上传/恢复默认头像的提交是 JS 渐进增强（POST/DELETE /api/user/portrait），
//     需整合人接上 default 主题脚本（mac-user-auth.js 等）。
package portrait

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed portrait.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "portrait.html"))

// DefaultPortrait is the v11 default placeholder avatar shown when the member
// has no custom portrait (v11 `user.portrait|default("") ?:
// '/theme/default/images/member/touxiang.png'`).
const DefaultPortrait = "/theme/default/images/member/touxiang.png"

// Page is the typed model for the default theme portrait first screen. Every
// field that reaches the browser is escaped contextually by html/template; the
// portrait URL is escaped in the URL/attribute context so an unsafe scheme
// (javascript: etc.) is neutralized.
//
// SiteName/Title/Robots/Lang mirror the sibling default/user member pages. The
// internal page API resolves Title to 修改头像 - {site.name} (v11 title block
// `theme_lang('title_user_portrait', '修改头像') - site.name`).
type Page struct {
	// SiteName is the site.name used as the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to SiteName.
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Portrait is the member's current avatar URL (v11 user.portrait); empty
	// renders the default placeholder.
	Portrait string `json:"portrait,omitempty"`
	// PortraitStatus mirrors v11 config user.portrait_status: when false the
	// upload entry is hidden and the disabled notice is rendered.
	PortraitStatus bool `json:"portrait_status"`
}

// PortraitURL returns the preview <img src>: the member's custom portrait when
// set, else the default placeholder (v11 `user.portrait|default("") ?:
// '/theme/default/images/member/touxiang.png'`).
func (p Page) PortraitURL() string {
	if p.Portrait != "" {
		return p.Portrait
	}
	return DefaultPortrait
}

// HasCustom reports whether a custom portrait is set, driving the 恢复默认头像
// remove button (v11 `user.portrait|default("") != ""`).
func (p Page) HasCustom() bool { return p.Portrait != "" }

// Render executes the default theme portrait template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "portrait.html", p)
}
