// Package live_detail renders the lulu (噜噜视频) theme 直播详情 (live detail)
// page as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed detail
// model, the embedded html/template and the render entrypoint. Like the sibling
// lulu vod_detail package, it is not yet wired into the shared render package
// (render.Render drives the minimal page.Model against templates/*.html), so
// the internal page API must either render through this package directly or the
// shared renderer must learn to dispatch by theme and page — that wiring is
// pending integration (待联调).
//
// Faithful to v11 theme/lulu/html/live/detail.twig: the first screen (the
// document title/SEO shell, the "LIVE NOW" header with title and derived
// subtitle, the stripcash-player room, the 播放线路 buttons, the 更多直播
// same-category channel selector and the theme_ads foot banner / floating ad
// pair) is fully server-rendered. v11's interactive behaviour — the
// lulu-live.js DPlayer instantiation, JS line switching, the on-load
// POST /api/lives/{id}/hit and the floating-ad close buttons — is progressive
// enhancement and is intentionally absent here so the first screen stays
// readable without any <script>.
//
// D5 必做差异 (playback proxy): v11 renders live_url.url (the upstream source
// address) straight into `data-live-url` for lulu-live.js to connect directly.
// This Go slice renders only the site-internal playback path pre-resolved by
// the internal page API from playback.PlaybackSource.SitePath
// (/api/lives/{id}/play/{sort}, server/service/live/playback/playback.go:184).
// The upstream source URL never appears in this model or its template.
//
// URLs are never built by this package: the channel links arrive pre-resolved
// in the model (url_live(ch.id) is the site's url_rule.live, owned by the
// server's D05 UrlRuleService), and the player address is PlaybackSource.
// SitePath. The document shell fields (Title/Description/Canonical/Robots/Lang)
// mirror the shared page.Model shell (internal/page).
//
// Two deliberate, documented divergences from v11:
//
//  1. v11 theme_ads.twig's "all" slot renders admin-authored raw ad HTML
//     (`ad_code_html('all')|raw`). Reproducing raw HTML would defeat the no-JS,
//     escaped first screen; the structured banner1 (foot) and icon1 (floating)
//     ad rows are carried as escaped AdItem lists instead and the raw "all"
//     slot is intentionally omitted.
//
//  2. The v11 <video> carries only `data-live-url` (the lulu-live.js DPlayer
//     reads it). For a readable no-JS first screen this renderer also sets the
//     native `src` and `controls` attributes to the same site-internal
//     SitePath, so the stream is playable without JavaScript.
package live_detail

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed detail.html
var detailFS embed.FS

// detailTmpl parses the embedded template with the helpers the v11 detail
// template needs that html/template does not provide natively: the icon.twig
// inline-SVG widget and a bounded slice for the same-category channel list.
var detailTmpl = template.Must(template.New("detail.html").Funcs(template.FuncMap{
	// icon reproduces lulu/html/widget/icon.twig: an inline SVG of the named
	// icon at the given size. The bodies are compile-time constants, never
	// user input, so returning template.HTML is safe here.
	"icon": svgIcon,
}).ParseFS(detailFS, "detail.html"))

