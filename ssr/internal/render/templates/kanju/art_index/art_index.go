// Package art_index renders the kanju theme 小说频道首页 (/art) as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/art/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/i18n.twig): art/index.twig only sets
// seo_module=art, page_title=T.t('pt_art'), card_module=art and page_mod=art,
// then reuses the generic list shell. With module != vod the generic shell
// drops the movie year filter and infinite scroll, and with page_mod=art it
// switches to the book card layout (aspect-ratio 2/3 posters and the url_art
// card fallback). The first screen — the "文章" title in the page bar and
// <h1>, the category chips nav, the article grid and the empty state — is
// fully server-rendered. The theme's htmx/fragment and infinite-scroll scripts
// are progressive enhancement and are intentionally absent here.
//
// This package is a self-contained feature slice: it owns the typed art-index
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调). Type-chip
// and card URLs fall back to the factory-default url_rule shapes
// (/type/{en}.html and /art/{id}.html); a custom url_rule must instead be
// supplied by the internal page API through the optional Href fields.
package art_index

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var templatesFS embed.FS

var tmpl = template.Must(template.ParseFS(templatesFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_art', 'zh-Hans') — the v11 channel page title
	// ("文章").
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
	// used when an item has no poster. The real asset URL is theme-pack
	// dependent and is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// ArtIndexPage is the typed model for the kanju theme 小说频道首页 first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// Field names mirror the wire contract documented in
// docs/contracts/theme-data.md 「小说频道首页」: hot_items/latest_items are the
// two source lists and type_items is the category chip list. module is not a
// field because it is constant for this page (always "art").
type ArtIndexPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_art', lang) ("文章").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta _sm_des for
	// seo_module=art, falling back to the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta _sm_key for
	// seo_module=art, falling back to the site keywords).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal /art or /{lang}/art (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// TypeItems are the category chips (v11 type_items, ≤16, shape
	// {id, en, name}). Only chips with a non-empty en are rendered.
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
// list-item shape). The v11 list item carries name/sub/remarks as resolved
// strings (name_fallback/sub_fallback/remarks_fallback are boolean flags, not
// display values), so only the resolved fields are modelled here. Href, when
// set by the internal page API, overrides the factory-default url_art(id)
// address.
type Item struct {
	ID           int64  `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Remarks      string `json:"remarks,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
	VipExclusive int    `json:"type_is_vip_exclusive,omitempty"`
	PointsPlay   int    `json:"vod_points_play,omitempty"`
	Points       int    `json:"vod_points,omitempty"`
	Href         string `json:"href,omitempty"`
}

// Render executes the kanju art index template into w.
func Render(w io.Writer, p ArtIndexPage) error {
	return tmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_art "文章").
func (p ArtIndexPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p ArtIndexPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p ArtIndexPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p ArtIndexPage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// DisplayItems resolves the grid source the way the v11 generic list does:
// `items|default(latest_items|default(hot_items|default(spotlight_items|
// default([]))))`. This page never sets items or spotlight_items, so the
// effective chain is latest_items, then hot_items, then empty. The Twig
// `default` filter treats an empty array as "empty", so a non-empty hot list
// is shown only when latest_items is empty.
func (p ArtIndexPage) DisplayItems() []Item {
	if len(p.LatestItems) > 0 {
		return p.LatestItems
	}
	if len(p.HotItems) > 0 {
		return p.HotItems
	}
	return nil
}

// VisibleTypeItems returns the category chips the v11 generic list renders:
// only entries with a non-empty en (the v11 `_cen` guard), capped at
// MaxTypeChips (v11 `type_items|slice(0, 16)`).
func (p ArtIndexPage) VisibleTypeItems() []TypeItem {
	out := make([]TypeItem, 0, MaxTypeChips)
	for _, c := range p.TypeItems {
		if c.En == "" {
			continue
		}
		out = append(out, c)
		if len(out) == MaxTypeChips {
			break
		}
	}
	return out
}

// HrefOr returns the category chip address: the API-resolved Href, else the
// factory-default url_type({en}) (v11 `url_type({en: _cen})`).
func (c TypeItem) HrefOr() string {
	if c.Href != "" {
		return c.Href
	}
	return DefaultTypeURL(c.En)
}

// DisplayName returns the resolved display name (v11 _name).
func (it Item) DisplayName() string { return it.Name }

// Poster returns Pic or PicThumb (v11 _pic).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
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

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (it Item) HasVip() bool { return it.VipExclusive != 0 }

// CoinPrice returns the displayed coin price (v11: vod_points_play fallback
// vod_points).
func (it Item) CoinPrice() int {
	if it.PointsPlay != 0 {
		return it.PointsPlay
	}
	return it.Points
}

// HasLock reports whether any lock badge renders (vip or coins).
func (it Item) HasLock() bool { return it.HasVip() || it.CoinPrice() > 0 }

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
