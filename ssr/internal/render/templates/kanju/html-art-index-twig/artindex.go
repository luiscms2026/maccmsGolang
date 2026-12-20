// Package artindex renders the kanju (看剧) theme 文章频道首页 (`/art`,
// v11 theme/kanju/html/art/index.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/art/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/icon.twig + widget/i18n.twig +
// layout/base.twig): index.twig only sets seo_module=art,
// page_title=T.t('pt_art', lang) ("文章"), card_module=art and page_mod=art,
// then reuses the generic list shell. With module != vod the generic shell
// drops the movie year filter and infinite scroll, and with page_mod=art it
// switches to the book card layout (aspect-ratio 2/3 posters and the url_art
// card fallback), so the page class is `k-page k-page--book k-page--art`.
// The first screen — the document title/SEO meta, the "文章" page bar and
// <h1>, the category chips nav, the article grid and the empty state — is
// fully server-rendered. The theme's htmx/fragment, rail/tabbar and
// infinite-scroll scripts are progressive enhancement and are intentionally
// absent here so the first screen stays readable and navigable without
// JavaScript.
//
// This package is a self-contained feature slice: it owns the typed art-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html, and its //go:embed glob does not recurse
// into templates/kanju/html-art-index-twig/*.html), so the internal page API
// must either render through this package directly or the shared renderer must
// learn to dispatch by theme — that wiring is pending integration (待联调).
// Type-chip and card URLs fall back to the factory-default url_rule shapes
// (/type/{en}.html and /art/{id}.html); a custom url_rule must instead be
// supplied by the internal page API through the optional Href fields.
//
// Deliberate, documented divergences from v11:
//
//  1. i18n copy is fixed to zh-Hans (the v11 lang.default factory value), the
//     same trade-off as the sibling kanju html-* slices: the SSR renders
//     zh-Hans only and has no language dispatch. The Lang field still drives
//     the <html lang> attribute and the internal page API injects a translated
//     Title when a non-default language is active; the UI labels (返回/筛选/
//     会员专享/VIP/需 N 金币) are the zh-Hans defaults.
//
//  2. SEO description/keywords are resolved by the internal page API from the
//     v11 seo_module=art config (maccms.seo.art.des/.key, falling back to
//     site.description/site.keywords) and passed in as plain text; this slice
//     only applies the v11 `|meta_text` normalization (whitespace collapse +
//     UTF-8 rune truncation to 150/200). strip_tags/html_entity_decode from
//     SocialMeta::plain are no-ops because the inputs are already plain text.
//
//  3. Favicon/apple-touch-icon model the v11 base.twig `theme('logo')`
//     branches: LogoIcon/LogoWebapp carry the img_url-resolved theme logo when
//     configured, otherwise the built-in brand assets are used.
//
//  4. year/area/type_is_vip_exclusive/vod_points_play/vod_points are VOD card
//     fields the shared content_card.twig reads; art list items never carry
//     them (ArtPublicService::formatListItem does not emit them), so the card's
//     vip/coins/year·area branches never trigger for art. They are modelled
//     defensively to keep the shared card's tag/attribute structure one-to-one
//     with v11.
package artindex

import (
	"embed"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
)

//go:embed index.html
var templatesFS embed.FS

