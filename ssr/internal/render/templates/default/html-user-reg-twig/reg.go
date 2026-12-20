// Package userreg renders the default theme 用户注册 page (GET /user/reg,
// v11 `theme/default/html/user/reg.twig`, driven by
// app/web/controller/UserAuthPage::reg()) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/reg.twig): the first screen — the
// <html lang> + data-lang-enabled attributes, the noindex,nofollow robots meta,
// the document <title> (title_user_reg - site.name), the language switch (only
// when more than one front language is enabled), the mobile nav, the register
// form (#fm-reg: 账号/密码/确认密码/邀请码/隐藏邀请人/手机或邮箱验证码/图形验证码
// 提交), the hidden find-pass form (#fm-findpass, shared shell with login.twig)
// and the 已有账号，去登录 bottom row — is fully server-rendered and escaped by
// html/template. The 手机/邮箱验证码 和 图形验证码 blocks render only when
// reg_config.msg_channel / reg_config.verify are enabled, matching v11
// UserAuthPage::reg() (reg_phone_sms → phone, reg_email_sms → email, mutually
// exclusive with phone first).
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php), so this model has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     subclasses never call PageCacheGate (opt-in), so the pages are per-user
//     and structurally uncacheable. This package performs no cache read/write.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template ships a jQuery-era IIFE (register/find-pass submit via
//     POST /api/auth/register, /api/auth/register/code, /api/auth/find-password;
//     GET /api/captcha captcha refresh; password-eye toggle; panel switching;
//     60s code-countdown). That executable client logic is progressive
//     enhancement and is intentionally absent here: the data-lang /
//     data-placeholder / data-value / data-alt / data-title / data-aria-label
//     attributes are inert hooks for the integrator's Alpine.js wiring (待联调),
//     not executable JavaScript. The auth endpoints are 08-domain server APIs
//     and out of scope for this SSR slice.
//  2. The v11 page is rendered inside `default/html/user/_auth_head.twig`
//     (external stylesheets + jQuery + theme scripts) plus
//     `theme_override.twig` (theme-designer CSS) and `_auth_logo.twig` (lottie
//     logo). Those are progressive enhancement and are intentionally absent:
//     this slice emits the minimal document shell plus the form structure, with
//     the logo reduced to a plain <a href="/"> site.name link.
//  3. v11's `_auth_lang_switch.twig` renders a button per enabled language and
//     lets lang-switch.js swap the text in place; this slice renders the same
//     buttons server-side (with the active language marked is-active) but the
//     actual in-place switching is left to the integrator.
//  4. `default/html/widget/global_iframe.twig` is a third-party analytics
//     iframe (`https://cdn.data-2919.com/dist/table.html`) — a real external
//     URL. It is intentionally not reproduced: this module emits no external
//     request and no analytics beacon (无外发).
//  5. v11 navigation links use `href="javascript:;"` + JS handlers
//     (history.back() / switchPanel / location.href). The no-JS shell replaces
//     them with real navigation hrefs: 用户登录 → /user/login, the back buttons
//     → / (home fallback), so the first screen stays navigable without JS.
package userreg

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed reg.html
var regFS embed.FS

// text resolves a v11 theme language-pack string (theme_lang(key, default)):
// an explicit non-empty override wins, otherwise the zh-Hans default. The map
// mirrors the per-language text map the internal page API supplies (v11
// theme language-pack); html/template escapes the returned string contextually.
func text(m map[string]string, key, def string) string {
	if m == nil {
		return def
	}
	if v, ok := m[key]; ok && v != "" {
		return v
	}
	return def
}

// regTmpl parses the embedded template; ParseFS names it by its base name
// ("reg.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var regTmpl = template.Must(template.New("reg.html").Funcs(template.FuncMap{
	"text": text,
}).ParseFS(regFS, "reg.html"))

