// Package art_detail_pwd renders the kanju theme article password-gate page
// (theme/kanju/html/art/detail_pwd.twig) as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11: kanju's art/detail_pwd.twig does NOT render a password
// form. It only sets page_title = T.t('pt_art', lang) and reuses the generic
// list shell (_generic/list.twig). Crucially it does NOT set page_mod /
// card_module / module (unlike art/index.twig), so the generic list resolves
// _mod to "" — the book shell (k-page--book k-page--art), the category chips
// nav and the card grid are all absent. Art.php's password branch passes no
// items / type_items / children / pagination either, so the shell renders only
// the back bar, the "文章" <h1> and the empty-list placeholder. The password,
// art, type, seo_ai and art_prevnext values the controller passes are all
// unused by this template and are therefore not modelled.
//
// This is a deliberate, faithful divergence from the default theme, whose
// art/detail_pwd.twig includes widget/vod_pwd_gate.twig and renders an actual
// unlock form; kanju (and lulu) omit the form and reuse the generic list
// shell. B02 requires reproducing v11's current behaviour, so no form is
// rendered here.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly or the
// shared renderer must learn to dispatch by theme — pending integration
// (待联调). It does not touch any public template, registry, route or shared
// model.
package art_detail_pwd

import (
	"embed"
	"html/template"
	"io"
)

//go:embed detail_pwd.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "detail_pwd.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_art', 'zh-Hans') — the page-bar and <h1> title
	// of the article password-gate page ("文章").
	DefaultTitle = "文章"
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

// DetailPwdPage is the typed model for the kanju theme article password-gate
// first screen. Every field that reaches the browser is escaped contextually
// by html/template.
//
// Field names mirror the wire contract the controller (Art.php) supplies:
// site.name, lang, page.canonical and page.alternates are the only values the
// v11 template consumes. The password/art/type/seo_ai/art_prevnext values are
// deliberately absent because kanju's detail_pwd.twig ignores them.
type DetailPwdPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_art', lang)
	// ("文章").
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language
	// (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_art "文章").
func (p DetailPwdPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPwdPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p DetailPwdPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p DetailPwdPage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Render executes the kanju art password-gate template into w.
func Render(w io.Writer, p DetailPwdPage) error {
	return tmpl.Execute(w, p)
}
