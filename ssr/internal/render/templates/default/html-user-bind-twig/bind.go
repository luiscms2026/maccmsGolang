// Package userbind renders the default theme 绑定手机/邮箱 member-center page
// (GET /user/bind, v11 `UserBindPage::bind()`,
// theme/default/html/user/bind.twig + _user_layout.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the page is a member-center shell (the same
// _user_layout.twig that index.twig/info.twig extend) whose content block
// renders the 绑定手机/绑定邮箱 form. The `ac` query param (v11 default
// "email") selects the channel: phone renders 手机 labels/placeholders and
// `data-lang="user_phone"`, email renders 邮箱 and
// `data-lang="user_place_email1"`. The `bind_readonly` flag switches between
// two server-rendered branches:
//
//   - readonly (the channel is already bound): the 已绑定 tip, a read-only
//     input echoing the current phone/email and the 返回我的资料 back link.
//   - otherwise: the `#fm` form with the hidden `ac` field, the `to` target
//     input (phone or email), the 验证码 `code` input, the 当前密码 `user_pwd`
//     password input and the 确认绑定 submit button.
//
// The `#userBindRoot` wrapper carries the v11 `data-url-bindmsg`/`data-url-bind`
// /`data-url-info`/`data-readonly` attributes that point at the 08-domain API
// endpoints (`POST /api/user/bind/send-code`, `POST /api/user/bind`) and the
// `/user/info` page. The send-code/bind/unbind POSTs are progressive
// enhancement driven by `user-bind-api.js` and are intentionally absent here:
// this slice renders only the inert-but-readable form shell (no <script>, no
// javascript: URLs), so the first screen stays navigable without JavaScript.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php), so this model has no
//     Canonical field and the template renders none — matching acceptance G08
//     (会员页不缓存、响应不含 page.canonical).
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 登录门闸：未登录访问 /user/bind 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH），不在本切片（页壳渲染），由整合人在
//     SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/default/*，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面
//     API 直接调用本包的 Render。
//  3. 发码/绑定/解绑提交（V07733/V07810/V07882）与验证码刷新是 JS 渐进
//     增强，需要整合人接上 user-bind-api.js 与前台内部 API（08 域）。
package userbind

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// Channel constants are the v11 `ac` values (UserBindPage::bind(): ac is
// "phone" or "email", anything else falls back to "email").
const (
	ChannelPhone = "phone"
	ChannelEmail = "email"

	defaultLang = "zh-Hans"
)

//go:embed bind.html
var bindFS embed.FS

// bindTmpl parses the embedded template; ParseFS names it by its base name
// ("bind.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var bindTmpl = template.Must(template.ParseFS(bindFS, "bind.html"))

// Page is the typed model for the default theme 绑定手机/邮箱 member-center
// page (v11 UserBindPage::bind(): ac / bind_readonly / phone / email, plus the
// MemberPageController.baseEnvelope() site/name). Every field that reaches the
// browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name (v11 site.name), appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Robots is the optional robots meta directive; member pages have none by
	// default (v11 sets no robots meta on bind.twig), so empty omits the tag.
	Robots string `json:"robots,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// AC is the bind channel: "phone" or "email" (v11 default "email").
	AC string `json:"ac,omitempty"`
	// Readonly mirrors v11 bind_readonly: true when the channel is already
	// bound (email !== '' for email, phone !== '' for phone).
	Readonly bool `json:"readonly,omitempty"`
	// Phone is the currently bound phone (v11 user.phone).
	Phone string `json:"phone,omitempty"`
	// Email is the currently bound email (v11 user.email).
	Email string `json:"email,omitempty"`
}

// IsPhone reports whether the bind channel is phone (v11
// `(ac|default('email')) == 'phone'`).
func (p Page) IsPhone() bool { return p.AC == ChannelPhone }

// ACValue returns the normalized hidden `ac` field value (v11
// `_is_phone ? 'phone' : 'email'`).
func (p Page) ACValue() string {
	if p.IsPhone() {
		return ChannelPhone
	}
	return ChannelEmail
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document <title> (v11 bind.twig user_title +
// _user_layout.twig ` - site.name`): "绑定手机 - 会员中心 - {site.name}" for
// phone, "绑定邮箱 - 会员中心 - {site.name}" for email. The " - " separators
// are always emitted, faithful to the Twig expressions, so an empty SiteName
// still yields "绑定邮箱 - 会员中心 - ".
func (p Page) DocTitle() string {
	if p.IsPhone() {
		return "绑定手机" + " - " + "会员中心" + " - " + p.SiteName
	}
	return "绑定邮箱" + " - " + "会员中心" + " - " + p.SiteName
}

// ChannelLabel returns the channel display name (v11 `_is_phone ? '手机' :
// '邮箱'`).
func (p Page) ChannelLabel() string {
	if p.IsPhone() {
		return "手机"
	}
	return "邮箱"
}

// ChannelLangKey returns the data-lang key for the channel label (v11
// `_is_phone ? 'user_phone' : 'user_place_email1'`).
func (p Page) ChannelLangKey() string {
	if p.IsPhone() {
		return "user_phone"
	}
	return "user_place_email1"
}

// ChannelPlaceholder returns the target input placeholder (v11
// `_is_phone ? '请输入手机号码' : '请输入邮箱'`).
func (p Page) ChannelPlaceholder() string {
	if p.IsPhone() {
		return "请输入手机号码"
	}
	return "请输入邮箱"
}

// ChannelPlaceholderKey returns the data-placeholder key for the target input
// (v11 `_is_phone ? 'user_place_shouji' : 'user_place_email'`).
func (p Page) ChannelPlaceholderKey() string {
	if p.IsPhone() {
		return "user_place_shouji"
	}
	return "user_place_email"
}

// ChannelValue returns the currently bound value echoed into the read-only
// input (v11 `_is_phone ? phone : email`).
func (p Page) ChannelValue() string {
	if p.IsPhone() {
		return p.Phone
	}
	return p.Email
}

// AlreadyBoundLangKey returns the data-lang key for the 已绑定 tip (v11
// user_bind_already_phone / user_bind_already_email).
func (p Page) AlreadyBoundLangKey() string {
	if p.IsPhone() {
		return "user_bind_already_phone"
	}
	return "user_bind_already_email"
}

// AlreadyBoundTip returns the read-only branch tip text (v11 default zh-Hans
// copy for user_bind_already_phone / user_bind_already_email).
func (p Page) AlreadyBoundTip() string {
	if p.IsPhone() {
		return "当前账号已绑定手机。如需更换，请先在「我的资料」中解绑后再绑定新手机号。"
	}
	return "当前账号已绑定邮箱。如需更换，请先在「我的资料」中解绑后再绑定新邮箱。"
}

// Render executes the default theme 绑定手机/邮箱 template into w.
func Render(w io.Writer, p Page) error {
	return bindTmpl.Execute(w, p)
}
