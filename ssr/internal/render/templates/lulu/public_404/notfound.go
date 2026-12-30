// Package public_404 renders the lulu (噜噜视频) theme standalone 404 page
// (theme/lulu/html/public/404.twig, v11 NotFoundPageService) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/public/404.twig. v11 lulu (and kanju) reuse
// the watch-page error shell for the 404 page: the document <title> carries
// the controller-passed text (web.page_not_found = "页面不存在" in zh-Hans,
// issue #1454, passed by NotFoundPageService), but the visible body is the
// fixed watch-error layout — the "正在读取影片" heading, the
// "服务器正在更新中" alert box, the 选集/讨论/反馈 tab bar, the empty ad slot
// (12 placeholder posters) and the empty episode rail. This is v11's actual
// behaviour and is reproduced as-is (B02 按 v11 现状复现), not a divergence.
//
// Differences vs the default theme's 404.twig (documented, not silently
// changed):
//  1. The lulu/kanju 404 does not emit a `robots: noindex` meta and does not
//     render a "返回首页" button; it renders the theme's standard watch-error
//     shell. The default theme's 404.twig reads `texts.not_found_*` and forces
//     noindex — the lulu 404 reads none of the `texts` StatusPageText entries.
//  2. The lulu 404 does not emit a canonical link or hreflang alternates
//     (NotFoundPageService does not pass a `page` context), so the shared
//     page.canonical/alternates blocks in layout/base.twig render nothing.
//  3. The body copy is language-dependent in v11 (i18n.twig T.t(key, lang));
//     this component emits the zh-Hans defaults (the rewrite targets the
//     zh-Hans enabled surface first, 05-ssr.md) and leaves per-language copy to
//     the internal page API.
//
// The document-shell essentials (charset/viewport/referrer/theme-color and the
// optional description/keywords/canonical/alternates/robots) mirror the other
// lulu feature slices; the full base.twig chrome (CSS links, side rail, top
// nav, tabbar, inline scripts) is progressive enhancement and is intentionally
// not reproduced so the first screen stays readable and navigable without any
// <script>. The `data-k-*` attributes are inert markup hooks, not executable
// JavaScript.
//
// Escaping: every field that reaches the browser is escaped contextually by
// html/template (the controller-passed Title/SiteName, the ad-link URLs and
// labels). The fixed zh-Hans i18n copy is emitted as plain text.
//
// Lang: the <html lang> attribute resolves three-level (v11
// `lang|default(site.default_lang|default('zh-Hans'))`): the active URL
// language (Lang), else the site default language (DefaultLang), else
// "zh-Hans". Render does not mutate the caller's Page, so DefaultLang takes
// effect on the render path exactly like the other lulu slices (ai_chat,
// ai_chat_thread) — the helper LangOr is the single source of truth.
package public_404

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed notfound.html
var notFoundFS embed.FS

// notFoundTmpl mirrors the future render.Render lookup: ParseFS names the
// template by the file's base name, so "notfound.html" is the name the internal
// page API must put in page.Model.Template once the render embed glob includes
// templates/lulu/html-public-404-twig/*.html.
var notFoundTmpl = template.Must(template.ParseFS(notFoundFS, "notfound.html"))

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig). The rewrite
// targets the zh-Hans enabled surface first, so the fixed body copy is emitted
// in zh-Hans.
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"

	// defaultTitle is v11 i18n err_loading ("正在读取影片"), the document
	// <title> fallback when the page API does not pass a Title (v11
	// `title|default(T.t('err_loading', lang))`).
	defaultTitle = "正在读取影片"

	// defaultNotFoundTitle is v11 web.page_not_found ("页面不存在"), the text
	// NotFoundPageService passes as `title` (issue #1454). It is the expected
	// Title the page API supplies, not the template fallback.
	defaultNotFoundTitle = "页面不存在"

	// Body copy (v11 i18n.twig zh-Hans).
	copyErrReading    = "服务器正在更新中"
	copyErrReadingD   = "影片信息暂时未准备好，请重新读取或稍后再试"
	copyErrReload     = "重新读取"
	copyPageBack      = "返回"
	copyRailTheme     = "切换主题"
	copyWatchFeedback = "反馈"
	copyWatchTabbar   = "信息栏"
	copyWatchEpisodes = "选集"
	copyWatchTalk     = "讨论"
	copyWatchQuick    = "快捷操作"
	copyErrNoEps      = "暂无选集信息"
	copyAdsSlot       = "推广位"
	copyAdsLabel      = "广告"

	// adSlotPlaceholderCount mirrors ad_slot.twig's `for i in 1..12` empty
	// branch (NotFoundPageService passes `ads: []`, so the 404 renders the
	// 12 placeholder posters).
	adSlotPlaceholderCount = 12

	// placeholderAssetBase is the v11 built-in lulu placeholder asset prefix
	// (asset('images/placeholder/poster-{n}.svg') →
	// /theme/lulu/asset/images/placeholder/poster-{n}.svg).
	placeholderAssetBase = "/theme/lulu/asset/images/placeholder/poster-"
)