// DetailPage is the typed model for the lulu theme live detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
//
// SiteName/Title/Description/Canonical/Robots/Lang mirror the shared
// page.Model shell (internal/page); the detail-specific data lives in Live,
// LiveCategories and Channels. The internal page API is expected to populate
// Title/Canonical/Alternates, the pre-resolved channel URLs and the
// site-internal playback paths before returning this model.
type DetailPage struct {
	// SiteName is the brand/site name used as the <title> suffix fallback
	// (v11 _doc_site = lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; when empty DocTitle derives it
	// from "{live.name} - {site}" (v11 title block `{_title} - {_doc_site}`).
	Title string `json:"title,omitempty"`
	// Description is an optional pre-resolved SEO description; when empty the
	// template derives it from Live.Blurb (v11 seo_meta via base.twig).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (built via url_rule.live by D05).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// LiveBase is the back-link target (v11 `_live_base`), defaulting to
	// "/live" (the language-prefixed form when not the default language).
	LiveBase string `json:"live_base,omitempty"`

	// Alternates is the hreflang list. live does not support multiple
	// languages, so it carries at most one entry — the default language —
	// exactly like v11 `page.alternates` (theme-data.md「直播详情页」).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Live is the live channel entity rendered on the detail page. Its URLs
	// carry only site-internal playback paths (PlaybackSource.SitePath).
	Live LiveDetail `json:"live"`

	// LiveCategories is the enabled category list carried for wire-contract
	// parity with GET /live/:id (v11 `live_categories`, sort ASC, id ASC).
	// The lulu detail template does not render category tabs (that is the
	// lulu live index page's 直播类型 filter), so this list is not rendered —
	// the same-category channel selector (Channels) is the detail page's
	// 选台器 (theme-data.md「直播详情页」).
	LiveCategories []LiveCategory `json:"live_categories,omitempty"`

	// Channels is the 选台器 / 同分类频道 channel list: same-category channels
	// (≤100, sort DESC, id ASC) with pre-resolved detail URLs. The template
	// renders the first 12 as the 更多直播 scroller (v11 `channels|slice(0,12)`).
	Channels []LiveChannel `json:"channels,omitempty"`

	// FloatAds is the floating ad pair data (v11 icon1 slot via
	// `ad_slot_rows('icon1')`), rendered up to two cards in
	// floating-ad-pair. Rows without an image are still rendered (v11 shows
	// the image-bearing media only when image != "").
	FloatAds []AdItem `json:"float_ads,omitempty"`

	// BannerAds is the foot banner data (v11 theme_ads.twig slot 'banner1'
	// via `ad_slot_rows('banner1')`). When empty the foot-ad block is omitted.
	BannerAds []AdItem `json:"banner_ads,omitempty"`
}

// Alternate is one hreflang entry in the document head (v11 page.alternates
// item: {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// AdItem is one server-rendered ad row (icon1/banner1 slot). URL is the ad
// target, Label the accessible fallback text (v11 ad.text → ad.note → 推广位),
// Image the media URL.
type AdItem struct {
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
	Image string `json:"image,omitempty"`
}

// DocTitle returns the document title: the explicit Title when set, otherwise
// "{live.name} - {site}" (v11 title block), falling back to the site name or
// the bare name/直播详情.
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	name := p.Live.DisplayName()
	if p.SiteName != "" {
		return name + " - " + p.SiteName
	}
	return name
}

// MetaDescription returns the SEO meta description: the pre-resolved
// Description when set, else the live blurb stripped of tags and truncated to
// 150 runes (v11 seo_meta deriving from blurb|striptags|slice(0,150)).
func (p DetailPage) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return truncateRunes(stripTags(p.Live.Blurb), 150)
}

// Sub returns the header subtitle (v11 _sub): the live sub when set, else the
// blurb stripped of tags and truncated to 80 runes.
func (p DetailPage) Sub() string {
	if p.Live.Sub != "" {
		return p.Live.Sub
	}
	return truncateRunes(stripTags(p.Live.Blurb), 80)
}

// BackHref returns the back-link target (v11 `_live_base`), defaulting to
// "/live".
func (p DetailPage) BackHref() string {
	if p.LiveBase != "" {
		return p.LiveBase
	}
	return "/live"
}

// ChannelList returns up to 12 same-category channels (v11
// `channels|slice(0, 12)`). The cap is applied at render time so Render stays
// faithful even when the caller passes more.
func (p DetailPage) ChannelList() []LiveChannel {
	return take(p.Channels, 12)
}

// FloatAdList returns up to 2 floating ads (v11 `_float_ads|slice(0, 2)`).
func (p DetailPage) FloatAdList() []AdItem {
	return take(p.FloatAds, 2)
}

