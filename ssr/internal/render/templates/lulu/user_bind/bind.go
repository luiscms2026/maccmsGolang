// Package user_bind renders the lulu (噜噜视频) theme member-center "bind
// phone/email" page shell (v11 GET /user/bind?ac=phone|email →
// UserBindPage::bind() → theme/lulu/html/user/bind.twig) as a server-side,
// JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-bind-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 (theme/lulu/html/user/bind.twig, driven by
// app/web/controller/UserBindPage.php): the first screen — the document shell
// (<title> "{member_bind_phone|member_bind_email} - {_doc_site}", the
// mine-shell-header compact back bar to /user/info with the theme-toggle
// button, and the k-formcard body) — is fully server-rendered. The body has
// two branches keyed on the v11 `bind_readonly` flag (already bound vs bind
// form):
//
//   - readonly branch: the member_bind_already_* notice, the read-only bound
//     value (phone or email) and the 返回我的资料 link to /user/info;
//   - form branch: the hidden `ac` channel field, the `to` contact input, the
//     `code` verification-code input, the `user_pwd` current-password input
//     and the 确认绑定 submit button, all carrying the v11 data attributes
//     (data-url-bindmsg / data-url-bind / data-url-info / data-readonly /
//     data-k-bind-*) that the theme JS (forms.js) drives.
//
// The v11 send-code countdown, bind submit, error display and the theme toggle
// are progressive enhancement driven by JavaScript (forms.js) and are
// intentionally absent here so the first screen stays readable and navigable
// without JavaScript. The actual send-code / bind / unbind side effects live in
// server/service/member (UserBindService, D08) and are out of scope for this
// render slice.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template renders none
//     — a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate, so the page is per-user and structurally
//     uncacheable; this package performs no cache read/write either.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 GET /user/bind 302 到 /user/login
//     （v11 MemberPageGuard::LOGIN_PATH）—— 不在本切片（页壳渲染），由整合人
//     在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/html-user-bind-twig/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部
//     页面 API 直接调用本包的 Render。
//  3. 发码/校验绑定/解绑提交、验证码倒计时、错误提示与主题切换是 JS 渐进增强，
//     需要整合人接上前台内部 API（/api/user/bind/send-code、/api/user/bind）
//     与主题脚本 forms.js。
package user_bind

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed bind.html
var bindFS embed.FS

// bindTmpl parses the embedded template; ParseFS names it by its base name
// ("bind.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// lulu inline SVG icon renderer (widget/icon.twig) needed by the compact back
// bar and the theme-toggle button.
var bindTmpl = template.Must(template.New("bind.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(bindFS, "bind.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// Page stylesheets (v11 bind.twig page_css block):
// asset('css/lulu-mine.css')?v=1794762903 and
// asset('css/lulu-user-info.css')?v=1794763130.
const (
	mineCSS     = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"
	userInfoCSS = defaultAssetBase + "/css/lulu-user-info.css?v=1794763130"
)

// defaultLang mirrors v11 lang.default (zh-Hans).
const defaultLang = "zh-Hans"

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// Page is the typed model for the lulu theme bind-phone/email page first
// screen. Every field that reaches the browser is escaped contextually by
// html/template (text/attribute/URL). The bind channel (`ac`) selects the
// rendered labels/copy; anything other than "phone" renders the email channel
// exactly like v11's `(ac|default('email')) == 'phone'` check.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{PageTitle} - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback); empty omits the meta tag.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Ac is the bind channel (v11 request query `ac`): "phone" or "email";
	// empty defaults to "email".
	Ac string `json:"ac,omitempty"`
	// BindReadonly reports whether the channel is already bound (v11
	// bind_readonly: email/phone !== ''); true renders the read-only
	// already-bound branch instead of the bind form.
	BindReadonly bool `json:"bind_readonly,omitempty"`
	// Phone is the bound phone number (v11 user.phone); rendered read-only
	// when Ac is "phone" and BindReadonly is true.
	Phone string `json:"phone,omitempty"`
	// Email is the bound email (v11 user.email); rendered read-only when Ac is
	// "email" and BindReadonly is true.
	Email string `json:"email,omitempty"`
}

// IsPhone reports whether the bind channel is "phone" (v11 `_is_phone`).
func (p Page) IsPhone() bool { return p.Ac == "phone" }

// LangAttr returns the html lang attribute value, defaulting to "zh-Hans".
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitle returns the in-page heading and title prefix (v11
// member_bind_phone / member_bind_email): 绑定手机 for the phone channel,
// 绑定邮箱 otherwise.
func (p Page) PageTitle() string {
	if p.IsPhone() {
		return "绑定手机"
	}
	return "绑定邮箱"
}

// DocTitle builds the document <title> (v11 block title
// "{member_bind_*} - {_doc_site}"): an explicit Title wins; otherwise the page
// heading is joined with SiteName; with no SiteName the heading alone is used.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitle()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// LabelText returns the contact label (v11 member_phone / member_email): 手机
// for the phone channel, 邮箱 otherwise.
func (p Page) LabelText() string {
	if p.IsPhone() {
		return "手机"
	}
	return "邮箱"
}

// Placeholder returns the contact input placeholder (v11 member_phone_ph /
// member_email_ph).
func (p Page) Placeholder() string {
	if p.IsPhone() {
		return "请输入手机号码"
	}
	return "请输入邮箱"
}

// AlreadyText returns the already-bound notice (v11 member_bind_already_phone /
// member_bind_already_email).
func (p Page) AlreadyText() string {
	if p.IsPhone() {
		return "当前账号已绑定手机。如需更换，请先解绑。"
	}
	return "当前账号已绑定邮箱。如需更换，请先解绑。"
}

// AcValue returns the bind channel slug for the hidden `ac` form field
// (v11 `_is_phone ? 'phone' : 'email'`).
func (p Page) AcValue() string {
	if p.IsPhone() {
		return "phone"
	}
	return "email"
}

// BoundValue returns the already-bound contact value for the read-only branch
// (v11 `_is_phone ? phone : email`, both falling back to an empty string).
func (p Page) BoundValue() string {
	if p.IsPhone() {
		return p.Phone
	}
	return p.Email
}

// MineCSS returns the lulu-mine.css asset URL (v11 bind.twig page_css block).
func (Page) MineCSS() string { return mineCSS }

// UserInfoCSS returns the lulu-user-info.css asset URL (v11 bind.twig page_css
// block).
func (Page) UserInfoCSS() string { return userInfoCSS }

// Render executes the lulu theme bind-phone/email template into w.
func Render(w io.Writer, p Page) error {
	return bindTmpl.Execute(w, p)
}