// tmpl parses the embedded template; ParseFS names the root by its base name
// ("index.html"), the name the shared renderer must dispatch to once the embed
// glob includes templates/kanju/html-art-index-twig/*.
var tmpl = template.Must(template.ParseFS(templatesFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_art', 'zh-Hans') — the v11 article channel page
	// title ("文章").
	DefaultTitle = "文章"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (empty_text).
	DefaultEmptyText = "暂无内容"
	// DefaultCanonicalBase is the fixed literal channel canonical (Art.php
	// index(): canonical = /art or /{lang}/art, never UrlRuleService).
	DefaultCanonicalBase = "/art"
	// MaxTypeChips is the v11 `type_items|slice(0, 16)` cap on rendered
	// category chips.
	MaxTypeChips = 16
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// (v11 asset('images/placeholder/poster-1.svg')).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	// Favicon32 is the built-in 32px favicon fallback (v11 base.twig
	// asset('images/brand/favicon-32.png') when no theme logo icon).
	Favicon32 = "/theme/kanju/asset/images/brand/favicon-32.png"
	// Favicon192 is the built-in 192px icon fallback (v11 base.twig
	// asset('images/brand/icon-192.png')).
	Favicon192 = "/theme/kanju/asset/images/brand/icon-192.png"
	// AppleTouchIcon is the built-in 180px apple-touch-icon fallback (v11
	// base.twig asset('images/brand/icon-180.png') when no theme logo webapp).
	AppleTouchIcon = "/theme/kanju/asset/images/brand/icon-180.png"
	// MetaDescriptionLength is the v11 `|meta_text(150)` cap on the SEO meta
	// description (mb_substr length in UTF-8 code points).
	MetaDescriptionLength = 150
	// MetaKeywordsLength is the v11 `|meta_text(200)` cap on the SEO meta
	// keywords.
	MetaKeywordsLength = 200
)

// Page is the typed model for the kanju theme 文章频道首页 first screen. Every
// field that reaches the browser is escaped contextually by html/template;
// unsafe URL schemes are neutralized in href/src attributes.
//
// Field names mirror the wire contract the controller (Art::index) supplies:
// site.name, lang, page.canonical, page.alternates, the resolved SEO
// description/keywords, the theme logo (icon/webapp) and the three list shapes
// type_items/latest_items/hot_items. module is not a field because it is
// constant for this page (always "art").
type Page struct {
	// SiteName is the site name appended after the page title in <title> (v11
	// `{{ _title }} - {{ site.name }}`) and used as the
	// apple-mobile-web-app-title meta content.
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_art', lang)
	// ("文章").
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal /art or /{lang}/art (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Description is the resolved SEO meta description (v11 maccms.seo.art.des
	// falling back to site.description), normalized by MetaDescription.
	Description string `json:"description,omitempty"`
	// Keywords is the resolved SEO meta keywords (v11 maccms.seo.art.key
	// falling back to site.keywords), normalized by MetaKeywords.
	Keywords string `json:"keywords,omitempty"`
	// LogoIcon is the img_url-resolved theme logo icon (v11 base.twig
	// theme('logo').icon). When empty the built-in favicon assets are used.
	LogoIcon string `json:"logo_icon,omitempty"`
	// LogoWebapp is the img_url-resolved theme logo webapp/apple-touch icon
	// (v11 base.twig theme('logo').webapp). When empty the built-in
	// apple-touch-icon asset is used.
	LogoWebapp string `json:"logo_webapp,omitempty"`
	// TypeItems are the category chips (v11 type_items, shape
	// {id, en, name}). Only chips with a non-empty en are rendered, after the
	// v11 `slice(0, 16)` cap.
	TypeItems []TypeItem `json:"type_items,omitempty"`
	// LatestItems is the latest-article list (v11 latest_items, order=time).
	// It is the primary grid source.
	LatestItems []Item `json:"latest_items,omitempty"`
	// HotItems is the hot-article list (v11 hot_items, order=hits_week). The
	// generic list only falls back to it when latest_items is empty.
	HotItems []Item `json:"hot_items,omitempty"`
	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeItem is one category chip (v11 type_items[] entry {id, en, name}).
// Href, when set by the internal page API, overrides the factory-default
// url_type address derived from En.
type TypeItem struct {
	ID   int64  `json:"id,omitempty"`
	En   string `json:"en,omitempty"`
	Name string `json:"name"`
	Href string `json:"href,omitempty"`
}

// Item is one content card (v11 content_card.twig, fed by the GET /api/arts
// list-item shape). name/sub/remarks/blurb are resolved strings (the
// *_fallback fields are boolean flags, not display values, per
// ArtPublicService::formatListItem), so only the resolved fields drive the
// rendered tags; the fallback flags are carried for wire-contract fidelity.
// year/area/type_is_vip_exclusive/vod_points_play/vod_points are VOD card
// fields that are absent from art list items (always 0/""); they are modelled
// defensively to keep the shared card structure one-to-one with v11. Href,
// when set by the internal page API, overrides the factory-default url_art(id)
// address.
type Item struct {
	ID              int64  `json:"id,omitempty"`
	Name            string `json:"name,omitempty"`
	NameFallback    bool   `json:"name_fallback,omitempty"`
	Sub             string `json:"sub,omitempty"`
	SubFallback     bool   `json:"sub_fallback,omitempty"`
	Remarks         string `json:"remarks,omitempty"`
	RemarksFallback bool   `json:"remarks_fallback,omitempty"`
	Blurb           string `json:"blurb,omitempty"`
	BlurbFallback   bool   `json:"blurb_fallback,omitempty"`
	Pic             string `json:"pic,omitempty"`
	PicThumb        string `json:"pic_thumb,omitempty"`
	Year            int    `json:"year,omitempty"`
	Area            string `json:"area,omitempty"`
	VipExclusive    int    `json:"type_is_vip_exclusive,omitempty"`
	PointsPlay      int    `json:"vod_points_play,omitempty"`
	Points          int    `json:"vod_points,omitempty"`
	Href            string `json:"href,omitempty"`
}

// Render executes the kanju art index template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_art "文章").
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). The suffix is joined unconditionally, matching v11's
// `{{ _title }} - {{ site.name }}` (an empty site name still yields the
// trailing " - ").
func (p Page) DocumentTitle() string {
	return strings.Join([]string{p.TitleOr(), p.SiteName}, " - ")
}

// DisplayItems resolves the grid source the way the v11 generic list does:
// `items|default(latest_items|default(hot_items|default(spotlight_items|
// default([]))))`. This page never sets items or spotlight_items, so the
// effective chain is latest_items, then hot_items, then empty. The Twig
// `default` filter treats an empty array as "empty", so a non-empty hot list
// is shown only when latest_items is empty.
func (p Page) DisplayItems() []Item {
	if len(p.LatestItems) > 0 {
		return p.LatestItems
	}
	if len(p.HotItems) > 0 {
		return p.HotItems
	}
	return nil
}

// HasTypeNav reports whether the category chips nav renders at all: v11 wraps
// the nav in `elseif type_items|default([])|length`, so any non-empty
// type_items renders the <nav> even if every chip's en is empty (the nav is
// then simply empty).
func (p Page) HasTypeNav() bool { return len(p.TypeItems) > 0 }

// TypeChips returns the category chips the v11 generic list renders, in v11
// order: `type_items|slice(0, 16)` first (truncate), then the `_cen != ”`
// guard filters chips with an empty en. Chips beyond the first 16 are never
// rendered even when they carry a non-empty en.
func (p Page) TypeChips() []TypeItem {
	items := p.TypeItems
	if len(items) > MaxTypeChips {
		items = items[:MaxTypeChips]
	}
	out := make([]TypeItem, 0, len(items))
	for _, c := range items {
		if c.En == "" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// metaWS collapses any whitespace run to a single space (v11 meta_text's
// `preg_replace('/\s+/u', ' ', …)`).
var metaWS = regexp.MustCompile(`\s+`)

// MetaDescription returns the SEO meta description: the resolved Description
// collapsed to single spaces, trimmed and truncated to MetaDescriptionLength
// runes (v11 `…|meta_text(150)`).
func (p Page) MetaDescription() string {
	return metaText(p.Description, MetaDescriptionLength)
}

// MetaKeywords returns the SEO meta keywords: the resolved Keywords collapsed
// to single spaces, trimmed and truncated to MetaKeywordsLength runes (v11
// `…|meta_text(200)`).
func (p Page) MetaKeywords() string {
	return metaText(p.Keywords, MetaKeywordsLength)
}

func metaText(s string, n int) string {
	s = strings.TrimSpace(metaWS.ReplaceAllString(s, " "))
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// AppleTouchIconOr returns the apple-touch-icon URL: LogoWebapp (img_url
// resolved theme logo) when set, else the built-in icon-180 asset (v11
// base.twig `_k_logo.webapp ?: asset('images/brand/icon-180.png')`).
func (p Page) AppleTouchIconOr() string {
	if p.LogoWebapp != "" {
		return p.LogoWebapp
	}
	return AppleTouchIcon
}

// HrefOr returns the category chip address: the API-resolved Href, else the
// factory-default url_type({en}) (v11 `url_type({en: _cen})`).
func (c TypeItem) HrefOr() string {
	if c.Href != "" {
		return c.Href
	}
	return DefaultTypeURL(c.En)
}

// DisplayName returns the resolved display name (v11 _name; name is always the
// resolved string, name_fallback is only a boolean signal flag).
func (it Item) DisplayName() string { return it.Name }

// Poster returns the resolved poster URL (v11 _pic: pic, then pic_thumb),
// falling back to the built-in placeholder poster (v11 content_card.twig's
// `else` branch uses asset('images/placeholder/poster-1.svg')).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	if it.PicThumb != "" {
		return it.PicThumb
	}
	return PlaceholderPoster
}

// CardHref returns the card target (v11 content_card.twig with card_module=art:
// it.url, else url_art(id), else "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultArtURL(it.ID)
	}
	return "#"
}

// Meta returns the card sub-line (v11 _sub; when absent or equal to the name,
// derives "year · area" from Year/Area).
func (it Item) Meta() string {
	sub := it.Sub
	if sub == "" {
		sub = it.Blurb
	}
	name := it.DisplayName()
	if sub != "" && sub != name {
		return sub
	}
	switch {
	case it.Year != 0 && it.Area != "":
		return strconv.Itoa(it.Year) + " · " + it.Area
	case it.Year != 0:
		return strconv.Itoa(it.Year)
	case it.Area != "":
		return it.Area
	default:
		return ""
	}
}

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive truthy).
func (it Item) HasVip() bool { return it.VipExclusive != 0 }

// CoinPrice returns the displayed coin price (v11: vod_points_play fallback
// vod_points).
func (it Item) CoinPrice() int {
	if it.PointsPlay != 0 {
		return it.PointsPlay
	}
	return it.Points
}

// HasCoins reports whether the coins lock renders: v11 `_coin_price > 0`
// (strictly positive; a negative price renders no lock).
func (it Item) HasCoins() bool { return it.CoinPrice() > 0 }

// HasLock reports whether any lock badge renders (v11
// `_vip_exclusive or _coin_price > 0`).
func (it Item) HasLock() bool { return it.HasVip() || it.HasCoins() }

// DefaultArtURL returns the factory-default url_rule.art address:
// /art/{id}.html.
func DefaultArtURL(id int64) string {
	return "/art/" + strconv.FormatInt(id, 10) + ".html"
}

// DefaultTypeURL returns the factory-default url_rule.type address:
// /type/{en}.html.
func DefaultTypeURL(en string) string {
	return "/type/" + en + ".html"
}