// LiveDetail is the live channel entity rendered on the detail page. It mirrors
// the delivered LiveDetail shape (see the default theme live_detail package)
// and the PublicLive shape (server/service/live/public) minus the fields the
// first screen does not render, with one D5 difference: urls carry the
// site-internal playback path instead of the upstream source address.
type LiveDetail struct {
	ID     uint32 `json:"id"`
	CateID uint32 `json:"cate_id"`
	Name   string `json:"name"`
	Sub    string `json:"sub,omitempty"`
	En     string `json:"en,omitempty"`
	Pic    string `json:"pic,omitempty"`
	Blurb  string `json:"blurb,omitempty"`
	// Content is carried for PublicLive wire-contract parity; the lulu detail
	// template does not render a rich-text body (unlike the default theme).
	Content string `json:"content,omitempty"`

	// URLs are the playback lines ordered by sort ASC. Each entry carries the
	// site-internal playback path (PlaybackSource.SitePath) pre-resolved by
	// the internal page API; the upstream source URL is never present here.
	URLs []LiveURL `json:"urls,omitempty"`
}

// DisplayName returns the live display name, falling back to v11's
// T.t('pt_live_detail') default "直播详情".
func (l LiveDetail) DisplayName() string {
	if l.Name != "" {
		return l.Name
	}
	return "直播详情"
}

// FirstSitePath returns the site-internal playback path of the first line, or
// "" when there are no lines. It is the player's default source (v11 lulu-live
// plays the first line on load).
func (l LiveDetail) FirstSitePath() string {
	if len(l.URLs) == 0 {
		return ""
	}
	return l.URLs[0].SitePath
}

// FirstProtocol returns the protocol of the first line, or an empty string.
func (l LiveDetail) FirstProtocol() string {
	if len(l.URLs) == 0 {
		return ""
	}
	return l.URLs[0].Protocol
}

// LineLabel returns the display label for the line at 0-based index i: the
// quality when set, else "线路N" (v11 `{% if u.quality %}...{% else %}线路{{ loop.index }}{% endif %}`,
// which is 1-based).
func (l LiveDetail) LineLabel(i int) string {
	if i >= 0 && i < len(l.URLs) && l.URLs[i].Quality != "" {
		return l.URLs[i].Quality
	}
	return fmt.Sprintf("线路%d", i+1)
}

// LiveURL is one playback line (live_url row) in the detail output. Sort is the
// persisted value kept verbatim. The D5 difference from v11's PublicLiveURL is
// that URL (the upstream source) is replaced by SitePath (the site-internal
// proxy path): the player must never learn the source address.
type LiveURL struct {
	Sort     int    `json:"sort"`
	Quality  string `json:"quality,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	// SitePath is the site-internal playback path (/api/lives/{id}/play/{sort}),
	// pre-resolved from playback.PlaybackSource.SitePath. It is the only
	// address the player sees.
	SitePath string `json:"site_path"`
}

// LiveCategory is one enabled category (v11 live_categories item: id, name,
// en, pic — the public category shape from GET /api/live-categories). Carried
// for contract parity; not rendered by the lulu detail template.
type LiveCategory struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Pic  string `json:"pic"`
}

// LiveChannel is one 选台器 / 同分类频道 channel entry (v11 channels item — the
// public list item shape from GET /api/lives). URL is the pre-resolved channel
// detail link (url_live(ch.id)).
type LiveChannel struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Pic  string `json:"pic,omitempty"`
	URL  string `json:"url"`
}

// Render executes the lulu live detail template into w.
func Render(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"pause":    `<rect x="6" y="5" width="4" height="14" rx="1" fill="currentColor" stroke="none"/><rect x="14" y="5" width="4" height="14" rx="1" fill="currentColor" stroke="none"/>`,
	"volume":   `<path d="M11 5 6 9H3v6h3l5 4z"/><path d="M16 9a5 5 0 0 1 0 6"/>`,
	"close":    `<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// take returns the first n elements of s (nil-safe). It mirrors Twig's
// `slice(0, n)` for the same-category channel list and floating-ad pair.
func take[T any](s []T, n int) []T {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n]
}

// stripTags removes HTML tags from s — a minimal approximation of Twig's
// striptags filter, used only to derive the subtitle/meta description.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// truncateRunes truncates s to at most n runes (v11 `slice(0, n)`).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
