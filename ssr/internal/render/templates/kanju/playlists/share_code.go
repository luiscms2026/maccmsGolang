// Package playlists renders the kanju theme 片单 (playlist) pages as
// server-side, JavaScript-free first screens. The package directory is shared
// by the four v11 playlist pages (theme/kanju/html/playlists/{explore,
// share_code, mine, detail}.twig); this file owns only the share-code page
// (Playlist/shareCode, GET /playlists/share-code). The other pages are
// separate feature slices implemented in sibling files of the same package, so
// every symbol here is prefixed with the page name (ShareCode*) to avoid
// collisions with them.
//
// Faithful to v11 (theme/kanju/html/playlists/share_code.twig +
// widget/playlist_toolbar.twig): the controller (Playlist::shareCode) renders
// the page with an empty items list and relies on the client overlay
// (data-k-auto-ov="share-code") to enter a friend's share code and open the
// matched playlist via GET /api/plugins/kanjutheme/playlists/by-code/{code}.
// The first screen — the playlist toolbar (sort tabs, the "输入分享码" button
// and the /search form), the card grid (or the empty/error state) — is fully
// server-rendered. The share-code overlay and the sort-tab switching are
// progressive enhancement and are intentionally absent here; their hooks
// survive only as data-k-* attributes that the enhancement scripts read, not
// as executable code, so the first screen stays readable and navigable without
// JavaScript (the /search form is a real server-side form).
//
// This slice is not yet wired into the shared render package (render.Render
// drives the minimal page.Model against templates/*.html); that
// dispatch-by-theme wiring is pending integration (待联调). Card links and the
// poster placeholder use the v11 factory-default shapes; a custom url_rule or
// theme-pack asset base must instead be supplied by the internal page API
// through the optional Href/Pic fields.
package playlists

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
)

//go:embed share_code.html
var shareCodeFS embed.FS

var shareCodeTmpl = template.Must(template.ParseFS(shareCodeFS, "share_code.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is the v11 page title — the block title uses the literal
	// "片单分享" while page_title uses T.t('pt_playlist_share', lang); both
	// resolve to "片单分享" for zh-Hans, the only enabled language (B02).
	DefaultTitle = "片单分享"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the server-rendered empty-state placeholder. The v11
	// share_code grid is a decorative backdrop (aria-hidden) with no in-band
	// empty text; this slice renders one so the no-JS first screen is readable.
	DefaultEmptyText = "暂无片单"
	// PlaceholderPoster is the built-in kanju placeholder poster asset path
	// (v11 asset('images/placeholder/poster-1.svg')). The real asset URL is
	// theme-pack dependent and is resolved by the internal page API (待联调).
	PlaceholderPoster = "/theme/kanju/images/placeholder/poster-1.svg"
)

// ShareCodePage is the typed model for the kanju 片单分享码 (playlist share
// code) page first screen. Every field that reaches the browser is escaped
// contextually by html/template.
type ShareCodePage struct {
	// SiteName is the brand/site name appended after the title in <title>
	// (v11: "片单分享 - {{ site.name }}").
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty,
	// DocumentTitle falls back to "片单分享 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Sort is the playlist sort tab (v11 pl_sort); only "new" is a valid
	// alternative, anything else resolves to "hot".
	Sort string `json:"sort,omitempty"`
	// Items are the playlist cards (v11 items). The share-code page renders
	// them behind the auto-opened overlay as a decorative backdrop.
	Items []ShareCodeItem `json:"items,omitempty"`
	// EmptyText overrides the empty-state placeholder (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`
	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the grid or the empty state.
	// v11 has no in-band error state for this page (the controller always
	// renders); this slice renders the failure in-band so the first screen
	// stays readable.
	Error string `json:"error,omitempty"`
}

// ShareCodeItem is one playlist card in the grid (v11 share_code.twig items
// entries). It mirrors only the fields the twig reads: pic, id, title, sub and
// num.
type ShareCodeItem struct {
	// ID is the playlist id used for the card link (v11 /playlists/{id}).
	ID int64 `json:"id,omitempty"`
	// Pic is the playlist cover image (v11 it.pic); empty falls back to the
	// placeholder poster.
	Pic string `json:"pic,omitempty"`
	// Title is the playlist display name (v11 it.title).
	Title string `json:"title"`
	// Sub is the playlist subtitle rendered before the "· N 部影片" suffix
	// (v11 it.sub, default '').
	Sub string `json:"sub,omitempty"`
	// Num is the playlist item count rendered in the meta suffix (v11 it.num,
	// default 0).
	Num int `json:"num,omitempty"`
}

// Render executes the kanju playlist share-code template into w.
func RenderShareCode(w io.Writer, p ShareCodePage) error {
	return shareCodeTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle ("片单分享").
func (p ShareCodePage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p ShareCodePage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// SortOr returns the normalized playlist sort, "hot" unless Sort is exactly
// "new" (v11: pl_sort|default('hot'); any value other than 'new' is 'hot').
func (p ShareCodePage) SortOr() string {
	if p.Sort == "new" {
		return "new"
	}
	return "hot"
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p ShareCodePage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// HasError reports whether the page must render the error state.
func (p ShareCodePage) HasError() bool { return p.Error != "" }

// DocumentTitle returns the <title> text: an explicit Title wins verbatim;
// otherwise the v11 block title "片单分享 - {site.name}" (or the bare
// "片单分享" when SiteName is empty).
func (p ShareCodePage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := DefaultTitle
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Href returns the card target: the fixed v11 /playlists/{id} address.
func (it ShareCodeItem) Href() string {
	return "/playlists/" + strconv.FormatInt(it.ID, 10)
}

// Poster returns the card cover image, falling back to the placeholder poster
// (v11: pic, else the placeholder poster).
func (it ShareCodeItem) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return PlaceholderPoster
}

// Meta returns the card meta line exactly as v11 renders it:
// "{{sub}} · {{num}} 部影片" with the "部影片" unit hardcoded (the twig does
// not use the pl_unit_films i18n key for this page).
func (it ShareCodeItem) Meta() string {
	return fmt.Sprintf("%s · %d 部影片", it.Sub, it.Num)
}
