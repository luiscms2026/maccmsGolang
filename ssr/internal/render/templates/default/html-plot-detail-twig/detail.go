// Package plotdetail renders the default theme's 分集剧情详情 (plot detail) page
// (GET /plot/{id} and GET /:lang/plot/{id}, v11 Plot::show,
// theme/default/html/plot/detail.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/plot/detail.twig): the first screen —
// the document title (vod.name + " " + 分集剧情 + " - " + site.name), the
// keywords meta (vod.name + "," + 分集剧情), the description meta (vod.name +
// 分集剧情 + optional ",{first_plot_name},{first_plot.detail|meta_text(55)}"),
// the canonical + hreflang alternates, the panel heading (vod name linking to
// the play page when theme('playlink').btn is on, else the vod detail page, +
// the 分集剧情 label) and the server-rendered 分集剧情 list (per-episode h3
// name — falling back to 第{n}集 — and the rich-text detail body) — is fully
// server-rendered and readable without JavaScript. The theme's language
// switching (`data-lang` / `data-lang-vars` attributes) is progressive
// enhancement: the zh-Hans text is server-rendered and the lang-switch.js
// runtime swaps it client-side later, so this slice emits no `<script>`.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; the plot detail body is the only field that
// carries trusted HTML, and it is produced by the v11 `rich_text` filter
// re-implemented in sanitize.go — plain text is htmlspecialchars + nl2br, HTML
// is rebuilt against the v11 HtmlSanitizer whitelist (no script/style/iframe,
// no event handlers, href/src restricted to http/https/mac/relative, inline
// style validated per-property). The description meta is derived through the
// v11 `meta_text(55)` chain (purify → strip_tags → entity decode → whitespace
// collapse → 55-rune truncation).
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot import:
// the heading's two candidate links arrive pre-resolved (Vod.VodURL =
// url_rule.vod factory default /vod/{id}.html; Vod.PlayURL = url_rule.play
// factory default /play/{id}/1/1.html) and this slice only applies the v11
// factory defaults when the integrator supplies no URL.
package plotdetail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

// v11 出厂 url_rule 模板与 zh-Hans 文案（ConfigService.php url_rule scope；
// theme/default/asset/language/strings_zh.properties）。
const (
	// DefaultVodURLFmt is the v11 factory url_rule.vod template (/vod/{id}.html).
	DefaultVodURLFmt = "/vod/%d.html"
	// DefaultPlayURLFmt is the v11 factory url_rule.play template
	// (/play/{id}/{sid}/{nid}.html); the heading link fixes sid=1 nid=1.
	DefaultPlayURLFmt = "/play/%d/%d/%d.html"
	// Heading is the v11 title_plot / vod_plot zh-Hans text (分集剧情).
	Heading = "分集剧情"
	// EmptyText is the v11 empty-state message (ui_1733dfc380, 暂无分集剧情~~).
	EmptyText = "暂无分集剧情~~"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the default theme plot detail first screen.
// Every field that reaches the browser is escaped contextually by html/template;
// the only trusted-HTML field is Plot.DetailHTML (see sanitize.go).
//
// Unlike the vod/manga/art detail pages there is no seo_ai override on
// plot/detail.twig: the title, keywords and description are all computed from
// Vod.Name + SiteName, so the model has no pre-resolved Title/Description/
// Keywords fields. The internal page API is expected to populate Canonical and
// the pre-resolved Vod.VodURL/Vod.PlayURL before returning this model.
type DetailPage struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /plot/{id}).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (rendered only when set).
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 $activeLang). Empty means the
	// default language; a non-empty Lang drives data-lang-routed="1".
	Lang string `json:"lang,omitempty"`
	// DefaultLang is site.default_lang, the <html lang> fallback when Lang is
	// empty (v11 base layout `lang|default(site.default_lang)`).
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates, built by
	// Plot::show from the translated languages).
	Alternates []Alternate `json:"alternates,omitempty"`
	// PlayLinkBtn mirrors v11 theme('playlink').btn (default false): when true
	// the panel heading links to the play page (url_play(vod.id,1,1)), else to
	// the vod detail page (url_vod(vod.id)).
	PlayLinkBtn bool `json:"play_link_btn,omitempty"`

	// Vod is the vod entity (only the render-half the page needs).
	Vod Vod `json:"vod"`
}

// TitleOr returns the v11 plot/detail.twig document <title>:
//
//	vod.name ~ " " ~ 分集剧情 ~ " - " ~ site.name
//
// The concatenation is unconditional, exactly like the v11 title block
// (`{{ vod.name }} {{ title_plot }} - {{ site.name }}`): an empty name or site
// still yields the literal spacing/suffix.
func (p DetailPage) TitleOr() string {
	return p.Vod.Name + " " + Heading + " - " + p.SiteName
}

