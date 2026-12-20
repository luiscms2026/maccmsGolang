// Package vodcopyright renders the default theme's 版权提示页 (copyright-notice
// page, GET /vod/copyright/{id} and GET /:lang/vod/copyright/{id}, v11
// Vod::copyright, theme/default/html/vod/copyright.twig, issue #261) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/vod/copyright.twig): the first screen —
// the document title (title_notice "系统提示" + " - " + vod.name + " - " +
// site.name), the noindex,nofollow robots meta, the notice panel (heading
// string_xitonts "系统提示...", the string_qinaidyh "亲爱的用户：" line, the
// notice body 【vod.name】+ copyright.notice, and, only when copyright.jump_url
// is non-empty, the redirect line — string_yemianzid "页面自动", the string_jump
// "跳转" link with id="copyright-jump" and data-wait, and the string_dengdai
// "等待时间：" label with the countdown number <b id="copyright-wait">) — is
// fully server-rendered and readable without JavaScript. The `data-lang`
// attributes are emitted verbatim so the integrator's lang-switch.js runtime can
// swap the strings client-side later; the zh-Hans text is server-rendered as the
// fallback content, exactly like v11.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template. The jump target is additionally normalized by
// safeJumpURL (reproducing v11 CopyrightNoticeService::safeJumpUrl): only
// http(s) absolute URLs and in-site paths (a leading "/" not followed by "/")
// are kept, so javascript:/data:/protocol-relative URLs are emptied and the
// redirect line is not rendered at all — matching v11's security tightening
// rather than relying on html/template's #ZgotmplZ neutralization.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template extends base.twig, whose layout ships the full site
//     header/footer, theme CSS/JS bundles and a third-party analytics iframe
//     (global_iframe.twig → https://cdn.data-2919.com/dist/table.html). This
//     slice emits a minimal standalone document (the default-theme shell) and
//     no external request or analytics beacon — the same policy as the sibling
//     default page slices (vod/show, plot detail, jump, verify, 404).
//  2. The v11 template ships an inline countdown IIFE that decrements
//     <b id="copyright-wait"> every second and then assigns location.href to
//     the resolved #copyright-jump href. Executable scripts are progressive
//     enhancement in the SSR slice (the same policy as public/jump), so the
//     IIFE is not emitted here. The id="copyright-jump" / id="copyright-wait" /
//     data-wait attributes are preserved verbatim so the integrator's
//     Alpine.js layer can wire the countdown against them; the "跳转" link is
//     fully usable without JavaScript.
//
// The model re-declares the render half of the copyright page payload; the SSR
// module and the server module are separate Go modules, so this package
// re-declares the model instead of importing it — the integrator maps the page
// API's copyright payload straight into Page.
package vodcopyright

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

// v11 zh-Hans 文案（theme/default/asset/language/strings_zh.properties）与
// CopyrightNoticeService 固定值。
const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default(site.default_lang)`; the default theme enables zh-Hans).
	defaultLang = "zh-Hans"
	// TitleNotice is the v11 title_notice zh-Hans text ("系统提示"), the
	// document <title> prefix.
	TitleNotice = "系统提示"
	// HeadingNotice is the v11 string_xitonts zh-Hans text ("系统提示..." with
	// three ASCII dots), the notice-panel heading.
	HeadingNotice = "系统提示..."
	// DearUser is the v11 string_qinaidyh zh-Hans text ("亲爱的用户：" with a
	// full-width colon).
	DearUser = "亲爱的用户："
	// AutoJump is the v11 string_yemianzid zh-Hans text.
	AutoJump = "页面自动"
	// JumpLink is the v11 string_jump zh-Hans text.
	JumpLink = "跳转"
	// WaitLabel is the v11 string_dengdai zh-Hans text ("等待时间：" with a
	// full-width colon).
	WaitLabel = "等待时间："
	// DefaultWaitSeconds is the v11 CopyrightNoticeService::payload fixed wait
	// value (3 seconds).
	DefaultWaitSeconds = 3
)

//go:embed copyright.html
var copyrightFS embed.FS

// copyrightTmpl parses the embedded template; ParseFS names it by its base name
// ("copyright.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var copyrightTmpl = template.Must(template.ParseFS(copyrightFS, "copyright.html"))

// Page is the typed model for the default theme copyright-notice first screen.
// Every field that reaches the browser is escaped contextually by html/template;
// the jump target is additionally normalized by safeJumpURL.
type Page struct {
	// SiteName is site.name, the document <title> suffix (v11
	// `{{ vod.name }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives data-lang-routed="1".
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical; Vod::copyright sets
	// it to the literal "/vod/{id}", not a url_rule template). Rendered only
	// when non-empty.
	Canonical string `json:"canonical,omitempty"`

	// Vod is the vod entity (only the render-half the page needs: id + name).
	Vod Vod `json:"vod"`
	// Copyright is the notice payload (notice / jump_url / wait_seconds).
	Copyright Copyright `json:"copyright"`
}

