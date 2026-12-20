// Package usersub renders the kanju (看剧) theme member sub-page shells — the
// JavaScript-free first screens of the GET /user/* member sub-pages (the
// "user_sub" page-matrix group). This package implements the two find-password
// shells: GET /user/findpass (UserAuthPage/findpass, template user/findpass)
// in findpass.go and GET /user/findpass-msg (UserAuthPage/findpassMsg,
// template user/findpass_msg) in findpass_msg.go, each as an independent Go
// html/template page with a same-package callable render entrypoint.
//
// It is a self-contained feature slice, like the sibling kanju user package:
// it owns the typed page model, the embedded html/template and the render
// entrypoint. It is not wired into the shared render package (render.Render
// drives the minimal page.Model against templates/*.html and its embed glob
// does not recurse into templates/kanju/user_sub/*), so the internal page API
// must render these pages through this package directly — that wiring is
// pending integration (待联调). It does not touch any public template,
// registry, route, menu or shared model.
//
// Faithful to v11 (theme/kanju/html/user/findpass.twig + widget/i18n.twig,
// driven by app/web/controller/UserAuthPage.php:144): the document shell, the
// title, the panel heading/description and the find-password form (账号/密保
// 问题/密保答案/新密码/确认新密码 + 立即找回/返回登录) are fully
// server-rendered. The v11 progressive-enhancement hooks — the submit
// interception (data-k-findpass-form), the error slot (data-k-findpass-err)
// and the switch-to-login button (data-k-login) — are emitted as inert data-k
// attributes that Alpine.js/htmx consume later, so the first screen stays
// readable and navigable without JavaScript.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible. Acceptance G08: member pages render with no
//     page.canonical.
//  2. Member pages never enter the page cache. v11's MemberPageController and
//     its subclasses never call PageCacheGate (opt-in), so the page is per-user
//     and structurally uncacheable. This package performs no cache read/write
//     either; render is stateless.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归
//     `templates/kanju/user_sub/*.html`，本包模板尚未进入受信模板集，需整合
//     人扩展 render 的 dispatch 或让内部页面 API 直接调用本包的 RenderFindpass。
//  2. 找回密码提交走既有 JSON 端点（POST /api/auth/find-password），表单
//     `action="/user/findpass"` 是 v11 无 JS 回退地址（POST 由旧入口转发），
//     属 SSR 路由/旧入口边界，不在本页壳切片。
//  3. 页面 API 需为 kanju 主题 /user/findpass 命中 "miss" 时返回本包
//     FindpassPage 模型 JSON（site_name/title/description/lang/page_title/
//     error），并按主题分发到本包的 RenderFindpass 入口。
package usersub

import (
	"embed"
	"html/template"
	"io"
)

//go:embed findpass.html
var findpassFS embed.FS

var templates = template.Must(template.ParseFS(findpassFS, "findpass.html"))

const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "找回密码" // v11 i18n.twig findpass_title (zh-Hans)
)

// Envelope is the shared member sub-page envelope. It deliberately has no
// Canonical/Robots/alternates fields: member pages are outside url_rule and
// must never emit page.canonical (08-member.md E + G08). Every field that
// reaches the browser is escaped contextually by html/template.
type Envelope struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "{PageTitle} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback). Empty omits the meta tag.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
}

// langAttr returns the html lang attribute value, defaulting to zh-Hans.
func (e Envelope) langAttr() string {
	if e.Lang != "" {
		return e.Lang
	}
	return defaultLang
}

// docTitle builds the document <title> (v11 "{page_title} - {site_name}").
// An explicit Title wins; otherwise the page heading is joined with SiteName.
func (e Envelope) docTitle(pageTitle, defaultTitle string) string {
	if e.Title != "" {
		return e.Title
	}
	pt := pageTitle
	if pt == "" {
		pt = defaultTitle
	}
	if e.SiteName != "" {
		return pt + " - " + e.SiteName
	}
	return pt
}

// FindpassPage renders GET /user/findpass, the 密保问答找回密码 page shell.
// v11 (UserAuthPage::findpass) renders this page unconditionally — guests and
// signed-in members both see the same shell, with no login gate and no
// per-user data — so the model carries only the shared envelope plus the
// optional server-rendered error. It has no Canonical field — see the package
// doc.
type FindpassPage struct {
	Envelope
	// PageTitle is the panel heading (v11 T.t('findpass_title', lang)); empty
	// defaults to "找回密码".
	PageTitle string `json:"page_title,omitempty"`
	// Error is an optional server-rendered failure message shown in the
	// data-k-findpass-err slot (the v11 slot is emitted `hidden` and filled by
	// JS after a failed submit; when the page API surfaces a prior failure it
	// is rendered here, escaped, without the `hidden` attribute).
	Error string `json:"error,omitempty"`
}

// DocTitle builds the document <title> for the /user/findpass shell.
func (p FindpassPage) DocTitle() string { return p.Envelope.docTitle(p.PageTitle, defaultPageTitle) }

// LangAttr returns the html lang attribute value.
func (p FindpassPage) LangAttr() string { return p.Envelope.langAttr() }

// Heading returns the panel heading, defaulting to "找回密码".
func (p FindpassPage) Heading() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// RenderFindpass executes the /user/findpass template into w.
func RenderFindpass(w io.Writer, p FindpassPage) error {
	return templates.ExecuteTemplate(w, "findpass.html", p)
}
