// Package short_drama_index renders the lulu (噜噜视频) theme short-drama
// immersive feed first screen (v11 theme/lulu/html/short_drama/index.twig,
// served at `GET /short-drama`) as a server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/short_drama/index.twig: the topbar (tabs +
// search + mute), the server-rendered empty state, the vertical feed of short
// drama slides (poster/placeholder, video element, playback state, info,
// first-slide actions, progress, floating ads), the desktop prev/next controls,
// the position live region and the popup ad slot are all produced without
// JavaScript. The theme's short.js player (like/comment/favorite/share counts,
// cursor paging via data-feed-url, mute/unmute, ad close) and the
// vv-short-video-player runtime are progressive enhancement and are
// intentionally absent here so the first screen stays readable and navigable
// without JS.
//
// The v11 index template is rendered by the kanjutheme-owned route
// `/short-drama` (plugin/kanjutheme/controller/ShortDrama.php::index →
// `short_drama/index`) while the lulu theme is active — a documented
// cross-plugin dependency (theme-parity.md §5.3). This package only renders the
// lulu template; the route mount and the feed data assembly (server
// cmsplugin/lulutheme/shortdrama Card → this Item) stay with the integrator.
//
// Like-count semantics (v11 comment in the template): the 点赞数 is the
// ContentVoteService up count (`like_count`, enriched by
// LuluShortDramaFeedService), NOT the play heat; SSR lets lulu short.js call
// /like-counts to backfill, so `heat` is only rendered on the slide's
// data-heat attribute and never as the like count.
//
// Asset URLs: v11 asset() for the built-in lulu pack resolves to
// /theme/{pack}/asset. The placeholder poster, the data-k-asset-base path and
// the page stylesheet (lulu-shorts.css) are emitted under that built-in
// prefix, exactly like the sibling lulu vod_index slice. Ad image URLs are
// pre-resolved by the provider (v11 img_url); this renderer only emits the
// string it is given, contextually escaped.
//
// One deliberate, documented divergence from v11: the template escapes
// href/poster/data-href/data-src with Twig's e('html_attr'), which leaves a
// javascript: URL verbatim. Go html/template applies URL sanitization in those
// attribute contexts, neutralizing a javascript: value to #ZgotmplZ. This is
// stricter (safer) than v11 and is consistent with the sibling lulu slices;
// in practice these attributes only ever carry provider-resolved internal
// paths (a slide href like /short-drama/{id}), so no real page is affected.
package short_drama_index

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset. The placeholder poster,
// the data-k-asset-base path and the page stylesheet live under this prefix.
const defaultAssetBase = "/theme/lulu/asset"

// PlaceholderPoster is the no-poster fallback image (v11 asset('images/
// placeholder/poster-1.svg')).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// PlaceholderBase is the data-k-asset-base path (v11 asset('images/
// placeholder/'), trailing slash preserved).
const PlaceholderBase = defaultAssetBase + "/images/placeholder/"

// StyleHref is the page stylesheet href (v11 page_css block
// asset('css/lulu-shorts.css') with the v11 build version query).
const StyleHref = defaultAssetBase + "/css/lulu-shorts.css?v=1797701400"

// Defaults mirroring v11 (zh-Hans) constants.
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultPageTitle is the v11 short-drama page title (title block 短视频).
	defaultPageTitle = "短视频"
	// defaultPrepLead is v11 i18n prep_lead (zh-Hans) "正在准备播放".
	defaultPrepLead = "正在准备播放"
	// defaultEmptyStrong / defaultEmptyHint are the v11 empty-state copy.
	defaultEmptyStrong = "暂无短视频"
	defaultEmptyHint   = "请先在后台采集影片，或稍后再来看看。"
	// feedURL is the v11 data-feed-url constant.
	feedURL = "/api/plugins/lulutheme/short-drama/feed"
)

