// Package user_popedom renders the lulu (噜噜视频) theme member-center permission
// page first screen (我的权限/权限, served at GET /user/popedom — v11
// `UserGroupPage::popedom` → `ThemeRenderer::render('user/popedom', ...)`,
// `theme/lulu/html/user/popedom.twig`) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/popedom.twig — a three-line template
// that extends lulu/html/_generic/member.twig and sets
// page_title = T.t('pt_popedom', lang) = "权限" in zh-Hans): the first screen —
// the document shell (<title> "{权限} - {site}", the SEO description falling
// back to the site config), the k-page bar title and the server-rendered empty
// state — is fully server-rendered and readable without JavaScript. Unlike the
// default theme (which renders the full 我的权限 tree: the m-nav tab strip, the
// 用户有/无访问权限 legend and the per-type popedom rows in
// theme/default/html/user/popedom.twig), the lulu popedom page is a
// placeholder: it does NOT render the type tree, the action labels
// (list/detail/play/down/trysee) or the allowed/denied markers, even though
// `UserGroupPage::popedom` passes `types` (each entry carrying `name`/`mid`/
// `popedom`/`children`) into the theme context (the lulu stub ignores it and
// falls through to the generic member shell, which has no items for the page,
// hence the empty state). This is reproduced verbatim per B02 按 v11 现状复现 —
// the permission resolution itself (`UserAccessService::groupAllows`) and the
// default-theme tree rendering are owned by the server module and the default
// theme respectively; this package only renders the faithful lulu member
// shell. The un-rendered permission tree is a known v11 theme gap, listed here
// rather than silently "fixed".
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08,
// and the sibling lulu user package):
//
//  1. Member-center pages never emit <link rel="canonical"> or hreflang
//     <link rel="alternate">. v11 MemberPageController.baseEnvelope() omits
//     page.canonical/alternates for every member page, so no field of this
//     model carries a Canonical/Alternates value and the template renders none
//     — a canonical URL is structurally impossible. Member pages also carry no
//     robots meta (base.twig seo_meta only emits description/keywords, and the
//     lulu member stub never overrides the base meta block).
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), so the page is
//     per-user and structurally uncacheable. This package performs no cache
//     read/write either; render is stateless. The integrator must serve the
//     page with no-store headers.
//
// The lulu member shell (`_generic/member.twig`) differs from the lulu list
// shell (`_generic/list.twig`) reproduced by the sibling artdetailpwd and
// publishgroup slices: it has no k-page__back link and no k-page__title <h1>;
// it renders only the k-page bar title and then the items grid / body_html
// panel / empty state. For popedom none of items/body_html/empty_text are ever
// set, so the page always renders the bar title plus the empty state, whose
// literal v11 default is "这里会显示你的" + title ("这里会显示你的权限" in
// zh-Hans) — reproduced verbatim, including the awkward phrasing and the fact
// that the "这里会显示你的" prefix is a hardcoded Chinese literal that v11 does
// not localize for non-zh languages.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/popedom 302 到 /user/login
//     （v11 UserGroupPage::popedom → requireLogin → MemberPageGuard），以及
//     permission 树数据的真实装配（UserAccessService::groupAllows 逐分类判定）
//     —— 不在本切片（页壳渲染），由整合人在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让
//     内部页面 API 直接调用本包的 Render。
//  3. base.twig 的完整站点骨架（侧栏/顶导航/底 tabbar/主题脚本/主题广告/
//     htmx 渐进增强）不在本切片渲染，由整合人在统一站点骨架层补齐。
package user_popedom

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_popedom (zh-Hans) "权限", the page_title
	// the lulu popedom stub sets.
	defaultPageTitle = "权限"
	// emptyTextPrefix is the v11 member.twig empty-state prefix: the empty state
	// default is "这里会显示你的" + the resolved title (a hardcoded Chinese
	// literal in v11 that is not localized).
	emptyTextPrefix = "这里会显示你的"
)

//go:embed popedom.html
var popedomFS embed.FS

// popedomTmpl parses the embedded template; ParseFS names it by its base name
// ("popedom.html"), the name the shared renderer must dispatch to once the
// embed glob includes templates/lulu/html-user-popedom-twig/*.
var popedomTmpl = template.Must(template.ParseFS(popedomFS, "popedom.html"))

// Page is the typed model for the lulu theme member-center permission page
// first screen. Every field that reaches the browser is escaped contextually
// by html/template.
//
// It deliberately has no Canonical/Robots/Alternates fields: member pages are
// outside url_rule and must never emit page.canonical or hreflang alternates
// (08-member.md E + G08). The resolved SEO fields (title/description) are
// produced by the internal page API before rendering (the SSR process never
// talks to business storage). PageTitle and EmptyText default to the v11
// zh-Hans values on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block:
	// "{_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page bar title (v11 page_title = T.t('pt_popedom',
	// lang) = "权限" in zh-Hans); empty defaults to "权限".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "这里会显示你的" + PageTitle (v11 member.twig empty_text default).
	EmptyText string `json:"empty_text,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "权限" (v11 pt_popedom).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "权限" when empty).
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

// EmptyTextOr returns the empty-state placeholder, defaulting to v11's literal
// "这里会显示你的" + PageTitle (e.g. "这里会显示你的权限" in zh-Hans).
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return emptyTextPrefix + p.PageTitleOr()
}

// Render executes the lulu member-center permission page template into w.
// Defaults are applied to a local copy (language, page title and empty text) so
// the embedded template can read fields directly without mutating the caller's
// Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = p.EmptyTextOr()
	}
	return popedomTmpl.Execute(w, p)
}
