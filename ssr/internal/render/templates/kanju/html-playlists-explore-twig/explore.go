// Package playlistsexplore renders the kanju theme 片单广场 (playlist explore
// page, GET /playlists/explore, v11 Playlist::explore,
// theme/kanju/html/playlists/explore.twig) as a server-side, JavaScript-free
// first screen.
//
// Faithful to v11 (theme/kanju/html/playlists/explore.twig +
// widget/playlist_toolbar.twig + widget/i18n.twig + widget/icon.twig): the
// page renders the playlist toolbar (热门/最新 sort tabs, the share-code
// entry and the playlist search form) and the two sort panels (热门片单 /
// 最新片单), each a grid of k-plcard cards with the cover, the item-count
// badge (only when num > 0) and the title/sub meta line, plus the two
// server-side empty states ("暂无热门片单，请先采集影片并建好分类。" and
// "暂无最新片单。"). The document title, both sort panels, the card grid and
// both empty states are all server-rendered and readable without JavaScript;
// the active sort panel is chosen server-side from pl_sort (anything other
// than "new" is "hot", exactly as the v11 controller normalizes it). The
// theme's interactive behaviours — the client-side sort-tab toggle and its
// URL sync, the share-code overlay, the rail/tab-bar shell and the htmx
// fragment swaps — are progressive enhancement and are intentionally absent
// here; they are reproduced as inert, data-attribute annotated markup
// (data-k-pl-explore, data-k-pl-sort-init, data-k-pl-sort, data-k-pl-sort-panel
// and data-k-open) so the content stays readable and the JS contract survives
// when the interactive app boots.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly — that
// wiring is pending integration (待联调). It does not touch any public
// template, registry, route, menu or shared model.
//
// The model mirrors the wire contract the v11 Playlist::explore controller
// supplies to playlists/explore.twig: site.name, lang, page.canonical,
// page.alternates, pl_sort, items_hot and items_new. The controller's items
// (the sort-dependent list) and pl_data_note fields are not consumed by the
// template (items is only a backward-compatibility fallback for items_hot that
// the controller never relies on, and pl_data_note is a debug marker), so they
// are not modelled. Each card mirrors dtoToCard: id (string), title, sub
// (always "热门"/"最新" from the controller), num (item_count) and pic
// (cover); the redundant poster alias (== cover) is not consumed by the
// template and is not modelled. The i18n labels (pl_explore, pl_sub_hot,
// pl_sub_new, pl_unit_films, sort_hot, sort_new, pl_enter_code, pl_search,
// pl_search_ph) are rendered with their v11 zh-Hans defaults as literals; the
// internal page API must localize them for non-zh-Hans languages before
// returning this model (待联调).
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; card titles and covers are text/attribute
// escaped, and unsafe URL schemes in pic are neutralized by html/template's
// contextual URL filtering (javascript: becomes #ZgotmplZ).
package playlistsexplore

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed explore.html
var exploreFS embed.FS

