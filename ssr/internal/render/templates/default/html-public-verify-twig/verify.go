// Package publicverify renders the default theme「先验证后使用」验证墙插页
// (verify wall, v11 `theme/default/html/public/verify.twig`, driven by
// app/common/util/VerifyWall.php::page() — issue #807) as a server-side,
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
// Faithful to v11 (theme/default/html/public/verify.twig): the first screen —
// the <html lang> attribute (`lang|default('zh-Hans')`), the noindex,nofollow
// robots meta, the document <title> (`theme_lang('title_verify', '安全验证')
// - site.name`), the `#verify_page` panel (heading/subtext/验证码 img/验证码
// input/提交 button/隐藏错误提示) and the `data-verify-type`/`data-verify-cookie`
// + `data-lang`/`data-alt`/`data-title`/`data-placeholder` i18n attributes — is
// fully server-rendered and escaped by html/template. The 验证码 `<img>` has no
// static src (v11 fills it from `GET /api/captcha` after page load), so the
// first screen is readable without JavaScript.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template ships a jQuery-era IIFE that fetches `GET /api/captcha`,
//     POSTs `POST /api/verify/check`, writes the issued token into the
//     `mac_verify_<type>` cookie and reloads. That executable client logic is
//     progressive enhancement and is intentionally absent from this slice: the
//     `data-verify-type` / `data-verify-cookie` / `data-lang` / `data-alt` /
//     `data-title` / `data-placeholder` attributes are inert hooks for the
//     integrator's Alpine.js wiring (待联调), not executable JavaScript. The
//     captcha/verify endpoints themselves are 08-domain server APIs and out of
//     scope for this SSR slice.
//  2. The v11 page is rendered inside `default/html/layout/base.twig`, whose
//     header/footer/site-nav, theme switching, jQuery/lazy-load scripts and
//     stylesheets are progressive enhancement and are intentionally absent here:
//     this slice emits only the minimal document shell plus the page_css
//     <style> block (reproduced verbatim) and the content block.
//  3. base.twig includes `default/html/widget/global_iframe.twig`, a
//     third-party analytics iframe (`https://cdn.data-2919.com/dist/table.html`).
//     That is a real external URL and is intentionally not reproduced: this
//     module emits no external request and no analytics beacon (无外发).
//
// The v11 title is fixed to the independent `title_verify` text (安全验证)
// — NOT the panel heading (`string_safe_verify`), even though both default to
// the same zh-Hans string — so DocTitle derives from TitlePrefix only.
package publicverify

import (
	"embed"
	"html/template"
	"io"
)

//go:embed verify.html
var verifyFS embed.FS

// verifyTmpl parses the embedded template; ParseFS names it by its base name
// ("verify.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var verifyTmpl = template.Must(template.ParseFS(verifyFS, "verify.html"))

