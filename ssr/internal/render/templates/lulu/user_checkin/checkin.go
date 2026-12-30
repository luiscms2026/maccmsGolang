// Package user_checkin renders the lulu (噜噜视频) theme member-center 每日签到
// page — the JavaScript-free first screen of GET /user/checkin — as an
// independent Go html/template page.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-checkin-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 (theme/lulu/html/user/checkin.twig — a three-line template
// that extends lulu/html/_generic/member.twig and sets page_title =
// T.t('pt_checkin', lang) = "签到" in zh-Hans, driven by
// app/web/controller/UserCheckin::checkin() at app/web/route/route.php:262):
// the lulu checkin page is a member placeholder — the document shell
// (<title> "{签到} - {site}", the SEO description/keywords from the site config
// fallback), the k-page title bar and the server-rendered empty state
// ("这里会显示你的签到") — fully rendered and readable without JavaScript.
// Unlike the default theme (whose checkin.twig renders the full sign-in UI:
// the streak counter, the milestone grid, the 签到/今日已签到 CTA and the 签到
// 规则 list, driven by the sign payload and /api/sign/*), the lulu checkin.twig
// stub ignores the sign data the controller passes and falls through to the
// generic member shell, which has no items and no body_html for the checkin
// page, hence the empty state. This is reproduced verbatim per B02 按 v11 现状
// 复现 — the sign behaviour itself lives in server/service/points/sign and the
// frontend API (POST /api/sign/checkin, GET /api/sign/info), and this package
// only renders the faithful lulu checkin shell; the un-rendered sign data is a
// known v11 theme gap, listed here rather than silently "fixed".
//
// Guest accessibility (a deliberate difference from the login-gated member
// stubs like 提现): v10 User.php:22-24 lists checkin in guestAllowedGetActions
// (issue #1300), so UserCheckin::checkin() uses optionalLogin() — a guest is
// rendered the same placeholder shell without the sign payload, a signed-in
// member additionally gets sign = SignInService::info(user.id). Both branches
// render the identical lulu shell because member.twig never consumes `sign`;
// the guest/member distinction therefore has no render half in this slice —
// it is an integrator-side page-guard decision (no 302 for checkin).
//
// The sign payload shape (SignInService::info(): signed_today/serial_days/
// checkin_points/signed_dates/milestones) is documented for the integrator but
// intentionally absent from the render model, because the v11 lulu checkin stub
// never renders it.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical"> or hreflang
//     alternates. v11 MemberPageController.baseEnvelope() omits page.canonical
//     and page.alternates for every member page
//     (app/web/controller/MemberPageController.php:39), so Page has no
//     Canonical/Alternates field and the template renders none — a canonical
//     URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), and /user/checkin is
//     a per-user private page, so this package performs no cache read/write.
//
// The model is self-contained (the SSR and server modules are separate Go
// modules): the integrator maps the member-page envelope SiteName/Lang and the
// resolved SEO description/keywords straight into this Page.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：/user/checkin 是游客可进页面（v10 guestAllowedGetActions 含
//     checkin，issue #1300），不需要 302 跳登录；由整合人在 SSR 路由层按
//     optionalLogin 语义处理（与 login-gated 的 /user/cash 等不同）。
//  2. 数据源：本页首屏由整合人把 member-page envelope（site.name/lulu_brand.name
//     与 site description/keywords）映射进本包 Page；v11 UserCheckin::checkin()
//     注入的 sign 数据 lulu 主题不渲染，无需映射（仅 GET /api/sign/info 前台
//     内部 API 使用，属 08-member/D18 接线）。
//  3. render.Render 的 embed 通配不递归 templates/lulu/html-user-checkin-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package user_checkin

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_checkin (zh-Hans) "签到", the page_title
	// the lulu checkin stub sets via T.t('pt_checkin', lang).
	defaultPageTitle = "签到"
	// defaultEmptyPrefix is the v11 _generic/member.twig empty-state prefix
	// ("这里会显示你的" ~ _title).
	defaultEmptyPrefix = "这里会显示你的"
)

//go:embed checkin.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "checkin.html"))

// Page is the typed model for the lulu theme 每日签到 page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords) are produced by the
// internal page API before rendering (the SSR process never talks to business
// storage). Member-center pages never carry canonical/robots/alternates, so
// those are deliberately not part of this model (see the package doc).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block
	// "{_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig site
	// keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page bar title text (v11 page_title =
	// T.t('pt_checkin', lang) = "签到" in zh-Hans); empty defaults to "签到".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "这里会显示你的" + PageTitle (v11 _generic/member.twig empty_text
	// default '这里会显示你的' ~ _title).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the optional server-side error state. When non-empty the empty
	// state is replaced by a single escaped error notice, so the integrator can
	// render a friendly first screen for a failed member page instead of a bare
	// HTTP error. The v11 lulu checkin page has no error branch (a guard/query
	// failure is handled before rendering), so this is a render-half convenience
	// carried for parity with the sibling lulu slices.
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "签到" (v11 pt_checkin).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "签到" when empty).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// EmptyTextOr returns the empty-state placeholder, defaulting to
// "这里会显示你的" + the resolved page title (v11 _generic/member.twig
// empty_text default '这里会显示你的' ~ _title).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyPrefix + p.PageTitleOr()
}

// Render executes the lulu 每日签到 template into w. Defaults are applied to a
// local copy (language and page title) so the embedded template can read
// fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return templates.ExecuteTemplate(w, "checkin.html", p)
}
