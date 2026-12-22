// Package manga_index renders the kanju theme 漫画频道首页 (manga channel home,
// GET /manga and GET /:lang/manga, v11 Manga::index,
// theme/kanju/html/manga/index.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/manga/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/i18n.twig): manga/index.twig only sets
// page_title = T.t('pt_manga', lang) ("漫画"), card_module = 'manga' and
// page_mod = 'manga', then reuses the generic list shell. Manga::index feeds
// the page with module=manga, spotlight_items, latest_items, hot_items,
// type_root and type_items — no `items` and no `pagination`. Because
// page_mod=card_module=manga, the shell switches to the book layout
// (k-page--book k-page--manga, fixed 2/3 posters, url_manga card fallback).
//
// The generic shell's chip nav renders for the non-vod branch whenever
// `type_items` is non-empty (the category chips, `url_type({en})` links); the
// vod-only filter/year chips and the vod-only infinite-scroll pager are never
// rendered for the manga module. The card grid source is the generic shell's
// fallback chain `items|default(latest_items|default(hot_items|default(
// spotlight_items|default([]))))` — since Manga::index supplies no `items`,
// GridItems resolves latest → hot → spotlight (the v11 channel home therefore
// shows `latest_items`, 12 最新漫画). `type_root` and `trace_id` are passed by
// the controller but consumed nowhere in manga/index.twig (or the generic list
// shell), so they are deliberately not modelled.
//
// The first screen — the "漫画" title in the page bar and <h1>, the category
// chips, the manga card grid and the empty state — is fully server-rendered
// and readable without JavaScript. The theme's htmx/fragment, top-nav,
// side-rail, tab-bar, ads and infinite-scroll scripts are progressive
// enhancement or separate widget slices and are intentionally absent here so
// the first screen stays readable without JS.
//
// This package is a self-contained feature slice: it owns the typed channel
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly — that
// wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in
// href/src attributes (javascript: becomes #ZgotmplZ). The poster aspect-ratio
// style is a fixed v11 literal (no user input); item names/pics are escaped in
// the card title, alt and href attributes.
//
// URL generation is owned by the D05 url_rule service in the server module
// (server/service/ssr/urlrule), which this standalone ssr module cannot
// import: card links (url_rule.manga, factory /manga/{id}.html) and category
// chip links (url_rule.type, factory /type/{en}.html) arrive pre-resolved via
// Item.Href / TypeItem.Href, and this slice only applies the v11 factory
// defaults when they are empty.
package manga_index

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed index.html
var templatesFS embed.FS

