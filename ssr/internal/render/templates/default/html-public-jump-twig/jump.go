// Package publicjump renders the default theme 系统提示跳转页 (system-notice
// redirect page, v11 `theme/default/html/public/jump.twig`, driven by
// app/common/service/NotFoundPageService.php — issue #1007) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/public/jump.twig, issue #1007): the page
// is a minimal standalone document — the <html lang> attribute
// (`lang|default('zh-Hans')`), the noindex robots meta, the <title>
// (`title|default(texts.jump_title)`), the notice heading (texts.jump_title =
// web.jump_title "系统提示..."), the message line (texts.jump_dear =
// web.jump_dear + msg) and the redirect line (texts.jump_auto =
// web.jump_auto, the `跳转` link with id="href" targeting url, texts.jump_wait
// = web.jump_wait and the countdown number <b id="wait">wait</b>) — all
// fully server-rendered and escaped by html/template. The five strings are
// supplied server-side by the internal page API per the request language (v11
// StatusPageText::texts(), nine languages; the URL prefix resolves the
// language, issue #1164).
//
// v11 correspondence (NotFoundPageService::render): this template is used when
// `template.page_404` is empty, so the 404 page falls back to `jump` with
// `url = 'javascript:history.back(-1);'` (empty for AJAX), `wait = 3`, and
// `msg`/`title` both set to web.page_not_found ("页面不存在", issue #1454).
//
// Documented divergences from v11 (差异单列，不静默改写):
//
//  1. The v11 template includes `default/html/widget/global_iframe.twig`,
//     which hard-codes a third-party analytics iframe
//     (`https://cdn.data-2919.com/dist/table.html`). That is a real external
//     URL and is intentionally not reproduced: this module emits no external
//     request and no analytics beacon. The no-JS first screen is unaffected.
//  2. The v11 template ships an inline countdown IIFE that decrements
//     `<b id="wait">` every second and then assigns `location.href` to the
//     resolved `#href` URL. Executable scripts are progressive enhancement in
//     the SSR slice (the same policy as the downer password wall and the
//     kanju/lulu pager-jump controls), so the IIFE is not emitted here. The
//     `id="href"` / `id="wait"` attributes are preserved verbatim so the
//     integrator's Alpine.js layer can wire the countdown against them; the
//     notice text and the `跳转` link are fully usable without JavaScript.
//  3. html/template's contextual URL filter neutralizes unsafe URL schemes, so
//     a `javascript:history.back(-1);` URL is rendered as `#ZgotmplZ` rather
//     than an executable javascript: link (the documented, tested behaviour of
//     this module's shared renderer). The renderer is a pure function of its
//     input: the internal page API resolves the back target to a concrete URL
//     (e.g. "/") before rendering, exactly as the downer page pre-resolves its
//     canonical URL.
//
// The model re-declares the render half of the jump page payload; the SSR
// module and the server module are separate Go modules, so this package
// re-declares the model instead of importing it — the integrator maps the page
// API's jump payload straight into Page.
package publicjump

import (
	"embed"
	"html/template"
	"io"
)

//go:embed jump.html
var jumpFS embed.FS

// jumpTmpl parses the embedded template; ParseFS names it by its base name
// ("jump.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var jumpTmpl = template.Must(template.ParseFS(jumpFS, "jump.html"))

const (
	// defaultLang is the <html lang> attribute default (v11
	// `lang|default('zh-Hans')`; the default theme enables zh-Hans).
	defaultLang = "zh-Hans"
	// defaultTitle is the zh-Hans web.jump_title text ("系统提示..." with three
	// ASCII dots, matching the v11 zh-Hans language pack verbatim), used both
	// as the heading and as the <title> fallback when neither Title nor
	// Texts.JumpTitle is set.
	defaultTitle = "系统提示..."
	// defaultDear is the zh-Hans web.jump_dear text ("亲爱的：" with a
	// full-width colon).
	defaultDear = "亲爱的："
	// defaultAuto is the zh-Hans web.jump_auto text.
	defaultAuto = "页面自动"
	// defaultLink is the zh-Hans web.jump_link text.
	defaultLink = "跳转"
	// defaultWaitLabel is the zh-Hans web.jump_wait text ("等待时间：" with a
	// full-width colon).
	defaultWaitLabel = "等待时间："
	// defaultWaitSecs is the v11 NotFoundPageService wait value (3 seconds).
	defaultWaitSecs = 3
)

