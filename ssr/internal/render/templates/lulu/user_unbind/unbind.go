// Package user_unbind renders the lulu (噜噜视频) theme member-center unbind
// page (v11 GET /user/unbind, theme/lulu/html/user/unbind.twig) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: lulu html/user/unbind.twig is a three-line stub — it
// extends lulu/html/_generic/member.twig, imports lulu/html/widget/i18n.twig
// and sets page_title = T.t('pt_unbind', lang) (解除绑定 in zh-Hans) — and
// overrides no block. _generic/member.twig (which itself extends
// layout/base.twig) then renders:
//
//   - the document title `{_title} - {_doc_site}` (member.twig `block title`);
//   - a `.k-page` fragment whose `.k-page__bar` header shows only the page
//     title (member.twig, unlike _generic/detail.twig and list.twig, renders
//     no back button);
//   - and, because the unbind controller passes neither `items` nor
//     `body_html`, the `.k-rail-empty` empty state
//     `empty_text|default('这里会显示你的' ~ _title)`.
//
// app/web/controller/UserBindPage.php::unbind() passes `ac`/`phone`/`email`
// plus the member envelope (`site`/`lang`/`trace_id`); none of those reach the
// output because the member.twig stub renders only the title and the empty
// state. The lulu unbind page is therefore structurally a placeholder in v11 —
// only the default theme ships a real unbind form — and this slice reproduces
// that placeholder verbatim (组件不等于整站).
//
// Structural guarantees, mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so this model has no Canonical field and the template cannot render
//     one. The same applies to robots and hreflang alternates: base.twig emits
//     those only when `page` carries them, which never happens for member
//     pages.
//  2. Member-center pages never enter the page cache (v11 MemberPageController
//     and subclasses never call PageCacheGate). Render is stateless and performs
//     no cache read/write.
//
// Escaping contract: every field that reaches the browser (SiteName, PageTitle,
// Description, Keywords, Lang) is plain text and is escaped contextually by
// html/template (text/attribute). The v11 `body_html|raw` branch of member.twig
// is never reachable from the unbind controller, so there is no `|raw` surface
// on this page and no trusted-HTML field on the model.
//
// The head still renders the v11 seo_meta.twig output for a member page: with
// no content item and no seo_module, seo_meta falls back to the site-level
// description/keywords (site_config()); the meta tags are omitted when empty.
//
// Out of scope / not wired here (all deferred to the integrator/theme layer):
//
//   - the login gate: v11 MemberPageGuard 302-redirects guests to /user/login
//     before this render runs (the integrator's SSR guard layer);
//   - the actual unbind action (POST /api/user/unbind → app/api/controller/
//     UserBind.php::unbind, D08 UserBindService) is JavaScript progressive
//     enhancement and is not part of this render slice;
//   - the full lulu base.twig shell (side rail, top nav, bottom tabbar, site
//     footer, theme toggle and FOUC-guard scripts) is provided by the theme
//     layer, not by this slice; only the document-shell essentials needed for a
//     readable no-JS first screen are reproduced.
package user_unbind

import (
	"embed"
	"html/template"
	"io"
)

//go:embed unbind.html
var unbindFS embed.FS

// unbindTmpl parses the embedded template. ParseFS names it by its base name
// ("unbind.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var unbindTmpl = template.Must(template.ParseFS(unbindFS, "unbind.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_unbind (zh-Hans) "解除绑定".
	defaultPageTitle = "解除绑定"
)

// Page is the typed model for the lulu member-center unbind first screen. Every
// field that reaches the browser is escaped contextually by html/template.
// There is deliberately no Canonical/Robots/Alternates field: member pages are
// outside url_rule and must never emit page.canonical or hreflang (08-member.md
// E + G08), and base.twig emits no robots tag for these pages.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// PageTitle is the in-page heading and title-bar text (v11 page_title =
	// T.t('pt_unbind', lang)); empty defaults to "解除绑定".
	PageTitle string `json:"page_title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig → site_config
	// description fallback). Empty omits the tag.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig → site_config
	// keywords fallback). Empty omits the tag.
	Keywords string `json:"keywords,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
}

// BarTitle returns the title-bar text (v11 `_title`), defaulting to "解除绑定".
func (p Page) BarTitle() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocTitle returns the document <title> (v11 member.twig
// `{{ _title }} - {{ _doc_site }}`): "{BarTitle} - {SiteName}", or just the
// BarTitle when SiteName is empty so a missing site never leaves a dangling
// separator.
func (p Page) DocTitle() string {
	title := p.BarTitle()
	if p.SiteName != "" {
		return title + " - " + p.SiteName
	}
	return title
}

// EmptyText returns the `.k-rail-empty` placeholder text (v11 member.twig
// `empty_text|default('这里会显示你的' ~ _title)`). The unbind controller never
// passes an explicit empty_text, so this is always the default.
func (p Page) EmptyText() string {
	return "这里会显示你的" + p.BarTitle()
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// Render executes the lulu member-center unbind template into w.
func Render(w io.Writer, p Page) error {
	return unbindTmpl.Execute(w, p)
}
