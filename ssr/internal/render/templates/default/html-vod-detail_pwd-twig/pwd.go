// Package voddetailpwd renders the default theme's 影片详情访问密码门 (vod
// detail password gate) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/vod/detail_pwd.twig, which is a one-line
// include of theme/default/html/widget/vod_pwd_gate.twig with
// `{dimension: 'view'}`; driven by Vod::show() when issue #805's
// `detailPassword()` reports `pending`): the first screen — the <html lang>
// attribute + data-lang-routed marker, the noindex,nofollow robots meta, the
// document <title> (`theme_lang('title_notice', '系统提示') - vod.name -
// site.name`), the theme_lang_meta mac-title-lang meta, the #vod-pwd-gate
// panel (data-action/data-dimension, the hint line, the password <input> +
// 提交 button, the hidden error tip and the password tip with 获取密码 link
// and/or 密码： text) — is fully server-rendered and escaped by html/template.
//
// The form's submit action is the fixed v11 endpoint for the 详情 password
// (`/api/vods/{id}/password`, dimension=view); the play/down variants
// (player_pwd / downer_pwd) and the art variant (art/detail_pwd.twig with
// mid=art) are separate slices owned by other packages, not this one.
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 widget ships an inline IIFE that POSTs `pwd` to the resolved
//     data-action and reloads the page on 2xx (or writes 操作太频繁/密码错误/
//     网络错误 into #vod-pwd-err), plus jQuery/i18n/lang-switch scripts. That
//     executable client logic is progressive enhancement and is intentionally
//     absent from this slice: the `data-action` / `data-dimension` /
//     `data-lang` / `data-placeholder` attributes are inert hooks for the
//     integrator's Alpine.js wiring (待联调), not executable JavaScript.
//     The password-check endpoint itself is a D02-domain server API and out of
//     scope for this SSR slice.
//  2. The v11 widget includes `default/html/widget/global_iframe.twig`, a
//     third-party analytics iframe (`https://cdn.data-2919.com/dist/table.html`).
//     That is a real external URL and is intentionally not reproduced: this
//     module emits no external request and no analytics beacon (无外发).
//  3. html/template's contextual URL filter neutralizes unsafe URL schemes in
//     the 获取密码 link href, so a `javascript:` password.url is rendered as
//     `#ZgotmplZ` rather than an executable javascript: link (the documented,
//     tested behaviour of this module's shared renderer). A normal https URL
//     passes through unchanged.
//
// The model re-declares the render half of the detail-password payload; the
// SSR module and the server module are separate Go modules, so this package
// re-declares the model instead of importing it — the integrator maps the page
// API's payload straight into Page.
package voddetailpwd

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
)

//go:embed pwd.html
var pwdFS embed.FS

// pwdTmpl parses the embedded template; ParseFS names it by its base name
// ("pwd.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var pwdTmpl = template.Must(template.ParseFS(pwdFS, "pwd.html"))

const (
	// defaultLang is the <html lang> attribute default (v11 the default theme
	// enables zh-Hans; the widget's controller always sets an active lang).
	defaultLang = "zh-Hans"

	// Dimension is the v11 detail password gate dimension: `view` (the 详情
	// password; play/down are separate slices). It is echoed into
	// data-dimension and drives the `/password` action suffix.
	Dimension = "view"

	// actionURLFmt builds the v11 fixed 详情 password endpoint
	// `/api/vods/{id}/password` (widget: '/api/' ~ mid ~ 's/' ~ id ~
	// '/password' for dimension=view, mid=vod).
	actionURLFmt = "/api/vods/%d/password"

	// zh-Hans language-pack fallbacks (public/theme/default/asset/language/
	// strings_zh.properties), used when the page API leaves Texts empty.
	defaultTitleNotice = "系统提示" // title_notice

	// titleNoticeKey is the v11 theme_lang() key recorded by theme_lang_meta()
	// (the only server-resolved string on this page; the remaining strings are
	// hard-coded zh-Hans text with data-lang/data-placeholder keys).
	titleNoticeKey = "title_notice"
)

