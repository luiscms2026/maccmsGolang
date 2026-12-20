// Package publicjump renders the kanju theme system-notice redirect page
// (theme/kanju/html/public/jump.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11: kanju's public/jump.twig does NOT render the default
// theme's standalone notice document (jump-wrap / weui_msg_jump with the
// msg/url/wait strings and a countdown). It only sets
// `page_title = title|default(T.t('pt_notice', lang))` and reuses the generic
// list shell (_generic/list.twig). Crucially it does NOT set page_mod /
// card_module / module / items / type_items / children / categories /
// pagination (unlike art/index.twig or type/index.twig), so the generic list
// resolves _mod to "" — the book shell, the category chips nav and the card
// grid are all absent. The shell renders only the back bar, the "提示" <h1>
// and the empty-list placeholder. The msg / url / wait / texts values
// NotFoundPageService passes are all unused by this template and are therefore
// not modelled (the default theme's jump.twig is the one that renders them).
//
// This is a deliberate, faithful divergence from the default theme, whose
// jump.twig renders the full notice document (jump-wrap / weui_msg_jump with
// an id="href" redirect link and a countdown). B02 requires reproducing v11's
// current behaviour, so none of that markup is rendered here.
//
// v11 correspondence (NotFoundPageService::render): when template.page_404 is
// empty the 404 page falls back to public/jump with title = web.page_not_found
// ("页面不存在"), url = 'javascript:history.back(-1);', wait = 3 and msg =
// web.page_not_found. kanju renders only the title via the generic list shell;
// the rest are ignored. When title is absent the shell falls back to
// T.t('pt_notice', lang) ("提示" in zh-Hans).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly or the
// shared renderer must learn to dispatch by theme — pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
package publicjump

import (
	"embed"
	"html/template"
	"io"
)

//go:embed jump.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "jump.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_notice', 'zh-Hans') — the page-bar and <h1> title
	// of the kanju notice/jump page ("提示").
	DefaultTitle = "提示"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 generic-list empty placeholder
	// (empty_text|default('暂无内容')).
	DefaultEmptyText = "暂无内容"
	// BackHref is the fixed literal back link of the generic list shell
	// (v11 `href="/"` in the page bar).
	BackHref = "/"
	// BackLabel is T.t('page_back', 'zh-Hans') ("返回"), the back-link
	// aria-label (v11 list.twig header bar).
	BackLabel = "返回"
)

// JumpPage is the typed model for the kanju theme notice/jump first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// Field names mirror the wire contract the controller supplies: site.name,
// lang, page.canonical, page.alternates and empty_text are the only values the
// v11 template consumes (the notice title `title` maps to Title). The
// msg/url/wait/texts values NotFoundPageService passes are deliberately absent
// because kanju's jump.twig ignores them.
type JumpPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the notice title (v11 `title`; web.page_not_found "页面不存在"
	// in the 404 fallback). Empty falls back to T.t('pt_notice', lang) ("提示").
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

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_notice "提示").
func (p JumpPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p JumpPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p JumpPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p JumpPage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Render executes the kanju jump/notice template into w.
func Render(w io.Writer, p JumpPage) error {
	return tmpl.Execute(w, p)
}