// tmpl mirrors the future render.Render lookup: ParseFS names the template by
// the file's base name, so "index.html" is the name the internal page API must
// put in page.Model.Template once the render embed glob includes
// templates/kanju/manga_index/*.html.
var tmpl = template.Must(template.ParseFS(templatesFS, "index.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_manga', 'zh-Hans') — the v11 manga channel home
	// title ("漫画", theme/kanju/html/manga/index.twig).
	DefaultTitle = "漫画"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (empty_text).
	DefaultEmptyText = "暂无内容"
	// DefaultCanonicalBase is the fixed literal channel canonical (Manga::index:
	// $contentPath = '/manga'; the lang-prefixed variant '/{lang}/manga' is
	// resolved upstream by the internal page API).
	DefaultCanonicalBase = "/manga"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') ("返回"), the back-link
	// aria-label (v11 list.twig header bar).
	DefaultBackLabel = "返回"
	// DefaultFiltersAria is T.t('ais_filters', 'zh-Hans') ("筛选"), the chips
	// nav aria-label (v11 list.twig type_items branch).
	DefaultFiltersAria = "筛选"
	// PlaceholderPoster is the built-in kanju placeholder poster asset used
	// when an item has no poster (v11 `asset('images/placeholder/poster-1.svg')`
	// = /theme/kanju/asset/images/placeholder/poster-1.svg).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	// maxTypeChips mirrors v11 `type_items|slice(0, 16)`.
	maxTypeChips = 16
)

// IndexPage is the typed model for the kanju theme manga channel home first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// Field names mirror the wire contract the v11 Manga::index controller supplies
// to manga/index.twig: site.name, lang, page.canonical, page.alternates,
// spotlight_items, latest_items, hot_items and type_items. module is not a
// field because it is constant for this page (always "manga"); type_root and
// trace_id are passed by the controller but unused by this template, so they
// are not modelled.
type IndexPage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11: `{{ _title }} - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title (_title); v11 default T.t('pt_manga', lang)
	// ("漫画").
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta, site fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta, site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the fixed literal canonical /manga or /{lang}/manga
	// (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`

	// SpotlightItems is the spotlight list (v11 spotlight_items, 24 月榜).
	// It is the last fallback of the generic shell's card source chain.
	SpotlightItems []Item `json:"spotlight_items,omitempty"`
	// LatestItems is the latest list (v11 latest_items, 12 最新). It is the
	// primary card source for this channel home.
	LatestItems []Item `json:"latest_items,omitempty"`
	// HotItems is the hot list (v11 hot_items, 10 周榜).
	HotItems []Item `json:"hot_items,omitempty"`

	// TypeItems is the category chip list (v11 type_items, up to 16 rows with
	// id/en/name). TypeChips renders the filtered/sliced subset.
	TypeItems []TypeItem `json:"type_items,omitempty"`

	// EmptyText overrides the empty-list placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeItem is one category chip row (v11 type_items item: id, en, name).
type TypeItem struct {
	ID int64 `json:"id,omitempty"`
	// En is the category url alias (v11 type.en); chips with an empty En are
	// skipped (v11 `{% if _cen != '' %}`).
	En   string `json:"en,omitempty"`
	Name string `json:"name,omitempty"`
	// Href is the pre-resolved category link (url_rule.type). Empty falls back
	// to the factory default /type/{en}.html.
	Href string `json:"href,omitempty"`
}

// TypeHref returns the category chip link target: the pre-resolved Href when
// set, else the factory default url_rule.type (/type/{en}.html).
func (t TypeItem) TypeHref() string {
	if t.Href != "" {
		return t.Href
	}
	return DefaultTypeURL(t.En)
}

// Item is one content card (v11 content_card.twig with card_module=manga, fed
// by the manga list-item shape). The v11 list item carries name/sub/remarks as
// resolved strings, so only the resolved fields are modelled here. Href, when
// set by the internal page API, overrides the factory-default url_manga(id)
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

// Render executes the kanju manga channel home template into w.
func Render(w io.Writer, p IndexPage) error {
	return tmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_manga "漫画").
func (p IndexPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p IndexPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p IndexPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p IndexPage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// GridItems resolves the card grid source, mirroring the generic shell's
// `items|default(latest_items|default(hot_items|default(spotlight_items|default([]))))`
// chain. Manga::index supplies no `items`, so the effective order is
// latest → hot → spotlight; when every list is empty the grid renders the
// empty state.
func (p IndexPage) GridItems() []Item {
	if len(p.LatestItems) > 0 {
		return p.LatestItems
	}
	if len(p.HotItems) > 0 {
		return p.HotItems
	}
	return p.SpotlightItems
}

// TypeChips returns the category chips to render (v11 list.twig
// `type_items|slice(0, 16)` filtered to non-empty `en`, first-occurrence
// order). It never mutates p.TypeItems.
func (p IndexPage) TypeChips() []TypeItem {
	out := make([]TypeItem, 0, len(p.TypeItems))
	for _, c := range p.TypeItems {
		if c.En == "" {
			continue
		}
		out = append(out, c)
		if len(out) == maxTypeChips {
			break
		}
	}
	return out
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

// CardHref returns the card target (v11 content_card.twig with
// card_module=manga: it.url, else url_manga(id), else "#").
func (it Item) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return DefaultMangaURL(it.ID)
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

// DefaultMangaURL returns the factory-default url_rule.manga address:
// /manga/{id}.html.
func DefaultMangaURL(id int64) string {
	return "/manga/" + strconv.FormatInt(id, 10) + ".html"
}

// DefaultTypeURL returns the factory-default url_rule.type address:
// /type/{en}.html.
func DefaultTypeURL(en string) string {
	return "/type/" + en + ".html"
}