// Texts carries the server-supplied language strings rendered by the gate.
// The JSON keys mirror the v11 theme language-pack keys verbatim so the
// internal page API can map a per-request-language text map straight into this
// struct. Every field is escaped contextually by html/template.
type Texts struct {
	// TitleNotice is the document <title> prefix (v11 title_notice, "系统提示"),
	// resolved server-side by theme_lang().
	TitleNotice string `json:"title_notice,omitempty"`
}

// Vod is the vod identity the gate is protecting (v11 `_item`). The gate only
// needs id (for the password endpoint) and name (for the document title).
type Vod struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
}

// Password carries the v11 password payload (VodPublicService::detailPassword):
// URL is pwd_url (获取密码地址 — when set, v11 hides the text and links out);
// Text is pwd (shown inline only when URL is empty).
type Password struct {
	// URL is the 获取密码地址 (v11 password.url = vod.pwd_url). When non-empty
	// the gate renders the 点击获取密码 link and hides Text.
	URL string `json:"url,omitempty"`
	// Text is the plaintext password (v11 password.text = vod.pwd, only
	// populated when URL is empty).
	Text string `json:"text,omitempty"`
}

// Page is the typed model for the default theme vod detail password gate
// first screen. Every field that reaches the browser is escaped contextually
// by html/template.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives the data-lang-routed marker.
	Lang string `json:"lang,omitempty"`
	// Vod is the vod identity (v11 vod; the widget binds _item = vod).
	Vod Vod `json:"vod,omitempty"`
	// Password is the password payload (v11 password: {url, text}).
	Password Password `json:"password,omitempty"`
	// Texts carries the language-specific strings; empty fields fall back to
	// the zh-Hans defaults.
	Texts Texts `json:"texts,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans). v11
// renders `lang="{{ lang }}"` directly, but the controller always sets an
// active language; an empty model Lang falls back to the theme default.
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// HasLangRouted reports whether the page is language-prefix routed (v11
// `{% if lang is defined and lang %} data-lang-routed="1"{% endif %}`).
func (p Page) HasLangRouted() bool { return p.Lang != "" }

// TitleNoticeOr returns the document <title> prefix, falling back to the
// zh-Hans title_notice text.
func (p Page) TitleNoticeOr() string {
	if p.Texts.TitleNotice != "" {
		return p.Texts.TitleNotice
	}
	return defaultTitleNotice
}

// DocTitle returns the document <title> (v11
// `{{ theme_lang('title_notice', '系统提示') }} - {{ _item.name }} -
// {{ site.name }}`). The " - " separators are always emitted, faithful to the
// Twig expression, so an empty name/site still yields "系统提示 -  - ".
func (p Page) DocTitle() string {
	return p.TitleNoticeOr() + " - " + p.Vod.Name + " - " + p.SiteName
}

// ActionURL returns the fixed 详情 password endpoint echoed into data-action
// (v11 widget: `/api/vods/{id}/password` for dimension=view, mid=vod).
func (p Page) ActionURL() string {
	return fmt.Sprintf(actionURLFmt, p.Vod.ID)
}

// DimensionValue returns the v11 gate dimension echoed into data-dimension
// (always "view" for this slice; play/down are separate packages).
func (p Page) DimensionValue() string { return Dimension }

// HasURL reports whether the gate renders the 获取密码 link (v11
// `{% if password.url %}`).
func (p Page) HasURL() bool { return p.Password.URL != "" }

// HasText reports whether the gate renders the inline 密码： text (v11
// `{% if password.text %}`).
func (p Page) HasText() bool { return p.Password.Text != "" }

// LangMetaJSON returns the JSON-encoded theme_lang() usage recorded by the v11
// `theme_lang_meta()` meta tag: `[["title_notice", <text>, []]]` (each record is
// the `[key, text, vars]` tuple of ThemeExtension::$themeLangUsed; vars is
// always an empty array on this page). The attribute is escaped contextually
// by html/template; the browser entity-decodes it back into valid JSON for the
// integrator's i18n script.
func (p Page) LangMetaJSON() string {
	b, err := json.Marshal([][]any{{titleNoticeKey, p.TitleNoticeOr(), []any{}}})
	if err != nil {
		return "[]"
	}
	return string(b)
}

// Render executes the default theme vod detail password gate template into w.
func Render(w io.Writer, p Page) error {
	return pwdTmpl.Execute(w, p)
}
