// Package findpassmsg renders the default theme 手机/邮箱验证码找回密码 page
// (`GET /user/findpass-msg`, v11 `UserAuthPage::findpassMsg()`,
// theme/default/html/user/findpass_msg.twig, issue #654) as a server-side,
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
// Faithful to v11 (theme/default/html/user/findpass_msg.twig, driven by
// UserAuthPage::findpassMsg(): `ac == 'phone' ? 'phone' : 'email'`): the first
// screen — the <html lang>/data-lang-enabled attributes, the document <title>
// (`theme_lang('title_user_findpass_phone'/'email') - site.name`), the
// noindex,nofollow robots meta, the auth page shell (mobile nav, hero, logo,
// the send-code form `#fm` with the phone/email branch, the hidden reset form
// `#fm2` with 验证码/新密码/确认密码, and the 直接登录 / 用密保找回 / 用邮箱(手机)
// 找回 link row) — is fully server-rendered and escaped by html/template. Every
// dynamic field that reaches the browser (SiteName, Lang, the enabled-lang
// codes/labels and the two title texts) is escaped contextually by
// html/template; there is no dynamic URL field, and every href is a static
// server path, so no `javascript:` URL can ever be emitted.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template ships a jQuery-era IIFE that POSTs
//     `POST /api/auth/find-password/code` and `POST /api/auth/find-password/reset`
//     and flips `#fm`/`#fm2`. That executable client logic is progressive
//     enhancement and is intentionally absent from this slice: the
//     `data-findpass-channel`, `data-lang`, `data-placeholder`, `data-value`
//     attributes and the `id="to"/"code"/"user_pwd"/"user_pwd2"` hooks are
//     inert markers for the integrator's Alpine.js wiring (待联调), not
//     executable JavaScript. The two endpoints themselves are 08-domain server
//     APIs (server/service/member/findpassword) and out of scope for this SSR
//     slice.
//  2. The v11 page includes `default/html/widget/global_iframe.twig`, a
//     third-party analytics iframe (`https://cdn.data-2919.com/dist/table.html`).
//     That is a real external URL and is intentionally not reproduced: this
//     module emits no external request and no analytics beacon (无外发).
//  3. `default/html/user/_auth_head.twig` also loads jQuery, cookie, language
//     and auth scripts and the feature-specific stylesheets (notify-bell,
//     social-unread, user-profile-card, user-portrait-remove, mac-pop-sheets);
//     those serve progressive-enhancement features not present on this first
//     screen and are omitted. The auth-page CSS (user-head-early/black/
//     user-head-main/auth-ui) and the mobile rem fix are reproduced verbatim.
//  4. The v11 `_auth_head.twig` inline `macSyncThemeUi` theme-sync script and
//     the `_auth_logo.twig` dark-mode logo flip are JS-driven; the two logo
//     anchors (white_logo/black_logo, the latter `display:none`) are rendered
//     verbatim with the builtin default lottie URLs (the configured
//     `theme('logo')['wpic'/'bpic']` is resolved by the integrator, not here).
//  5. The mobile back anchor uses `href="javascript:;"` + `history.back()` in
//     v11; for a JavaScript-free first screen it is rendered as a concrete
//     `href="/user/findpass"` link (the find-password hub), so the page stays
//     navigable without JS.
//
// The v11 title is fixed to the independent ac-dependent `title_user_findpass_*`
// text, so DocTitle always derives from TitlePhoneOr/TitleEmailOr + SiteName.
package findpassmsg

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed findpass_msg.html
var findpassFS embed.FS

// findpassTmpl parses the embedded template; ParseFS names it by its base name
// ("findpass_msg.html"), the value the internal page API must dispatch to once
// the shared renderer learns to route per theme/page.
var findpassTmpl = template.Must(template.ParseFS(findpassFS, "findpass_msg.html"))