// tmpl mirrors the future render.Render lookup: ParseFS names the template by
// the file's base name, so "explore.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/html-playlists-explore-twig/*.html.
var tmpl = template.Must(template.ParseFS(exploreFS, "explore.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultTitle is T.t('pl_explore', 'zh-Hans') — the <title> base of the
	// playlist explore page ("片单广场").
	DefaultTitle = "片单广场"
	// DefaultSort is the v11 explore sort fallback (anything other than "new"
	// normalizes to "hot").
	DefaultSort = "hot"
	// DefaultSubHot is T.t('pl_sub_hot', 'zh-Hans') ("热门"), the card sub-line
	// fallback for the hot panel.
	DefaultSubHot = "热门"
	// DefaultSubNew is T.t('pl_sub_new', 'zh-Hans') ("最新"), the card sub-line
	// fallback for the new panel.
	DefaultSubNew = "最新"
	// DefaultFilmUnit is T.t('pl_unit_films', 'zh-Hans') ("部影片"), the unit
	// suffix of the item-count badge and meta line.
	DefaultFilmUnit = "部影片"
	// PlaceholderPoster is the built-in kanju placeholder poster asset used when
	// a card has no cover (v11 asset('images/placeholder/poster-1.svg') =
	// /theme/kanju/asset/images/placeholder/poster-1.svg).
	PlaceholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	// SearchAction is the fixed literal form action of the playlist toolbar
	// search box (v11 action="/search").
	SearchAction = "/search"
)

// ExplorePage is the typed model for the kanju theme playlist explore first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// Field names mirror the wire contract the v11 Playlist::explore controller
// supplies to playlists/explore.twig.
type ExplorePage struct {
	// SiteName is the site.name used as the <title> suffix (v11
	// "{{T.t('pl_explore', lang)}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Sort is the active sort (v11 pl_sort); the controller normalizes it to
	// "hot" or "new" before rendering. SortOr re-applies that normalization.
	Sort string `json:"pl_sort,omitempty"`

	// ItemsHot are the hot-sort cards (v11 items_hot).
	ItemsHot []PlaylistCard `json:"items_hot,omitempty"`
	// ItemsNew are the new-sort cards (v11 items_new).
	ItemsNew []PlaylistCard `json:"items_new,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// PlaylistCard is one resolved playlist card (v11 Playlist::explore dtoToCard
// shape: id, title, sub, num, pic). The href is always the fixed
// /playlists/{id} address the template renders.
type PlaylistCard struct {
	// ID is the playlist id as a string (v11 dtoToCard casts id to string).
	ID string `json:"id,omitempty"`
	// Title is the playlist title (the card title text and img alt).
	Title string `json:"title,omitempty"`
	// Sub is the card sub-line label; the controller always sets "热门" or
	// "最新". When empty the template falls back to the panel default.
	Sub string `json:"sub,omitempty"`
	// Num is the item count (v11 item_count); the badge renders only when > 0.
	Num int `json:"num,omitempty"`
	// Pic is the cover image (v11 cover); empty renders the placeholder.
	Pic string `json:"pic,omitempty"`
}

// Render executes the kanju playlist explore template into w.
func Render(w io.Writer, p ExplorePage) error {
	return tmpl.Execute(w, p)
}

// LangOr returns Lang, falling back to DefaultLang.
func (p ExplorePage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocumentTitle returns the <title> text: "{{T.t('pl_explore', lang)}} -
// {{site.name}}" (v11 block title). When SiteName is empty only the title is
// returned.
func (p ExplorePage) DocumentTitle() string {
	if p.SiteName != "" {
		return DefaultTitle + " - " + p.SiteName
	}
	return DefaultTitle
}

// SortOr returns the normalized active sort: "hot" unless Sort is exactly
// "new" (v11 `{% if pl_sort != 'new' %}{% set pl_sort = 'hot' %}{% endif %}`).
func (p ExplorePage) SortOr() string {
	if p.Sort == "new" {
		return "new"
	}
	return DefaultSort
}

// IsSortHot reports whether the active sort is "hot".
func (p ExplorePage) IsSortHot() bool { return p.SortOr() != "new" }

// IsSortNew reports whether the active sort is "new".
func (p ExplorePage) IsSortNew() bool { return p.SortOr() == "new" }

// SubHotOr returns the hot-panel card sub fallback (v11 T.t('pl_sub_hot')).
func (p ExplorePage) SubHotOr() string { return DefaultSubHot }

// SubNewOr returns the new-panel card sub fallback (v11 T.t('pl_sub_new')).
func (p ExplorePage) SubNewOr() string { return DefaultSubNew }

// HasHotItems reports whether the hot panel has any cards (v11
// `items_hot|length == 0`).
func (p ExplorePage) HasHotItems() bool { return len(p.ItemsHot) > 0 }

// HasNewItems reports whether the new panel has any cards (v11
// `items_new|length == 0`).
func (p ExplorePage) HasNewItems() bool { return len(p.ItemsNew) > 0 }

// CardHref returns the card target: the fixed literal /playlists/{id} address
// (v11 `href="/playlists/{{ it.id }}"`).
func (c PlaylistCard) CardHref() string {
	return "/playlists/" + c.ID
}

// HasBadge reports whether the item-count badge renders (v11 `_n > 0`).
func (c PlaylistCard) HasBadge() bool { return c.Num > 0 }

// BadgeText returns the item-count badge text: "{{n}} {{T.t('pl_unit_films')}}"
// (v11 `{{ _n }} {{ T.t('pl_unit_films', lang) }}`), e.g. "3 部影片".
func (c PlaylistCard) BadgeText() string {
	return strconv.Itoa(c.Num) + " " + DefaultFilmUnit
}

// Meta returns the card meta line: "{{sub}} · {{n}} {{T.t('pl_unit_films')}}"
// (v11 `{{ it.sub|default(...) }} · {{ _n }} {{ T.t('pl_unit_films', lang) }}`).
// The fallback is the panel's sub default ("热门"/"最新") applied when Sub is
// empty.
func (c PlaylistCard) Meta(fallback string) string {
	sub := c.Sub
	if sub == "" {
		sub = fallback
	}
	return sub + " · " + strconv.Itoa(c.Num) + " " + DefaultFilmUnit
}