// KeywordsOr returns the v11 keywords meta value: vod.name ~ "," ~ 分集剧情.
func (p DetailPage) KeywordsOr() string {
	return p.Vod.Name + "," + Heading
}

// MetaDescription returns the v11 description meta value:
//
//	vod.name ~ 分集剧情 ~ (first plot ? "," ~ first_name ~ "," ~
//	first_detail|meta_text(55) : "")
//
// where first_name is plot.name, else 第{nid}集 (theme_lang string_episode_n).
// The meta_text chain (sanitize → strip tags → entity decode → whitespace
// collapse → 55 runes) lives in sanitize.go.
func (p DetailPage) MetaDescription() string {
	base := p.Vod.Name + Heading
	if len(p.Vod.Plots) == 0 {
		return base
	}
	first := p.Vod.Plots[0]
	base += "," + first.DisplayName() + "," + metaText(first.Detail, 55)
	return base
}

// LangOr returns the <html lang>, falling back to DefaultLang and then the v11
// default "zh-Hans" (v11 base layout `lang|default(site.default_lang)`).
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return "zh-Hans"
}

// HasLangRouted reports whether the page is language-prefix routed (v11 base
// layout renders data-lang-routed="1" when lang is non-empty).
func (p DetailPage) HasLangRouted() bool { return p.Lang != "" }

// HeadingHref returns the panel-heading link target: the play page when
// PlayLinkBtn is on, else the vod detail page (v11
// `theme('playlink').btn ? url_play(vod.id,1,1) : url_vod(vod.id)`). The
// pre-resolved URL wins; the v11 factory default url_rule fills the gap.
func (p DetailPage) HeadingHref() string {
	if p.PlayLinkBtn {
		if p.Vod.PlayURL != "" {
			return p.Vod.PlayURL
		}
		return fmt.Sprintf(DefaultPlayURLFmt, p.Vod.ID, 1, 1)
	}
	if p.Vod.VodURL != "" {
		return p.Vod.VodURL
	}
	return fmt.Sprintf(DefaultVodURLFmt, p.Vod.ID)
}

// HasPlots reports whether any 分集剧情 entry renders (drives the empty state).
func (p DetailPage) HasPlots() bool { return len(p.Vod.Plots) > 0 }

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Vod is the render-half of the vod entity needed by the plot detail page:
// the id/name and the two pre-resolved heading link candidates.
type Vod struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// VodURL is the pre-resolved url_vod(vod.id) link (v11 url_rule.vod,
	// factory default /vod/{id}.html).
	VodURL string `json:"vod_url,omitempty"`
	// PlayURL is the pre-resolved url_play(vod.id,1,1) link (v11 url_rule.play,
	// factory default /play/{id}/1/1.html).
	PlayURL string `json:"play_url,omitempty"`
	// Plots is the 分集剧情 list (v11 vod.plots, ordered by nid asc).
	Plots []Plot `json:"plots,omitempty"`
}

// Plot is one 分集剧情 entry (v11 vod.plots item: nid, name, detail).
type Plot struct {
	NID    int    `json:"nid"`
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// DisplayName returns the episode label: the plot name when truthy, else the
// v11 fallback 第{nid}集 (theme_lang string_episode_n, {n: nid}). PHP
// truthiness treats only "" and "0" as falsy strings, so a whitespace or any
// other name is rendered verbatim.
func (pl Plot) DisplayName() string {
	if pl.HasName() {
		return pl.Name
	}
	return fmt.Sprintf("第%d集", pl.NID)
}

// HasName reports whether the plot has its own name (v11
// `{% if plot.name|default("") %}`), deciding the plain-text vs 第{n}集 span.
func (pl Plot) HasName() bool { return pl.Name != "" && pl.Name != "0" }

// NIDVars returns the data-lang-vars JSON for the 第{n}集 fallback span
// (v11 `{n: plot.nid}|json_encode`), escaped by html/template in the attribute.
func (pl Plot) NIDVars() string {
	return fmt.Sprintf(`{"n":%d}`, pl.NID)
}

// DetailHTML returns the 分集剧情 body as trusted HTML for direct template
// output, applying the v11 `rich_text` filter (see sanitize.go): plain text is
// htmlspecialchars + nl2br; HTML is rebuilt against the v11 whitelist.
func (pl Plot) DetailHTML() template.HTML {
	return richText(pl.Detail)
}

// Render executes the default theme plot detail template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
