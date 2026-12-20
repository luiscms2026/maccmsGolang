// Package public404 renders the default theme 自定义 404 页 (custom "page not
// found" page, v11 `theme/default/html/public/404.twig`, driven by
// app/common/service/NotFoundPageService.php) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/public/404.twig, issue #1007): the page
// is a minimal standalone document — the <html lang> attribute
// (`lang|default('zh-Hans')`), the noindex robots meta, the <title>
// (texts.not_found_title = web.page_not_found), the fail-page block (the
// fail-bg decoration, the texts.not_found_tip = web.page_404_tip tip line and
// the back-home link href="/" with title/text = texts.back_home =
// web.page_back_home) — fully server-rendered and readable/navigable without
// JavaScript. The three strings are supplied server-side by the internal page
// API per the request language (v11 StatusPageText::texts(), nine languages;
// issue #1454 unified the title/tip to web.page_not_found / web.page_404_tip,
// and issue #1164 resolves the language from the URL prefix).
//
// Documented divergence from v11 (差异单列，不静默改写):
//
//  1. The v11 template includes `default/html/widget/global_iframe.twig`,
//     which hard-codes a third-party analytics iframe
//     (`https://cdn.data-2919.com/dist/table.html`). That is a real external
//     URL and is intentionally not reproduced: this module emits no external
//     request and no analytics beacon. The no-JS first screen is unaffected.
//  2. The v10 404 page rendered a client-side "简体中文 | English" switcher
//     driven by the theme JS language pack; v11 already dropped it (server-side
//     texts, see the template comment), so there is nothing to reproduce here.
//
// The model re-declares the render half of the 404 page payload; the SSR
// module and the server module are separate Go modules, so this package
// re-declares the model instead of importing it — the integrator maps the page
// API's 404 payload straight into Page.
package public404

import (
	"embed"
	"html/template"
	"io"
)

//go:embed 404.html
var notFoundFS embed.FS

// notFoundTmpl parses the embedded template; ParseFS names it by its base name
// ("404.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var notFoundTmpl = template.Must(template.ParseFS(notFoundFS, "404.html"))

const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default('zh-Hans')`; the default theme enables zh-Hans).
	defaultLang = "zh-Hans"
	// defaultTitle is the zh-Hans web.page_not_found text, the fallback used
	// when the page API leaves Texts.NotFoundTitle empty.
	defaultTitle = "页面不存在"
	// defaultTip is the zh-Hans web.page_404_tip text (note the five dots,
	// matching the v11 zh-Hans language pack verbatim).
	defaultTip = "真的很抱歉，我们弄丢了页面....."
	// defaultBackHome is the zh-Hans web.page_back_home text.
	defaultBackHome = "返回首页"
)

// Texts carries the three server-supplied status-page strings rendered by the
// 404 page (v11 `texts`, the StatusPageText::KEYS subset the 404 template
// uses: not_found_title / not_found_tip / back_home). Every field is escaped
// contextually by html/template.
type Texts struct {
	// NotFoundTitle is the document <title> (v11 texts.not_found_title =
	// web.page_not_found, "页面不存在" in zh-Hans).
	NotFoundTitle string `json:"not_found_title,omitempty"`
	// NotFoundTip is the tip line (v11 texts.not_found_tip = web.page_404_tip).
	NotFoundTip string `json:"not_found_tip,omitempty"`
	// BackHome is the back-home link text and title (v11 texts.back_home =
	// web.page_back_home).
	BackHome string `json:"back_home,omitempty"`
}

// Page is the typed model for the default theme 404 first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Texts carries the language-specific status strings; empty fields fall
	// back to the zh-Hans defaults.
	Texts Texts `json:"texts,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// Title returns the document <title> (v11 texts.not_found_title), falling back
// to the zh-Hans web.page_not_found text when the page API leaves it empty.
func (p Page) Title() string {
	if p.Texts.NotFoundTitle != "" {
		return p.Texts.NotFoundTitle
	}
	return defaultTitle
}

// Tip returns the fail-tip line (v11 texts.not_found_tip), falling back to the
// zh-Hans web.page_404_tip text.
func (p Page) Tip() string {
	if p.Texts.NotFoundTip != "" {
		return p.Texts.NotFoundTip
	}
	return defaultTip
}

// BackHome returns the back-home link text/title (v11 texts.back_home),
// falling back to the zh-Hans web.page_back_home text.
func (p Page) BackHome() string {
	if p.Texts.BackHome != "" {
		return p.Texts.BackHome
	}
	return defaultBackHome
}

// Render executes the default theme 404 page template into w.
func Render(w io.Writer, p Page) error {
	return notFoundTmpl.Execute(w, p)
}