// Alternate is one hreflang alternate link (v11 page.alternates {lang, href}).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one short-drama feed slide, mirroring v11
// ShortDramaFeedService::mapFeedItems enriched with like_count by
// LuluShortDramaFeedService. Every field that reaches the browser is escaped
// contextually by html/template.
type Item struct {
	// PosterURL is the poster image; Pic is its fallback (v11
	// `it.poster_url|default(it.pic)`). The provider pre-resolves the image
	// URL; an empty/no-pic value renders the placeholder poster.
	PosterURL string `json:"poster_url,omitempty"`
	Pic       string `json:"pic,omitempty"`
	// Title is the display title (v11 `it.title`); the server Card maps its
	// `name` here.
	Title string `json:"title,omitempty"`
	// Author is the author (v11 `it.author`), VodActor its fallback (v11
	// `it.vod_actor`). The v11 mapFeedItems does not set either, so the author
	// line is normally empty.
	Author   string `json:"author,omitempty"`
	VodActor string `json:"vod_actor,omitempty"`
	// LikeCount is the 顶踩 up count (v11 `it.like_count`), never the heat.
	LikeCount int64 `json:"like_count,omitempty"`
	// FavoriteCount is v11 `it.favorite_count` (default 0, unset by the feed).
	FavoriteCount int64 `json:"favorite_count,omitempty"`
	// CommentCount is v11 `it.comment_count`.
	CommentCount int64 `json:"comment_count,omitempty"`
	// VodID is the numeric vod id (v11 `it.vod_id`); ID is its string form
	// (v11 `it.id`). VodID wins when both are set.
	VodID int64  `json:"vod_id,omitempty"`
	ID    string `json:"id,omitempty"`
	// Ep is the episode label (v11 `it.ep`, remarks or "正片").
	Ep string `json:"ep,omitempty"`
	// Heat is the play heat (v11 `it.heat`); only ever rendered on data-heat.
	Heat int64 `json:"heat,omitempty"`
	// Href is the slide detail link (v11 `it.href`, /short-drama/{id}).
	Href string `json:"href,omitempty"`
}

// Ad is one ad-slot row (v11 ad_slot_rows('icon1'|'popup') shape
// {url, text, note, image}). Image is pre-resolved by the provider (v11
// img_url); the other fields are emitted contextually escaped.
type Ad struct {
	URL   string `json:"url,omitempty"`
	Text  string `json:"text,omitempty"`
	Note  string `json:"note,omitempty"`
	Image string `json:"image,omitempty"`
}

// Page is the typed model for the lulu theme short-drama feed first screen.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// favicon/alternates) are produced by the internal page API before rendering
// (the SSR process never talks to business storage). PrepLead defaults to the
// v11 zh-Hans "正在准备播放" on Render.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty, DocTitle
	// composes "短视频 - {SiteName}" (v11 title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Items are the short-drama feed slides rendered in order.
	Items []Item `json:"items,omitempty"`
	// NextCursor is the opaque feed cursor (v11 next_cursor) rendered on
	// data-feed-cursor for the JS pager.
	NextCursor string `json:"next_cursor,omitempty"`
	// PrepLead is the loading lead text; empty defaults to "正在准备播放".
	PrepLead string `json:"prep_lead,omitempty"`

	// FloatAds are the icon1-slot ad rows (v11 _float_ads). Only the first two
	// render, and only on the first slide.
	FloatAds []Ad `json:"float_ads,omitempty"`
	// PopupAds are the popup-slot ad rows (v11 _popup_ads). Only the first
	// renders.
	PopupAds []Ad `json:"popup_ads,omitempty"`
}

// Poster returns the poster image: PosterURL when set, otherwise Pic (v11
// `it.poster_url|default(it.pic)`).
func (it Item) Poster() string {
	if it.PosterURL != "" {
		return it.PosterURL
	}
	return it.Pic
}

// PosterSrc returns the <img>/<video> poster src: the resolved poster, or the
// placeholder poster when there is no poster (v11 _src = _pic when non-empty,
// else _ph).
func (it Item) PosterSrc() string {
	if p := it.Poster(); p != "" {
		return p
	}
	return PlaceholderPoster
}

// AuthorName returns the author line: Author when set, otherwise VodActor (v11
// `it.author|default(it.vod_actor)`).
func (it Item) AuthorName() string {
	if it.Author != "" {
		return it.Author
	}
	return it.VodActor
}

