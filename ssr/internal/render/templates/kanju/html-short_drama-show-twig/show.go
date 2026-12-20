// Package short_drama_show renders the kanju (看剧) theme short-drama immersive
// player page (`/short-drama/{id}`, v11 `plugin/kanjutheme/controller/ShortDrama::show`
// → theme/kanju/html/short_drama/show.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed show-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/kanju/html-short_drama-show-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调). It does not touch any public template, registry, route,
// menu or shared model.
//
// Faithful to v11 theme/kanju/html/short_drama/show.twig (which extends
// kanju/html/layout/base.twig with shell_layout='immersive' and
// show_topnav=false): the immersive vertical player shell — the back link to
// /short-drama, the server-rendered slide pager (one <section> per feed item
// carrying the vod id/title/episode/heat/comment-count data attributes, a
// poster <img> and a poster <video>), the up/down switch controls, the PC
// "接下来" (up-next) cover list and the right-side tool rail
// (playlist/comment/episodes/source/rate) — are all produced without
// JavaScript. The theme's vertical-swipe player, mute, fullscreen, rate and
// picker behaviours are progressive enhancement driven by the data-k-* hooks
// and short.js, and are intentionally absent here so the first screen stays
// readable without JavaScript.
//
// The document title is fixed by v11 show.twig to "短剧 - {site}" (it does not
// fall through to a page_title), and the two stylesheets are
// short.css?v=1797500100 and player.css?v=1796400016 (the show.twig page_css
// block). Each slide's poster falls back to asset('images/placeholder/
// poster-1.svg') when it.pic is empty (v11 `_pic != "" ? _pic : _ph`).
//
// v11 route: GET /short-drama/:id → ShortDrama::show (routes.tsv:1073).
//
// Deliberate, documented divergences from v11 (待联调):
//
//  1. The base.twig full shell (data-app-shell-layout / data-k-hide-topnav /
//     seo_meta / favicon / tokens/shell CSS and the `<script>` bootstrap) is
//     not emitted here; the slice outputs a minimal standalone document so the
//     first screen stays readable without JavaScript, matching the sibling
//     kanju html-short_drama-index-twig slice convention.
//  2. The internal page API must resolve short_id / short_index / items and
//     dispatch to this package's Render by theme — not yet wired.
//  3. v11's `theme_ads` (slot=vod_r) side rail depends on theme ad
//     configuration that the SSR page model does not carry, so it is not
//     rendered (same trade-off as the sibling index slice).
//  4. Copy is fixed zh-Hans (「接下来」…): `T.t('short_next_up', lang)` i18n is
//     not wired (the controller injects lang; this slice hardcodes zh-Hans).
//  5. data-* attributes ending in -href/-src/-url/-action are URL-filtered by
//     Go html/template (javascript: → #ZgotmplZ), stricter than v11's
//     `e('html_attr')`; a safe enhancement for normal URLs.
package short_drama_show

import (
	"embed"
	"html/template"
	"io"
)

//go:embed show.html
var showFS embed.FS

var showTmpl = template.Must(template.New("show.html").Funcs(template.FuncMap{
	"inc": func(i int) int { return i + 1 },
	"add": func(a, b int) int { return a + b },
}).ParseFS(showFS, "show.html"))

// defaultAssetBase is the built-in kanju theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/kanju/asset"

// shortCSS is the v11 kanju shorts stylesheet URL (show.twig page_css block:
// asset('css/short.css')?v=1797500100).
const shortCSS = defaultAssetBase + "/css/short.css?v=1797500100"

// playerCSS is the v11 kanju player stylesheet URL (show.twig page_css block:
// asset('css/player.css')?v=1796400016).
const playerCSS = defaultAssetBase + "/css/player.css?v=1796400016"

// placeholderPoster is the no-poster placeholder asset (v11 show.twig
// `_ph = asset('images/placeholder/poster-1.svg')`).
const placeholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// placeholderAssetBase is the v11 show.twig data-k-asset-base value
// (asset('images/placeholder/')).
const placeholderAssetBase = defaultAssetBase + "/images/placeholder/"

// defaultLang is the html lang fallback (v11 site.default_lang default).
const defaultLang = "zh-Hans"

// defaultShortID is v11 show.twig `short_id|default('1')`.
const defaultShortID = "1"

// backHref is the fixed back-link target (v11 show.twig `/short-drama`).
const backHref = "/short-drama"