// Vod is the render-half of the vod entity needed by the copyright page.
type Vod struct {
	// ID is the vod id (v11 vod.id; used only to derive the canonical default).
	ID int64 `json:"id"`
	// Name is the vod name (v11 vod.name), rendered in <title>, the notice
	// body 【name】 and escaped contextually.
	Name string `json:"name"`
}

// Copyright is the v11 `copyright` template block (CopyrightNoticeService::
// payload): the site-wide notice text, the sanitized jump target and the fixed
// countdown seconds.
type Copyright struct {
	// Notice is site.copyright_notice, appended after 【vod.name】.
	Notice string `json:"notice,omitempty"`
	// JumpURL is vod.jump_url; it is normalized by safeJumpURL at render time,
	// and when empty the redirect line is omitted entirely (v11
	// `{% if copyright.jump_url %}`).
	JumpURL string `json:"jump_url,omitempty"`
	// WaitSeconds is the countdown number of seconds (v11 wait_seconds, fixed
	// to 3 by CopyrightNoticeService); values <= 0 fall back to 3.
	WaitSeconds int `json:"wait_seconds,omitempty"`
}

// TitleOr returns the v11 vod/copyright.twig document <title>:
//
//	title_notice("系统提示") ~ " - " ~ vod.name ~ " - " ~ site.name
//
// The concatenation is unconditional, exactly like the v11 title block
// (`{{ theme_lang('title_notice', '系统提示') }} - {{ vod.name }} - {{ site.name }}`):
// an empty name or site still yields the literal spacing/suffix.
func (p Page) TitleOr() string {
	return TitleNotice + " - " + p.Vod.Name + " - " + p.SiteName
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return defaultLang
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// CanonicalOr returns the canonical URL: the pre-resolved Canonical, else the
// v11 literal fallback "/vod/{id}" (Vod::copyright hard-codes page.canonical to
// `/vod/{id}`, independent of the url_rule.vod template).
func (p Page) CanonicalOr() string {
	if p.Canonical != "" {
		return p.Canonical
	}
	return fmt.Sprintf("/vod/%d", p.Vod.ID)
}

// SafeJumpURL returns the sanitized jump target, reproducing v11
// CopyrightNoticeService::safeJumpUrl: only http(s) absolute URLs and in-site
// paths (a leading "/" not followed by "/") are kept; javascript:, data:,
// protocol-relative (//) and whitespace-containing URLs are emptied.
func (p Page) SafeJumpURL() string {
	return safeJumpURL(p.Copyright.JumpURL)
}

// HasJump reports whether the redirect line renders (v11
// `{% if copyright.jump_url %}`: only a non-empty, safe jump target).
func (p Page) HasJump() bool { return p.SafeJumpURL() != "" }

// WaitValue returns the countdown number (v11 wait_seconds), falling back to 3
// when the page API leaves it at its zero value.
func (p Page) WaitValue() int {
	if p.Copyright.WaitSeconds > 0 {
		return p.Copyright.WaitSeconds
	}
	return DefaultWaitSeconds
}

// safeJumpURL reproduces v11 CopyrightNoticeService::safeJumpUrl: the URL is
// kept only when it is an http(s) absolute address or an in-site path (a
// leading "/" not followed by "/") with no whitespace anywhere; anything else
// (javascript:, data:, protocol-relative //) is emptied. Go's regexp (RE2) has
// no lookahead, so the "leading / not followed by /" rule is spelled out
// explicitly instead of the v11 lookahead expression.
func safeJumpURL(u string) string {
	if u == "" || strings.ContainsAny(u, " \t\r\n\v\f") {
		return ""
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "http://") {
		if len(u) > len("http://") {
			return u
		}
		return ""
	}
	if strings.HasPrefix(lower, "https://") {
		if len(u) > len("https://") {
			return u
		}
		return ""
	}
	if strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") && len(u) > 1 {
		return u
	}
	return ""
}

// Render executes the default theme copyright-notice template into w. Write
// errors propagate so the SSR handler can map a non-nil error to the controlled
// error page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return copyrightTmpl.Execute(w, p)
}
