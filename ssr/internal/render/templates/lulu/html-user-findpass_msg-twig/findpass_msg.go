// Package findpassmsg renders the lulu (噜噜视频) theme find-password result
// page (v11 GET /user/findpass-msg → UserAuthPage::findpassMsg,
// theme/lulu/html/user/findpass_msg.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-findpass_msg-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/findpass_msg.twig, driven by
// UserAuthPage::findpassMsg at app/web/controller/UserAuthPage.php:154): the
// first screen — the document shell (title = `findpass_title - _doc_site`, the
// SEO meta description), the auth-gate status panel (`k-auth-gate--panel` /
// `k-auth-panel[role=status]` with the `findpass_title` heading, the result
// message `msg|default(findpass_msg_ok)` and the `findpass_to_login` button
// linking back to `/user/login`) — is fully server-rendered and readable and
// navigable without JavaScript. The page is the "code sent / reset applied"
// landing after the find-password code flow (`POST /api/auth/find-password/code`
// / `/reset`); the v11 template renders the same shell whether reached directly
// (default message) or with a flash `msg` override.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible. Acceptance G08: GET /user/index (guest) renders
//     with no page.canonical; the same holds for every /user/* page.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate
//     (opt-in), so the pages are per-user and structurally uncacheable. This
//     package performs no cache read/write either; render is stateless.
//
// Escaping contract (v11 findpass_msg.twig):
//
//   - `msg` (the result message) and `_doc_site` (the brand/site name) are
//     plain text and are escaped contextually by html/template (text/attribute),
//     matching v11's auto-escape. Nothing in this template is emitted raw.
//
// The i18n keys are hardcoded to their zh-Hans values, matching the sibling
// lulu packages' convention (the theme's first-screen text is zh-Hans; Lang
// only drives the <html lang> attribute). The three keys are:
// findpass_title ("找回密码"), findpass_msg_ok ("若账号存在，重置指引已发送或
// 已生效。") and findpass_to_login ("返回登录") — see theme/lulu/html/widget/
// i18n.twig:391,400,399.
//
// Out of scope / not wired here (deferred to the integrator/theme layer):
//
//   - the `ac` query parameter (email/phone) accepted by UserAuthPage::findpassMsg
//     is not rendered by the lulu template — it only drives the kanju variant's
//     form; this lulu slice therefore has no Ac field;
//   - the htmx soft-nav shell (data-boost + hx-boost:inherited on the full
//     base.twig <body>) and the auth-gate opener script (data-k-auth-gate is
//     consumed by app.js, never executed server-side) are progressive
//     enhancement — the first screen stays readable without JS;
//   - the full base.twig nav/sidebar/tabbar chrome and the sendCode/reset POST
//     endpoints are the integrator's assembly, not this render slice.
package findpassmsg

import (
	"embed"
	"html/template"
	"io"
)

//go:embed findpass_msg.html
var tmplFS embed.FS

var tmpl = template.Must(template.ParseFS(tmplFS, "findpass_msg.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultHeading is v11 i18n findpass_title (zh-Hans) "找回密码".
	defaultHeading = "找回密码"
	// defaultDesc is v11 i18n findpass_msg_ok (zh-Hans) "若账号存在，重置指引
	// 已发送或已生效。" — the msg|default fallback for the result message.
	defaultDesc = "若账号存在，重置指引已发送或已生效。"
	// toLoginLabel is v11 i18n findpass_to_login (zh-Hans) "返回登录" — the
	// back-to-sign-in button label.
	toLoginLabel = "返回登录"
	// loginPath is the fixed v11 back-to-sign-in link target (/user/login).
	loginPath = "/user/login"
)

// Page is the typed model for the lulu find-password result first screen.
// Every field that reaches the browser is escaped contextually by html/template.
// It deliberately has no Canonical/Robots/alternates/keywords fields: member
// pages are outside url_rule and must never emit page.canonical (08-member.md E
// + G08). The resolved SEO fields (title/description) and the optional result
// message are produced by the internal page API before rendering (the SSR
// process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>; when empty, DocTitle falls back
	// to "找回密码 - {SiteName}" (v11 findpass_msg.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Msg is the result message (v11 msg); empty renders the default
	// findpass_msg_ok copy.
	Msg string `json:"msg,omitempty"`
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle builds the document <title> (v11 `findpass_title - _doc_site`).
// An explicit Title wins; otherwise the heading is joined with SiteName, and a
// missing site name never leaves a dangling separator.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultHeading + " - " + p.SiteName
	}
	return defaultHeading
}

// Heading returns the in-page panel title (v11 T.t('findpass_title', lang)).
func (Page) Heading() string { return defaultHeading }

// Desc returns the result message (v11 msg|default(T.t('findpass_msg_ok',
// lang))): the explicit Msg when set, otherwise the default copy.
func (p Page) Desc() string {
	if p.Msg != "" {
		return p.Msg
	}
	return defaultDesc
}

// ToLogin returns the back-to-sign-in button label (v11 T.t('findpass_to_login',
// lang)).
func (Page) ToLogin() string { return toLoginLabel }

// LoginPath returns the back-to-sign-in link target (v11 /user/login).
func (Page) LoginPath() string { return loginPath }

// Render executes the lulu find-password result template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}