// Page is the typed model for the kanju short-drama immersive show page
// (/short-drama/{id}) first screen. Every field that reaches the browser is
// escaped contextually by html/template.
//
// ShortID/ShortIndex/Items are resolved by the internal page API before
// rendering (the SSR process never talks to business storage): they mirror the
// three context keys the v11 ShortDrama::show controller passes to
// short_drama/show.twig — short_id, short_index and items.
type Page struct {
	// SiteName is the brand/site name used as the document-title suffix (v11
	// site.name).
	SiteName string `json:"site_name,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// ShortID is the requested short-drama identifier (v11 short_id, the URL
	// :id segment). Empty defaults to "1".
	ShortID string `json:"short_id,omitempty"`
	// ShortIndex is the active slide index within Items (v11 short_index /
	// `idx`). It is used verbatim for the active-slide marker, the
	// "{idx+1} / {len}" counter and the up-next goto offsets, exactly as v11
	// show.twig does.
	ShortIndex int `json:"short_index,omitempty"`
	// Items are the vertical feed slides (v11 items).
	Items []Item `json:"items,omitempty"`
}

// Item is one vertical short-drama slide. It mirrors the fields of the v11
// feed card that show.twig reads — id/title/ep/heat/comment_count/pic (the
// ShortDramaFeedService mapFeedItems shape). show.twig does not read vod_id,
// poster_url, href or play_href, so those are intentionally absent.
type Item struct {
	// ID is the vod id (v11 it.id), rendered on data-vod-id.
	ID int64 `json:"id,omitempty"`
	// Title is the short-drama title (v11 it.title).
	Title string `json:"title,omitempty"`
	// Ep is the episode/status line (v11 it.ep: remarks fallback 正片).
	Ep string `json:"ep,omitempty"`
	// Heat is the popularity/play count (v11 it.heat, the vod hits).
	Heat int `json:"heat,omitempty"`
	// CommentCount is the top-level approved comment count (v11
	// it.comment_count).
	CommentCount int `json:"comment_count,omitempty"`
	// Pic is the poster image URL (v11 it.pic); empty renders the placeholder.
	Pic string `json:"pic,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// LangOr returns the html lang attribute, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document <title> (v11 show.twig title block, which is
// fixed to "短剧 - {site}"): the "短剧 - " prefix is always emitted even when
// the site name is empty, matching v11.
func (p Page) DocTitle() string {
	return "短剧 - " + p.SiteName
}

// ShortIDOr returns the resolved short id (v11 `short_id|default('1')`).
func (p Page) ShortIDOr() string {
	if p.ShortID != "" {
		return p.ShortID
	}
	return defaultShortID
}

// ShortCSS returns the short.css asset URL (v11 show.twig page_css block).
func (Page) ShortCSS() string { return shortCSS }

// PlayerCSS returns the player.css asset URL (v11 show.twig page_css block).
func (Page) PlayerCSS() string { return playerCSS }

// AssetBase returns the data-k-asset-base value (v11 asset('images/
// placeholder/')).
func (Page) AssetBase() string { return placeholderAssetBase }

// BackHref returns the back-link target (v11 show.twig `/short-drama`).
func (Page) BackHref() string { return backHref }

// ItemCount returns the number of slides (v11 items|length).
func (p Page) ItemCount() int { return len(p.Items) }

// CountCurrent returns the "{idx + 1}" numerator for the up/down switch counter
// (v11 `idx + 1`), used verbatim without clamping.
func (p Page) CountCurrent() int { return p.ShortIndex + 1 }

// ActiveItem returns the slide whose id/title/comment-count drive the tool rail
// (v11 `items[idx]|default(items[0]|default({}))`): the item at ShortIndex when
// in range, otherwise the first item, otherwise the zero Item.
func (p Page) ActiveItem() Item {
	if p.ShortIndex >= 0 && p.ShortIndex < len(p.Items) {
		return p.Items[p.ShortIndex]
	}
	if len(p.Items) > 0 {
		return p.Items[0]
	}
	return Item{}
}

// ActiveCommentCount returns the tool-rail comment badge count (v11
// `it0.comment_count|default(0)`).
func (p Page) ActiveCommentCount() int { return p.ActiveItem().CommentCount }

// HasComments reports whether the comment badge must show a count (v11
// `_cc <= 0` hides the badge).
func (p Page) HasComments() bool { return p.ActiveCommentCount() > 0 }

// Next returns the PC up-next cover list (v11 `items|slice(idx + 1, 8)`: start
// at the slide after the active index, at most 8 items).
func (p Page) Next() []Item {
	start := p.ShortIndex + 1
	if start < 0 || start >= len(p.Items) {
		return nil
	}
	end := start + 8
	if end > len(p.Items) {
		end = len(p.Items)
	}
	return p.Items[start:end]
}

// HasNext reports whether the up-next list is non-empty (v11
// `{% if _next|length == 0 %} hidden{% endif %}`).
func (p Page) HasNext() bool { return len(p.Next()) > 0 }

// Poster returns the slide poster <img>/<video> src: Pic when non-empty,
// otherwise the placeholder poster (v11 `_pic != "" ? _pic : _ph`). v11 does
// not apply the "no pic" sentinel cleanup here, so an empty string is the only
// fallback trigger.
func (i Item) Poster() string {
	if i.Pic != "" {
		return i.Pic
	}
	return placeholderPoster
}

// Render executes the kanju short-drama show template into w. Defaults are
// applied to a local copy (language) so the embedded template can read fields
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return showTmpl.Execute(w, p)
}