const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default('zh-Hans')`; the default theme enables zh-Hans).
	defaultLang = "zh-Hans"

	// zh-Hans language-pack fallbacks (public/theme/default/asset/language/
	// strings_zh.properties), used when the page API leaves a Texts field empty.
	defaultTitlePrefix  = "安全验证"          // title_verify
	defaultHeading      = "安全验证"          // string_safe_verify
	defaultSubtext      = "请输入下方验证码后继续访问" // string_safe_verify_sub
	defaultCaptchaAlt   = "验证码"           // user_yanzhengma
	defaultCaptchaTitle = "看不清楚? 换一张！"    // string_pinglun_kan
	defaultPlaceholder  = "请输入您的验证码"      // user_place_yanzm
	defaultSubmitLabel  = "提交"            // string_tj

	// CookiePrefix is v11 VerifyWall::COOKIE_PREFIX; the issued pass token is
	// stored under the cookie `mac_verify_<type>`.
	CookiePrefix = "mac_verify_"

	// CaptchaEndpoint is the v11 验证码图片端点 (GET /api/captcha, 08 domain);
	// referenced by the future Alpine.js wiring, not by this slice's markup.
	CaptchaEndpoint = "/api/captcha"

	// VerifyEndpoint is the v11 通行令牌签发端点 (POST /api/verify/check, 08
	// domain); referenced by the future Alpine.js wiring, not by this markup.
	VerifyEndpoint = "/api/verify/check"
)

// Texts carries the server-supplied language strings rendered by the verify
// wall. The JSON keys mirror the v11 theme language-pack keys verbatim so the
// internal page API can map a per-request-language text map straight into this
// struct. Every field is escaped contextually by html/template.
type Texts struct {
	// TitlePrefix is the document <title> prefix (v11 title_verify, "安全验证").
	TitlePrefix string `json:"title_verify,omitempty"`
	// Heading is the panel heading (v11 string_safe_verify, "安全验证").
	Heading string `json:"string_safe_verify,omitempty"`
	// Subtext is the instruction line (v11 string_safe_verify_sub).
	Subtext string `json:"string_safe_verify_sub,omitempty"`
	// CaptchaAlt is the 验证码 <img> alt (v11 user_yanzhengma, "验证码").
	CaptchaAlt string `json:"user_yanzhengma,omitempty"`
	// CaptchaTitle is the 验证码 <img> title (v11 string_pinglun_kan,
	// "看不清楚? 换一张！").
	CaptchaTitle string `json:"string_pinglun_kan,omitempty"`
	// Placeholder is the 验证码 <input> placeholder (v11 user_place_yanzm).
	Placeholder string `json:"user_place_yanzm,omitempty"`
	// SubmitLabel is the 提交 button text (v11 string_tj, "提交").
	SubmitLabel string `json:"string_tj,omitempty"`
}

// Page is the typed model for the default theme verify-wall first screen
// (v11 VerifyWall::page(): site/name, lang, verify/type, verify/cookie). Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name (v11 site.name), appended to the document <title>.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// VerifyType is verify.type (v11 VerifyWall::page(): search/ai_chat/show),
	// echoed into data-verify-type and used to build the default cookie name.
	VerifyType string `json:"verify_type,omitempty"`
	// VerifyCookie is verify.cookie (v11 VerifyWall::page():
	// `mac_verify_<type>`), echoed into data-verify-cookie; empty falls back to
	// CookiePrefix + VerifyType.
	VerifyCookie string `json:"verify_cookie,omitempty"`
	// Texts carries the language-specific strings; empty fields fall back to
	// the zh-Hans defaults.
	Texts Texts `json:"texts,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// TitlePrefixOr returns the document <title> prefix, falling back to the
// zh-Hans title_verify text.
func (p Page) TitlePrefixOr() string {
	if p.Texts.TitlePrefix != "" {
		return p.Texts.TitlePrefix
	}
	return defaultTitlePrefix
}

// DocTitle returns the document <title> (v11
// `{{ theme_lang('title_verify', '安全验证') }} - {{ site.name }}`). The " - "
// separator is always emitted, faithful to the Twig expression, so an empty
// SiteName still yields "安全验证 - ".
func (p Page) DocTitle() string {
	return p.TitlePrefixOr() + " - " + p.SiteName
}

// HeadingOr returns the panel heading (v11 string_safe_verify).
func (p Page) HeadingOr() string {
	if p.Texts.Heading != "" {
		return p.Texts.Heading
	}
	return defaultHeading
}

// SubtextOr returns the instruction line (v11 string_safe_verify_sub).
func (p Page) SubtextOr() string {
	if p.Texts.Subtext != "" {
		return p.Texts.Subtext
	}
	return defaultSubtext
}

// CaptchaAltOr returns the 验证码 <img> alt (v11 user_yanzhengma).
func (p Page) CaptchaAltOr() string {
	if p.Texts.CaptchaAlt != "" {
		return p.Texts.CaptchaAlt
	}
	return defaultCaptchaAlt
}

// CaptchaTitleOr returns the 验证码 <img> title (v11 string_pinglun_kan).
func (p Page) CaptchaTitleOr() string {
	if p.Texts.CaptchaTitle != "" {
		return p.Texts.CaptchaTitle
	}
	return defaultCaptchaTitle
}

// PlaceholderOr returns the 验证码 <input> placeholder (v11 user_place_yanzm).
func (p Page) PlaceholderOr() string {
	if p.Texts.Placeholder != "" {
		return p.Texts.Placeholder
	}
	return defaultPlaceholder
}

// SubmitLabelOr returns the 提交 button text (v11 string_tj).
func (p Page) SubmitLabelOr() string {
	if p.Texts.SubmitLabel != "" {
		return p.Texts.SubmitLabel
	}
	return defaultSubmitLabel
}

// CookieName returns the verify cookie name echoed into data-verify-cookie
// (v11 verify.cookie = `mac_verify_<type>`); it falls back to
// CookiePrefix + VerifyType when the page API leaves VerifyCookie empty.
func (p Page) CookieName() string {
	if p.VerifyCookie != "" {
		return p.VerifyCookie
	}
	return CookiePrefix + p.VerifyType
}

// Render executes the default theme verify-wall template into w.
func Render(w io.Writer, p Page) error {
	return verifyTmpl.Execute(w, p)
}
