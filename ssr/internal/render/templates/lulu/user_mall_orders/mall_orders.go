// Package user_mall_orders renders the lulu (噜噜视频) theme member-center mall
// redemption orders page (我的商城兑换订单, served at GET /user/mall-orders —
// v11 UserMall::mallOrders → ThemeRenderer::render('user/mall_orders', ...),
// theme/lulu/html/user/mall_orders.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-mall_orders-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/mall_orders.twig — a three-line
// template that extends lulu/html/_generic/member.twig and sets
// page_title = T.t('pt_member', lang) = "会员中心" in zh-Hans): the first
// screen — the document shell (<title> "{会员中心} - {site}", the SEO
// description/keywords resolved by widget/seo_meta.twig falling back to the
// site config), the k-page bar (title only, no back link and no in-body
// <h1>, unlike _generic/list.twig) and the server-rendered empty state
// ("这里会显示你的会员中心") — is fully server-rendered and readable without
// JavaScript. Unlike the default theme (theme/default/html/user/mall_orders.twig,
// which renders the full order list: goods name, status badge, points, card
// no/pwd, VIP days, download quota, remarks and a pager), the lulu
// mall_orders stub does NOT render the order list at all, even though
// UserMall::mallOrders passes `mall_orders` (MallOrderService::pageListOwn →
// {items, total, page, pagecount}) into the theme context: _generic/member.twig
// reads `items` (not `mall_orders.items`), which is undefined for this page, so
// it falls through to the empty state. This is reproduced verbatim per B02
// 按 v11 现状复现 — the order query and redemption semantics themselves live
// server-side (MallOrderService::pageListOwn / redeem), and this package only
// renders the faithful lulu member shell; the un-rendered order data is a known
// v11 theme gap, listed here rather than silently "fixed".
//
// Caching and canonical guarantees, both mirroring v11 exactly (08-member.md
// E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical/alternates for
//     every member page (app/web/controller/MemberPageController.php), so no
//     model here has a Canonical/Alternates field and no template renders one
//     — a canonical URL is structurally impossible. The base.twig robots meta
//     is likewise never overridden by this stub, so no robots tag renders.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate
//     (opt-in), so the page is per-user and structurally uncacheable. This
//     package performs no cache read/write either; render is stateless.
//
// The page is login-gated (v11 UserMall::mallOrders calls requireLogin(), so
// guests 302 to /user/login before this render runs). That guard is not part of
// this slice (page-shell rendering); the integrator wires it in the SSR
// route/guard layer.
//
// v11 route: GET /user/mall-orders -> UserMall/mallOrders
// (app/web/route/route.php:272, app/web/controller/UserMall.php:63,
// docs/reference/raw/page-matrix.tsv「lulu GET /user/mall-orders」).
package user_mall_orders

import (
	"embed"
	"html/template"
	"io"
)

// Defaults mirroring v11 zh-Hans constants.
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_member (zh-Hans) "会员中心", the
	// page_title the lulu mall_orders stub sets.
	defaultPageTitle = "会员中心"
	// emptyPrefix is the fixed v11 _generic/member.twig empty_text prefix
	// ("这里会显示你的" ~ _title).
	emptyPrefix = "这里会显示你的"
)

//go:embed mall_orders.html
var mallOrdersFS embed.FS

// mallOrdersTmpl parses the embedded template; ParseFS names it by its base
// name ("mall_orders.html"), the name the shared renderer must dispatch to once
// the embed glob includes templates/lulu/html-user-mall_orders-twig/*.
var mallOrdersTmpl = template.Must(template.ParseFS(mallOrdersFS, "mall_orders.html"))

// Page is the typed model for the lulu theme mall-orders first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords) are produced by the
// internal page API before rendering (the SSR process never talks to business
// storage). PageTitle and EmptyText default to the v11 zh-Hans values on
// Render. There is deliberately no Canonical/Alternates/Robots field — member
// pages are outside url_rule and must never emit page.canonical (08-member.md
// E + G08), and the lulu member stub never overrides the base robots meta.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block:
	// "{page_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig
	// resolution, site description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig resolution,
	// site keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page bar title (v11 page_title = T.t('pt_member',
	// lang) = "会员中心" in zh-Hans); empty defaults to "会员中心".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "这里会显示你的会员中心" (v11 _generic/member.twig empty_text default
	// "这里会显示你的" ~ _title).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the optional server-side error state. When non-empty the empty
	// state is replaced by a single escaped error notice, so the integrator can
	// render a friendly first screen for a failed render instead of a bare HTTP
	// error. The v11 lulu member stub has no error branch (a guard failure is a
	// 302 before rendering), so this is a render-half convenience carried for
	// parity with the sibling lulu slices.
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "会员中心" (v11 pt_member).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "会员中心" when empty).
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

// EmptyTextOr returns the empty-state placeholder (v11 _generic/member.twig):
// a custom EmptyText wins, otherwise "这里会显示你的" ~ title (the title
// defaulting to "会员中心").
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return emptyPrefix + p.PageTitleOr()
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// Render executes the lulu mall-orders template into w. Defaults are applied
// to a local copy (language and page title) so the embedded template can read
// fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return mallOrdersTmpl.Execute(w, p)
}