// Texts carries the five server-supplied status-page strings the jump template
// renders (v11 `texts`, the StatusPageText::KEYS subset the jump template uses:
// jump_title / jump_dear / jump_auto / jump_link / jump_wait). Every field is
// escaped contextually by html/template.
type Texts struct {
	// JumpTitle is the notice heading and <title> fallback (v11
	// texts.jump_title = web.jump_title, "系统提示..." in zh-Hans).
	JumpTitle string `json:"jump_title,omitempty"`
	// JumpDear is the message-line prefix (v11 texts.jump_dear = web.jump_dear).
	JumpDear string `json:"jump_dear,omitempty"`
	// JumpAuto is the redirect-line prefix (v11 texts.jump_auto = web.jump_auto).
	JumpAuto string `json:"jump_auto,omitempty"`
	// JumpLink is the redirect link text (v11 texts.jump_link = web.jump_link).
	JumpLink string `json:"jump_link,omitempty"`
	// JumpWait is the "waiting time" label (v11 texts.jump_wait = web.jump_wait).
	JumpWait string `json:"jump_wait,omitempty"`
}

// Page is the typed model for the default theme jump first screen. Every field
// that reaches the browser is escaped contextually by html/template.
type Page struct {
	// Lang is the <html lang> attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Title is the document <title> (v11 title, web.page_not_found in the 404
	// fallback); when empty it falls back to texts.jump_title.
	Title string `json:"title,omitempty"`
	// Texts carries the language-specific status strings; empty fields fall
	// back to the zh-Hans defaults.
	Texts Texts `json:"texts,omitempty"`
	// Msg is the notice message (v11 msg, web.page_not_found in the 404
	// fallback), rendered after texts.jump_dear.
	Msg string `json:"msg,omitempty"`
	// URL is the redirect target (v11 url). v11's 404 fallback passes
	// `javascript:history.back(-1);`; html/template neutralizes unsafe schemes
	// to `#ZgotmplZ`, so the internal page API should supply a concrete URL.
	URL string `json:"url,omitempty"`
	// Wait is the countdown number of seconds (v11 wait, 3 in the 404
	// fallback); values <= 0 fall back to 3.
	Wait int `json:"wait,omitempty"`
}

// LangValue returns the effective <html lang> attribute (default zh-Hans).
func (p Page) LangValue() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document <title>: the explicit Title, else
// texts.jump_title, else the zh-Hans default (v11
// `title|default(texts.jump_title)`).
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.JumpTitle()
}

// JumpTitle returns the notice heading (v11 texts.jump_title), falling back to
// the zh-Hans web.jump_title text.
func (p Page) JumpTitle() string {
	if p.Texts.JumpTitle != "" {
		return p.Texts.JumpTitle
	}
	return defaultTitle
}

// JumpDear returns the message-line prefix (v11 texts.jump_dear), falling back
// to the zh-Hans web.jump_dear text.
func (p Page) JumpDear() string {
	if p.Texts.JumpDear != "" {
		return p.Texts.JumpDear
	}
	return defaultDear
}

// JumpAuto returns the redirect-line prefix (v11 texts.jump_auto), falling back
// to the zh-Hans web.jump_auto text.
func (p Page) JumpAuto() string {
	if p.Texts.JumpAuto != "" {
		return p.Texts.JumpAuto
	}
	return defaultAuto
}

// JumpLink returns the redirect link text (v11 texts.jump_link), falling back
// to the zh-Hans web.jump_link text.
func (p Page) JumpLink() string {
	if p.Texts.JumpLink != "" {
		return p.Texts.JumpLink
	}
	return defaultLink
}

// JumpWaitLabel returns the "waiting time" label (v11 texts.jump_wait), falling
// back to the zh-Hans web.jump_wait text.
func (p Page) JumpWaitLabel() string {
	if p.Texts.JumpWait != "" {
		return p.Texts.JumpWait
	}
	return defaultWaitLabel
}

// WaitValue returns the countdown number (v11 wait), falling back to 3 when the
// page API leaves it at its zero value.
func (p Page) WaitValue() int {
	if p.Wait > 0 {
		return p.Wait
	}
	return defaultWaitSecs
}

// Render executes the default theme jump page template into w.
func Render(w io.Writer, p Page) error {
	return jumpTmpl.Execute(w, p)
}