// Page is the typed model for the lulu theme standalone 404 page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name / lulu_brand.name (v11 _doc_site), the <title>
	// suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the controller-passed document title (v11 web.page_not_found,
	// "页面不存在" in zh-Hans). When empty, DocumentTitle falls back to
	// "正在读取影片 - {site}" (v11 err_loading).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig falls back to
	// site_config().description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig falls back to
	// site_config().keywords).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL. v11 NotFoundPageService does not pass a
	// `page` context, so this is normally empty on the 404 page.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive. v11 lulu 404 does not emit noindex
	// (unlike the default theme); the page API may still set it.
	Robots string `json:"robots,omitempty"`
	// Lang is the active URL language (v11 NotFoundPageService passes the
	// resolved language set).
	Lang string `json:"lang,omitempty"`
	// DefaultLang is lang.default; used as the <html lang> fallback.
	DefaultLang string `json:"default_lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates); normally
	// empty on the 404 page.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Year is the footer year (v11 `"now"|date("Y")`). When unset (<=0),
	// YearOr returns the current year.
	Year int `json:"year,omitempty"`
	// AdLinks are the configured ad rows (v11 ad_slot.twig `_ads` branch).
	// Empty renders the 12 placeholder posters (the 404 default).
	AdLinks []AdLink `json:"ad_links,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// AdLink is one configured ad row (v11 ad_slot.twig `_ads` entry: link/image).
// The label defaults to "推广位" (ads_slot) when empty, mirroring ad_slot.twig.
//
// 差异单列: ad_slot.twig has a third branch — the `_icons` rows
// (`ads_visible() ? ad_slot_rows('icon1') : []`) — whose entries carry
// text/note/image fields and render the label from text|note. This component
// models only the `_ads` branch (link/image + optional label); the `_icons`
// branch is not modelled because NotFoundPageService passes `ads: []` and the
// 404 page never renders configured ads (it always renders the 12 placeholder
// posters). When the integrator later supports configured ads on the 404, the
// page API must normalize or split the icon-ad rows before filling AdLinks.
type AdLink struct {
	// URL is the ad target (v11 ad.link); empty renders href="#".
	URL string `json:"url,omitempty"`
	// Image is the ad image (v11 ad.image).
	Image string `json:"image,omitempty"`
	// Label is the ad label (v11 ad.text/ad.note); empty defaults to "推广位".
	Label string `json:"label,omitempty"`
}

// DocumentTitle returns the document <title> (v11
// `title|default(err_loading) - _doc_site`), avoiding a dangling " - " when the
// site name is empty (consistent with the other lulu slices).
func (p Page) DocumentTitle() string {
	t := p.Title
	if t == "" {
		t = defaultTitle
	}
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// LangOr returns the <html lang>, falling back to the default language and then
// to zh-Hans.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	if p.DefaultLang != "" {
		return p.DefaultLang
	}
	return DefaultLang
}

// YearOr returns the footer year (v11 `"now"|date("Y")`), using the injected
// Year when set and the current year otherwise.
func (p Page) YearOr() string {
	if p.Year > 0 {
		return strconv.Itoa(p.Year)
	}
	return strconv.Itoa(time.Now().Year())
}

// AdPlaceholder is one placeholder poster row in the empty ad-slot grid.
type AdPlaceholder struct {
	// N is the 1-based index (v11 `i`), used in the label "推广位 N".
	N int
	// Src is the placeholder poster asset URL (v11
	// asset('images/placeholder/poster-' ~ ((i % 8) + 1) ~ '.svg')).
	Src string
}

// AdPlaceholders returns the 12 empty ad-slot placeholder rows (v11
// ad_slot.twig `for i in 1..12`), using the (i % 8) + 1 poster numbering.
func (Page) AdPlaceholders() []AdPlaceholder {
	out := make([]AdPlaceholder, 0, adSlotPlaceholderCount)
	for i := 1; i <= adSlotPlaceholderCount; i++ {
		out = append(out, AdPlaceholder{
			N:   i,
			Src: placeholderAssetBase + strconv.Itoa((i%8)+1) + ".svg",
		})
	}
	return out
}

// Render executes the lulu theme standalone 404 page template into w. It does
// not mutate the caller's Page: the template reads the three-level <html lang>
// fallback through LangOr, so a DefaultLang set on the page takes effect (the
// active Lang, else DefaultLang, else "zh-Hans").
func Render(w io.Writer, p Page) error {
	return notFoundTmpl.Execute(w, p)
}
