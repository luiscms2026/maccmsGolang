// Package art_detail renders the lulu (噜噜视频) theme novel (art) detail page
// and its password gate (detail_pwd). This file owns the password gate slice:
// the page shown at `GET /art/:id` while the article has a view password set
// and the current identity has not unlocked it (v11 `Art::show` →
// `ThemeRenderer::render('art/detail_pwd', …)`, theme/lulu/html/art/
// detail_pwd.twig).
//
// Faithful to v11 (theme/lulu/html/art/detail_pwd.twig — a three-line template
// that extends lulu/html/_generic/list.twig and sets
// page_title = T.t('pt_art', lang) = "文章" in zh-Hans): the gate first screen
// is the generic list shell — the document shell (title "{文章} - {site}",
// SEO description/keywords, canonical + hreflang alternates), the k-page back
// bar, the k-page__title heading and the server-rendered empty state
// (暂无内容). Unlike the default theme (which renders a vod_pwd_gate password
// form), the lulu art password gate is a placeholder: it does NOT render a
// password input, a "获取密码" link or the plaintext password hint, even though
// `Art::show` passes `password` (url/text) into the theme context — the lulu
// gate template ignores them all and falls through to the generic list shell,
// which has no items for the gate, hence the empty state. This is reproduced
// verbatim per B02 按 v11 现状复现; password verification/unlock itself lives
// server-side (POST /api/arts/{id}/password + PasswordUnlockService).
//
// Caching: v11 `Art::show` returns `cacheable => $password === null`, so the
// password-gate response is never written to PageCache (it is per-identity).
// The integrator must serve this page with no-store headers; the HTML carries
// no robots meta by default (the lulu stub never overrides the base meta
// block).
package art_detail

import (
	"embed"
	"html/template"
	"io"
)

// pwdFS embeds the password-gate template alongside the detail template.
//
//go:embed pwd.html
var pwdFS embed.FS

// pwdTmpl parses the embedded password-gate template; ParseFS names it by its
// base name ("pwd.html").
var pwdTmpl = template.Must(template.ParseFS(pwdFS, "pwd.html"))

// pwdDefaultLang / pwdDefaultPageTitle / pwdDefaultEmptyText mirror v11
// zh-Hans constants for the lulu art detail password-gate stub.
const (
	pwdDefaultLang      = "zh-Hans"
	pwdDefaultPageTitle = "文章"   // v11 i18n pt_art
	pwdDefaultEmptyText = "暂无内容" // v11 _generic/list.twig empty_text default
)

// PwdAlternate is one hreflang alternate link (v11 page.alternates
// {lang, href}).
type PwdAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// PwdPage is the typed model for the lulu theme art detail password-gate first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates) are produced by the internal page API before rendering (the SSR
// process never talks to business storage). PageTitle and EmptyText default to
// the v11 zh-Hans values on RenderPwd.
type PwdPage struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>. When empty, DocumentTitle falls
	// back to "{PageTitle} - {SiteName}" (v11 list.twig title block:
	// "{page_title} - {_doc_site}").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig
	// resolution, site description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig resolution,
	// site keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /art/{id} or
	// /{lang}/art/{id}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. The v11 lulu gate renders none, so
	// this is normally empty; it is carried for wire parity and rendered only
	// when non-empty.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []PwdAlternate `json:"alternates,omitempty"`

	// PageTitle is the k-page bar title and <h1> text (v11 page_title =
	// T.t('pt_art', lang) = "文章" in zh-Hans); empty defaults to "文章".
	PageTitle string `json:"page_title,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 _generic/list.twig empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// Error is the optional server-side error state. When non-empty the
	// heading + empty state are replaced by a single escaped error notice, so
	// the integrator can render a friendly first screen for a failed gate
	// render instead of a bare HTTP error. The v11 lulu gate has no error
	// branch, so this is a render-half convenience carried for parity with the
	// sibling slices.
	Error string `json:"error,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p PwdPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return pwdDefaultLang
}

// PageTitleOr returns the page title, defaulting to "文章" (v11 pt_art).
func (p PwdPage) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return pwdDefaultPageTitle
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "文章" when empty).
func (p PwdPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无内容".
func (p PwdPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return pwdDefaultEmptyText
}

// RenderPwd executes the lulu art detail password-gate template into w.
// Defaults are applied to a local copy (language, page title and empty text).
func RenderPwd(w io.Writer, p PwdPage) error {
	if p.Lang == "" {
		p.Lang = pwdDefaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = pwdDefaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = pwdDefaultEmptyText
	}
	return pwdTmpl.Execute(w, p)
}