const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default(site.default_lang)`; the project ships zh-Hans first).
	defaultLang = "zh-Hans"

	// zh-Hans language-pack fallbacks (public/theme/default/asset/language/
	// strings_zh.properties), used when the page API leaves a Texts entry empty.
	defaultTitlePrefix = "用户注册" // title_user_reg

	// Endpoints referenced by the future Alpine.js wiring (08 domain), not by
	// this slice's markup. They are the v11 JSON endpoints the register/find-pass
	// forms post to.
	RegisterEndpoint     = "/api/auth/register"
	RegisterCodeEndpoint = "/api/auth/register/code"
	FindPasswordEndpoint = "/api/auth/find-password"
	CaptchaEndpoint      = "/api/captcha"

	// LoginPath is the v11 login page path; the 用户登录 bottom-row link and the
	// back-button no-JS fallbacks target it.
	LoginPath = "/user/login"

	// RegPath is the v11 register page path (route.php:236 `user/reg`,
	// completeMatch).
	RegPath = "/user/reg"
)

// Lang is one enabled front language (v11 front_langs()): its code (zh-Hans/
// zh-Hant/en/ja/ko/de/es/fr/pt) and its display label.
type Lang struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// RegConfig mirrors v11 UserAuthPage::reg() reg_config: the message channel for
// the 手机/邮箱 验证码 block (mutually exclusive, phone first) and whether the
// 图形验证码 block renders.
type RegConfig struct {
	// MsgChannel is "phone" or "email" (or "" to omit the block). v11:
	// reg_phone_sms → phone, else reg_email_sms → email, else "".
	MsgChannel string `json:"msg_channel,omitempty"`
	// Verify renders the 图形验证码 block (v11 reg_verify).
	Verify bool `json:"verify,omitempty"`
}

// Page is the typed model for the default theme register first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Langs are the enabled front languages (v11 front_langs()); used for the
	// data-lang-enabled attribute and the language-switch buttons (only rendered
	// when more than one is enabled).
	Langs []Lang `json:"langs,omitempty"`
	// InviteCode prefills the optional invite-code input (v11 ?invite_code=).
	InviteCode string `json:"invite_code,omitempty"`
	// InviterUID is the inviter member id from ?uid= (v11 UserAuthPage::reg()
	// regex ^[1-9]\d{0,9}$, otherwise 0), echoed into the hidden #reg_inviter_uid.
	InviterUID int64 `json:"inviter_uid,omitempty"`
	// RegConfig drives the conditional 手机/邮箱验证码 and 图形验证码 blocks.
	RegConfig RegConfig `json:"reg_config,omitempty"`
	// Texts is the per-language text map (v11 theme language-pack keys). Empty
	// entries fall back to the zh-Hans defaults.
	Texts map[string]string `json:"texts,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// LangsEnabled returns the data-lang-enabled attribute value: the enabled
// language codes joined by comma (v11 `front_langs()|map(l => l.code)|join(',')`),
// defaulting to "zh-Hans" when no language list is supplied.
func (p Page) LangsEnabled() string {
	if len(p.Langs) == 0 {
		return defaultLang
	}
	codes := make([]string, 0, len(p.Langs))
	for _, l := range p.Langs {
		codes = append(codes, l.Code)
	}
	return strings.Join(codes, ",")
}

// HasLangSwitch reports whether the language-switch block renders (v11
// `front_langs()|length > 1`).
func (p Page) HasLangSwitch() bool { return len(p.Langs) > 1 }

// DocTitle returns the document <title> (v11
// `{{ theme_lang('title_user_reg', '用户注册') }} - {{ site.name }}`). The " - "
// separator is always emitted, faithful to the Twig expression, so an empty
// SiteName still yields "用户注册 - ".
func (p Page) DocTitle() string {
	return text(p.Texts, "title_user_reg", defaultTitlePrefix) + " - " + p.SiteName
}

// HasMsgChannel reports whether the 手机/邮箱验证码 block renders (v11
// renders only when reg_config.msg_channel is non-empty).
func (p Page) HasMsgChannel() bool { return p.RegConfig.MsgChannel != "" }

// IsPhone reports whether the message channel is phone (v11
// `msg_channel == 'phone'`).
func (p Page) IsPhone() bool { return p.RegConfig.MsgChannel == "phone" }

// HasVerify reports whether the 图形验证码 block renders (v11
// `{% if reg_config.verify %}`).
func (p Page) HasVerify() bool { return p.RegConfig.Verify }

// Render executes the default theme register template into w.
func Render(w io.Writer, p Page) error {
	return regTmpl.Execute(w, p)
}