// VodIDOr returns the resolved numeric vod id: VodID when positive, otherwise
// the parsed ID string, otherwise 0 (v11 `it.vod_id|default(it.id|default(0))`).
func (it Item) VodIDOr() int64 {
	if it.VodID > 0 {
		return it.VodID
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(it.ID), 10, 64); err == nil {
		return n
	}
	return 0
}

// HrefOr returns the slide detail link: Href when set, otherwise
// "/short-drama/{id}" (v11 `it.href|default('/short-drama/' ~ it.id|default(0))`).
func (it Item) HrefOr() string {
	if it.Href != "" {
		return it.Href
	}
	id := strings.TrimSpace(it.ID)
	if id == "" {
		id = "0"
	}
	return "/short-drama/" + id
}

// EpOr returns the episode label (v11 it.ep, default empty).
func (it Item) EpOr() string { return it.Ep }

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// DocTitle returns the document <title> (v11 title block
// `短视频 - {{ _doc_site }}`): Title when set, otherwise "{defaultPageTitle} -
// {SiteName}", otherwise defaultPageTitle alone.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultPageTitle + " - " + p.SiteName
	}
	return defaultPageTitle
}

// PrepLeadOr returns the loading lead text, defaulting to "正在准备播放".
func (p Page) PrepLeadOr() string {
	if p.PrepLead != "" {
		return p.PrepLead
	}
	return defaultPrepLead
}

// ItemCount returns the number of feed items (v11 `items|length`).
func (p Page) ItemCount() int { return len(p.Items) }

// HasItems reports whether the feed renders slides (v11 `items|length == 0`
// empty-state branch).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// HasDesktopControls reports whether the desktop prev/next controls render
// (v11 `items|length > 1`).
func (p Page) HasDesktopControls() bool { return len(p.Items) > 1 }

// FirstTitle returns the first slide's title for the position live region
// (v11 items[0].title, default empty).
func (p Page) FirstTitle() string {
	if len(p.Items) == 0 {
		return ""
	}
	return p.Items[0].Title
}

// FloatAdPair returns the first two float ads (v11 `_float_ads|slice(0, 2)`).
func (p Page) FloatAdPair() []Ad {
	if len(p.FloatAds) >= 2 {
		return p.FloatAds[:2]
	}
	return p.FloatAds
}

// HasFloatAds reports whether the first slide renders the floating ad pair
// (v11 `_float_ads|length >= 2`).
func (p Page) HasFloatAds() bool { return len(p.FloatAds) >= 2 }

// HasPopupAd reports whether the popup ad slot renders a card (v11
// `_popup_ads|length > 0`).
func (p Page) HasPopupAd() bool { return len(p.PopupAds) > 0 }

// PopupAd returns the first popup ad (v11 `_popup_ads[0]`); the zero Ad when
// absent.
func (p Page) PopupAd() Ad {
	if len(p.PopupAds) == 0 {
		return Ad{}
	}
	return p.PopupAds[0]
}

// Label returns the ad's aria-label/text: Text when set, otherwise Note,
// otherwise "广告" (v11 `ad.text|default(ad.note|default('广告'))`).
func (a Ad) Label() string {
	if a.Text != "" {
		return a.Text
	}
	if a.Note != "" {
		return a.Note
	}
	return "广告"
}

// NoteOr returns the ad note, defaulting to "广告" (v11 `ad.note|default('广告')`,
// used for the popup ad image alt).
func (a Ad) NoteOr() string {
	if a.Note != "" {
		return a.Note
	}
	return "广告"
}

// HrefOr returns the ad link: URL when set, otherwise "#" (v11 _href when
// non-empty, else "#").
func (a Ad) HrefOr() string {
	if a.URL != "" {
		return a.URL
	}
	return "#"
}

// Render executes the lulu short-drama feed template into w. The prep-lead
// default is applied to a local copy so the embedded template can read fields
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PrepLead == "" {
		p.PrepLead = defaultPrepLead
	}
	return indexTmpl.Execute(w, p)
}
