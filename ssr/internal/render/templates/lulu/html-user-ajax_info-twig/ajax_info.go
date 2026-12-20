// Package ajaxinfo renders the lulu (噜噜视频) theme member-center AJAX profile
// fragment (`index.php/user/ajax_info` → UserInfo::ajaxInfo →
// theme/lulu/html/user/ajax_info.twig) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice, like the sibling lulu user package and
// the other html-*-twig slices: it owns the typed page model, the embedded
// html/template and the render entrypoint. It is not wired into the shared
// render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-ajax_info-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/ajax_info.twig — a three-line template
// that extends lulu/html/_generic/member.twig and sets
// page_title = T.t('pt_member', lang) = "会员中心"): the fragment — the
// document shell (<title> "{会员中心} - {site}", the site-level SEO description
// fallback), the k-page header bar (title only, no back button) and the
// server-rendered empty state (这里会显示你的会员中心) — is fully
// server-rendered and readable without JavaScript.
//
// Two deliberate, documented reproductions of v11 lulu behaviour (B02 按 v11
// 现状复现):
//
//  1. The lulu ajax_info stub renders the generic member shell empty state and
//     does NOT render the profile data. UserInfo::ajaxInfo() passes the member
//     envelope (id/name/nick_name/qq/email/phone/question + summary +
//     loginInfo) and visit_link into the theme context, but the lulu
//     ajax_info.twig → member.twig chain ignores every one of those fields and
//     falls through to the k-rail-empty placeholder (the default theme's
//     65-line ajax_info.twig renders the 基本资料 sheet; lulu/kanju do not).
//     This is a known v11 theme gap reproduced verbatim, not silently "fixed";
//     the render model therefore carries no user/visit_link fields at all.
//
//  2. Member-center pages never emit <link rel="canonical"> and never enter the
//     page cache (v11 MemberPageController::baseEnvelope() omits page.canonical
//     for every member page and its subclasses never call PageCacheGate). The
//     model has no Canonical field and the template renders none, so a
//     canonical URL is structurally impossible (08-member.md G08). Render is
//     stateless.
//
// The member.twig shell's items/body_html branches are intentionally not
// modelled: the ajax_info endpoint never provides them (UserInfo::ajaxInfo sets
// only page_title), so the slice renders the empty branch exclusively — the
// same scoping rule the sibling publish-group slice applies to list.twig's item
// grid.
package ajaxinfo

import (
	"embed"
	"html/template"
	"io"
)

//go:embed ajax_info.html
var ajaxInfoFS embed.FS

var ajaxInfoTmpl = template.Must(template.ParseFS(ajaxInfoFS, "ajax_info.html"))

// Defaults mirroring v11 zh-Hans constants (theme/lulu/html/widget/i18n.twig).
const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_member (zh-Hans) "会员中心", the
	// page_title the lulu ajax_info stub sets.
	defaultPageTitle = "会员中心"
	// emptyTextPrefix is the fixed v11 member.twig empty-text prefix; the
	// resolved _title is appended to it ("这里会显示你的" ~ _title).
	emptyTextPrefix = "这里会显示你的"
)

// Page is the typed model for the lulu theme member-center AJAX profile
// fragment. Every field that reaches the browser is escaped contextually by
// html/template.
//
// The resolved SEO fields (title/description/lang) are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
// PageTitle and EmptyText default to the v11 zh-Hans values on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 member.twig title block:
	// "{_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback); rendered only when non-empty.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the k-page bar title (v11 page_title =
	// T.t('pt_member', lang) = "会员中心" in zh-Hans); empty defaults to
	// "会员中心".
	PageTitle string `json:"page_title,omitempty"`
	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "这里会显示你的{PageTitle}" (v11 member.twig empty_text default).
	EmptyText string `json:"empty_text,omitempty"`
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

// EmptyTextOr returns the empty-state placeholder. An explicit EmptyText wins;
// otherwise the v11 member.twig default "这里会显示你的" + the resolved title
// is emitted.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return emptyTextPrefix + p.PageTitleOr()
}

// DocumentTitle returns the document <title> (v11 member.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "会员中心" when empty). Unlike v11's
// unconditional "{_title} - {_doc_site}" string, the trailing " - " is omitted
// when SiteName is empty — the same minor cleanup the sibling publish-group
// slice applies.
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

// Render executes the lulu ajax_info template into w. Defaults are applied to a
// local copy (language and page title) so the embedded template can read fields
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return ajaxInfoTmpl.Execute(w, p)
}
