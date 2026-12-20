// Package userfindpass renders the default theme 找回密码 (find password) page
// (GET /user/findpass, v11 UserAuthPage::findpass,
// theme/default/html/user/findpass.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/findpass.twig): the first screen —
// the document shell, the <title> 「找回密码 - site.name」, the noindex,nofollow
// robots directive, the mobile nav bar (预留问题找回密码), the auth hero/form
// layout, the two server-rendered forms (预留问题找回密码 and 手机/邮箱验证码
// 找回), the graphic-captcha placeholder image and the 直接登录 link back to
// /user/login — is fully server-rendered and readable without JavaScript.
//
// The v11 interactive behaviour — captcha refresh (GET /api/captcha), the two
// submit handlers (POST /api/auth/find-password and
// /api/auth/find-password/reset, after POST /api/auth/find-password/code), the
// password-eye toggle, the send-code countdown and the back navigation — is
// progressive enhancement driven by JavaScript and is intentionally absent here
// so the first screen stays readable and navigable without JavaScript. This
// slice therefore emits no <script> at all.
//
// Recorded divergences from v11 (each intentional, not silent rewrites):
//  1. The `_auth_head.twig` CSS/<script> include bundle and the
//     `theme_override.twig` / `global_iframe.twig` / `_auth_lang_switch.twig`
//     widgets are shared-shell assets, not part of this slice's first screen.
//     The language switch (front_langs() > 1) and the head styles/scripts are
//     expected to be injected by the integrator's shell wrapping, mirroring the
//     sibling default/user and default/html-*-twig slices.
//  2. `theme_lang_meta()` (the <meta name="mac-title-lang"> i18n map used by
//     the client lang-switch) is omitted — it is part of the same client-side
//     localisation enhancement.
//  3. The v11 `javascript:;` back button is neutralized to `href="#"` (the
//     no-JS first screen must not emit a javascript: scheme); the logo include
//     `_auth_logo.twig` is rendered as a plain site-name link to "/".
//
// API alignment (recorded, not wired): the form control names/ids mirror the
// v11 template verbatim (user_name/user_question/user_answer/user_pwd/user_pwd2/
// verify for the question path; channel/target/code/password/password2 for the
// code path). The actual JSON field names the Go server endpoints expect are
// derived from those controls by the integrator's enhancement script exactly as
// v11 does in its inline script:
//
//	POST /api/auth/find-password        {name, question, answer, password, password2, captcha_id, captcha_code}
//	POST /api/auth/find-password/code   {channel, target}
//	POST /api/auth/find-password/reset  {channel, target, code, password, password2}
//
// (server/api/v1/member/findpassword). The forms' `action=""` and the
// `type="button"` submit inputs are faithful to v11 — the submit buttons are
// inert without JS and are driven by the enhancement script; the server
// endpoints accept JSON only (not form-encoded), so there is no no-JS fallback
// submission to fake here.
//
// Like the sibling default/user member-center slice, an auth page never emits
// <link rel="canonical"> (v11 findpass.twig renders no page.canonical), so no
// Canonical field exists in the model and the template structurally cannot
// render one. The page is also never cached (v11 auth pages bypass
// PageCacheGate).
//
// The directory is named "default/html-user-findpass-twig" (mirroring the theme
// id and page id); hyphens are not valid Go package identifiers, so the package
// is named userfindpass (mirroring the convention of the sibling plotsearch/
// mangadetail/mangashow/mangachapter/labelrank slices).
package userfindpass

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

// v11 i18n 出厂文案（zh-Hans；theme_lang 回退值固定）。
const (
	// DefaultTitle is the document <title> prefix (v11
	// theme_lang('title_user_findpass', '找回密码')).
	DefaultTitle = "找回密码"
	// DefaultRobots is the robots meta directive (v11 findpass.twig emits
	// noindex,nofollow explicitly — recovery pages must not be indexed).
	DefaultRobots = "noindex,nofollow"
	// DefaultLang is the html lang fallback (site.default_lang factory default).
	DefaultLang = "zh-Hans"
	// DefaultCaptchaPlaceholder is the v11 1×1 transparent-GIF data URI the
	// graphic-captcha <img> renders before the enhancement script swaps it for
	// the real /api/captcha challenge.
	DefaultCaptchaPlaceholder = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
	// LoginPath is the v11 直接登录 link target.
	LoginPath = "/user/login"
)

//go:embed findpass.html
var findpassFS embed.FS

var findpassTmpl = template.Must(template.ParseFS(findpassFS, "findpass.html"))

// FindPassPage is the typed model for the default theme 找回密码 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type FindPassPage struct {
	// SiteName is site.name, the <title> suffix and the logo link text.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. Empty falls back to
	// 找回密码 - site.name (then 找回密码 alone when SiteName is empty).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive; empty defaults to noindex,nofollow.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// LangEnabled is the enabled-language code list (v11 front_langs()), joined
	// into the <html data-lang-enabled> attribute. Empty defaults to [zh-Hans].
	LangEnabled []string `json:"lang_enabled,omitempty"`
}

// TitleOr returns the resolved document <title>: the explicit Title when set,
// else 「找回密码 - site.name」, then 找回密码 alone (v11
// `theme_lang('title_user_findpass', '找回密码') - site.name`).
func (p FindPassPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return DefaultTitle + " - " + p.SiteName
	}
	return DefaultTitle
}

// RobotsOr returns the robots meta directive, falling back to noindex,nofollow
// (v11 findpass.twig emits it unconditionally).
func (p FindPassPage) RobotsOr() string {
	if p.Robots != "" {
		return p.Robots
	}
	return DefaultRobots
}

// LangOr returns the <html lang>, falling back to DefaultLang (zh-Hans).
func (p FindPassPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// LangEnabledCSV returns the comma-joined enabled-language codes for the
// <html data-lang-enabled> attribute (v11
// `front_langs()|map(l => l.code)|join(',')`), defaulting to [zh-Hans] when the
// list is empty — a single-language site still renders the default code.
func (p FindPassPage) LangEnabledCSV() string {
	if len(p.LangEnabled) == 0 {
		return DefaultLang
	}
	return strings.Join(p.LangEnabled, ",")
}

// Render executes the default theme 找回密码 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p FindPassPage) error {
	return findpassTmpl.Execute(w, p)
}