const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default(site.default_lang)`; the default theme enables zh-Hans).
	defaultLang = "zh-Hans"

	// zh-Hans language-pack fallbacks (public/theme/default/asset/language/
	// strings_zh.properties), used when the page API leaves a Texts field empty.
	defaultTitlePhone = "手机找回密码" // title_user_findpass_phone
	defaultTitleEmail = "邮箱找回密码" // title_user_findpass_email

	// ChannelPhone / ChannelEmail are the v11 `ac` channel values; findpassMsg
	// normalizes any non-"phone" request `ac` to "email".
	ChannelPhone = "phone"
	ChannelEmail = "email"

	// logo lottie fallbacks (v11 _auth_logo.twig: the wpic/bpic `.json` else
	// these builtin default lottie assets).
	defaultLottieWhite = "/theme/default/asset/lottie/logo/logo.json"
	defaultLottieBlack = "/theme/default/asset/lottie/logo/logo-black.json"
)

// Lang is one entry of v11 front_langs() (code + label), driving both the
// `data-lang-enabled` html attribute and the auth language switch buttons.
type Lang struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// Page is the typed model for the default theme findpass_msg first screen
// (v11 UserAuthPage::findpassMsg(): site/name, site/default_lang,
// front_langs(), lang, ac). Every field that reaches the browser is escaped
// contextually by html/template.
type Page struct {
	// SiteName is site.name (v11 site.name), appended to the document <title>
	// and used as the logo title attribute.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the resolved page language (v11 lang, from the content_lang
	// cookie or site.default_lang); empty falls back to DefaultLang, then
	// "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang (v11 site.default_lang); empty defaults
	// to "zh-Hans".
	DefaultLang string `json:"default_lang,omitempty"`
	// Langs is front_langs() (v11 `front_langs()`); its codes are joined into
	// data-lang-enabled and, when there is more than one entry, render the auth
	// language switch.
	Langs []Lang `json:"langs,omitempty"`
	// Ac is the find-password channel (v11 ac); "phone" renders the 手机 branch,
	// any other value (including empty) renders the 邮箱 branch — exactly like
	// v11's `ac == 'phone'` test.
	Ac string `json:"ac,omitempty"`
	// TitlePhone is the phone-branch document <title> prefix (v11
	// title_user_findpass_phone, "手机找回密码" in zh-Hans).
	TitlePhone string `json:"title_user_findpass_phone,omitempty"`
	// TitleEmail is the email-branch document <title> prefix (v11
	// title_user_findpass_email, "邮箱找回密码" in zh-Hans).
	TitleEmail string `json:"title_user_findpass_email,omitempty"`
}

// LangValue returns the effective <html lang> attribute (Lang, else
// DefaultLang, else "zh-Hans").
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return defaultLang
}

// IsPhone reports whether the phone channel is active (v11 `ac == 'phone'`;
// any non-"phone" value is the email channel).
func (p Page) IsPhone() bool { return p.Ac == ChannelPhone }

// Channel returns the normalized channel echoed into `data-findpass-channel`
// (v11 always renders "phone" or "email").
func (p Page) Channel() string {
	if p.IsPhone() {
		return ChannelPhone
	}
	return ChannelEmail
}

// LangEnabled returns the comma-joined enabled-lang codes for the
// data-lang-enabled attribute (v11
// `front_langs()|map(l => l.code)|join(',')`).
func (p Page) LangEnabled() string {
	codes := make([]string, 0, len(p.Langs))
	for _, l := range p.Langs {
		if l.Code != "" {
			codes = append(codes, l.Code)
		}
	}
	return strings.Join(codes, ",")
}

// HasLangSwitch reports whether the auth language switch renders (v11
// `_auth_langs|length > 1`).
func (p Page) HasLangSwitch() bool { return len(p.Langs) > 1 }

// TitlePhoneOr returns the phone-branch title prefix, falling back to the
// zh-Hans title_user_findpass_phone text.
func (p Page) TitlePhoneOr() string {
	if p.TitlePhone != "" {
		return p.TitlePhone
	}
	return defaultTitlePhone
}

// TitleEmailOr returns the email-branch title prefix, falling back to the
// zh-Hans title_user_findpass_email text.
func (p Page) TitleEmailOr() string {
	if p.TitleEmail != "" {
		return p.TitleEmail
	}
	return defaultTitleEmail
}

// DocTitle returns the document <title> (v11
// `{{ ac == 'phone' ? theme_lang('title_user_findpass_phone', '手机找回密码')
// : theme_lang('title_user_findpass_email', '邮箱找回密码') }} - {{ site.name }}`).
// The " - " separator is always emitted, faithful to the Twig expression, so
// an empty SiteName still yields "手机找回密码 - ".
func (p Page) DocTitle() string {
	prefix := p.TitleEmailOr()
	if p.IsPhone() {
		prefix = p.TitlePhoneOr()
	}
	return prefix + " - " + p.SiteName
}

// Render executes the default theme findpass_msg template into w.
func Render(w io.Writer, p Page) error {
	return findpassTmpl.Execute(w, p)
}
