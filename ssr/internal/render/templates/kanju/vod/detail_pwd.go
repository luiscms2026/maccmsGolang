// Package vod holds the kanju theme video password-wall first screen
// (theme/kanju/html/vod/detail_pwd.twig).
//
// Faithful to v11: kanju's vod/detail_pwd.twig does NOT render a password
// form. It only sets page_title = T.t('pt_vod', lang) and reuses the generic
// list shell (_generic/list.twig). Crucially it sets no page_mod/card_module/
// module, so the generic list resolves _mod to "" — the movie browse chrome,
// the category chips nav and the card grid are all absent. Vod.php's password
// branch passes no items/children/pagination either, so the shell renders only
// the back bar, the "视频" <h1> and the empty-list placeholder. The password/
// vod/type/seo_ai values the controller passes are all unused by this template
// and are therefore not modelled.
//
// This is a deliberate, faithful divergence from the default theme, whose
// vod/detail_pwd.twig includes widget/vod_pwd_gate.twig and renders an actual
// unlock form; kanju (and lulu) omit the form and reuse the generic list
// shell. B02 requires reproducing v11's current behaviour, so no form is
// rendered here. The server (W07) selects this render entry when the video
// detail password has not been verified (Vod.php `show()` renders
// vod/detail_pwd and marks the response non-cacheable when `password.pending`).
package vod

import (
	"embed"
	"html/template"
	"io"
)

//go:embed detail_pwd.html
var detailPwdFS embed.FS

var detailPwdTmpl = template.Must(template.ParseFS(detailPwdFS, "detail_pwd.html"))

// DetailPwd defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultPwdTitle is T.t('pt_vod', 'zh-Hans') — the page-bar and <h1>
	// title of the video password-gate page ("视频").
	DefaultPwdTitle = "视频"
	// DefaultPwdEmptyText is the v11 generic-list empty placeholder
	// (empty_text|default('暂无内容')).
	DefaultPwdEmptyText = "暂无内容"
	// PwdBackHref is the fixed literal back link of the generic list shell
	// (v11 `href="/"` in the page bar).
	PwdBackHref = "/"
)

// DetailPwdPage is the typed model for the kanju video password-gate first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// Field names mirror the wire contract the controller (Vod.php) supplies:
// site.name, lang, page.canonical and page.alternates are the only values the
// v11 template consumes. The password/vod/type/seo_ai values are deliberately
// absent because kanju's detail_pwd.twig ignores them.
type DetailPwdPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_vod', lang)
	// ("视频").
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language
	// (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TitleOr returns Title, falling back to DefaultPwdTitle (v11 pt_vod "视频").
func (p DetailPwdPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultPwdTitle
}

// LangOr returns Lang, falling back to "zh-Hans".
func (p DetailPwdPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// EmptyTextOr returns EmptyText, falling back to DefaultPwdEmptyText.
func (p DetailPwdPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultPwdEmptyText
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

// RenderDetailPwd executes the kanju video password-gate template into w.
func RenderDetailPwd(w io.Writer, p DetailPwdPage) error {
	return detailPwdTmpl.Execute(w, p)
}
