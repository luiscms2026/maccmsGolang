// Package publicverify renders the kanju (看剧) theme「先验证后使用」验证墙插页
// (verify wall, v11 `theme/kanju/html/public/verify.twig`, driven by
// app/common/util/VerifyWall.php::page() — issue #807) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11: kanju's public/verify.twig does NOT render a captcha form.
// It only sets page_title = T.t('pt_notice', lang) ("提示"/"Notice") and reuses
// the generic list shell (_generic/list.twig). VerifyWall::page() passes no
// items / type_items / children / pagination, so the generic list resolves the
// plain k-page (no book shell, no chips nav, no card grid) and renders only
// the back bar, the "提示" <h1> and the empty-list placeholder. The
// verify.type / verify.cookie / trace_id values the controller passes are all
// unused by this template and are therefore not modelled.
//
// This is a deliberate, faithful divergence from the default theme, whose
// public/verify.twig renders a captcha <img>/<input>/<button> form with
// data-verify-type / data-verify-cookie attributes and a robots noindex,nofollow
// meta; kanju omits the form, the data-verify-* hooks and the robots meta and
// reuses the generic list shell. B02 requires reproducing v11's current
// behaviour, so no form is rendered here.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly or the
// shared renderer must learn to dispatch by theme — pending integration
// (待联调). It does not touch any public template, registry, route or shared
// model.
package publicverify

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

//go:embed verify.html
var templatesFS embed.FS

// tmpl parses the embedded template; ParseFS names it by its base name
// ("verify.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var tmpl = template.Must(i18n.New("verify.html", "kanju").ParseFS(templatesFS, "verify.html"))

const (
	// DefaultTitle is T.t('pt_notice', 'zh-Hans') — the page-bar and <h1>
	// title of the verify page ("提示").
	DefaultTitle = "提示"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 generic-list empty placeholder
	// (empty_text|default('暂无内容')).
	DefaultEmptyText = "暂无内容"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') ("返回"), the back-link
	// aria-label (v11 list.twig header bar).
	DefaultBackLabel = "返回"
	// BackHref is the fixed literal back link of the generic list shell
	// (v11 `href="/"` in the page bar).
	BackHref = "/"
)

// Page is the typed model for the kanju theme verify-wall first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// Field names mirror the wire contract the controller (VerifyWall::page)
// supplies, limited to what the v11 template actually consumes: site.name and
// lang. The title is resolved by the page API from T.t('pt_notice', lang); the
// verify.type / verify.cookie / trace_id values are deliberately absent because
// kanju's verify.twig ignores them.
type Page struct {
	Routing *i18n.Routing `json:"-"`
	// SiteName is site.name (v11 site.name), appended after the page title in
	// <title> (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_notice', lang)
	// ("提示").
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_notice "提示").
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return i18n.T("kanju", "pt_notice", p.Lang, DefaultTitle)
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HomeHref returns the back link target, language-prefixed for a non-default
// language (v11 LangPrefixedLinks: /en/... stays on /en/).
func (p Page) HomeHref() string {
	if prefix := p.Routing.Prefix(p.Lang); prefix != "" {
		return prefix
	}
	return "/"
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return i18n.T("kanju", "page_empty", p.Lang, DefaultEmptyText)
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Render executes the kanju verify-wall template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}
