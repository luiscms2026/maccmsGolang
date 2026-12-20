// Package share_code renders the kanju theme playlist share-code page
// (theme/kanju/html/playlists/share_code.twig, served at
// GET /playlists/share-code → Playlist/shareCode) as a server-side,
// JavaScript-free first screen.
//
// Faithful to v11: Playlist::shareCode renders playlists/share_code with a
// fixed empty item list (`['items' => []]`). The twig fragment is a bare
// `k-page` shell tagged `data-k-auto-ov="share-code"` (auto-open the share-code
// overlay), the shared playlist toolbar (widget/playlist_toolbar.twig) and a
// `k-plgrid` card grid marked aria-hidden. Unlike mine/explore/detail, this
// page sets `show_topnav = false`, renders no page-bar / <h1>, and emits its
// heading only in the <title> (`片单分享 - site.name`); the grid is
// aria-hidden because the real interaction is the overlay code entry, and each
// card link carries `tabindex="-1"`. The toolbar's `pl_sort` is not supplied by
// the controller, so it always resolves to its `|default('hot')` value: the
// "热门" tab is active, "最新" is not.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html without recursing subdirectories), so
// the internal page API must render through this package directly or the
// shared renderer must learn to dispatch by theme — pending integration
// (待联调). It does not touch any public template, registry, route or shared
// model.
package share_code

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed share_code.html
var templatesFS embed.FS

// tmpl mirrors the future render.Render lookup: ParseFS names the template by
// its base name, so "share_code.html" is the name the internal page API must
// dispatch on once the render embed glob includes
// templates/kanju/html-playlists-share_code-twig/*.html.
var tmpl = template.Must(template.ParseFS(templatesFS, "share_code.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_playlist_share', 'zh-Hans') — the <title>
	// heading of the share-code page ("片单分享").
	DefaultTitle = "片单分享"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// placeholderPoster is the server-rendered poster placeholder. v11 uses
	// `asset('images/placeholder/poster-1.svg')`; the SSR process does not
	// resolve theme asset packs, so it emits the stable static path.
	placeholderPoster = "/static/images/placeholder/poster-1.svg"
)

// ShareCodePage is the typed model for the kanju theme playlist share-code
// first screen. Every field that reaches the browser is escaped contextually
// by html/template.
//
// Field names mirror the wire contract the controller supplies: site.name and
// lang drive the shell, page.canonical/page.alternates are optional SEO links,
// and items is the (always empty, per Playlist::shareCode) card list. The
// toolbar's pl_sort is deliberately absent — the controller never passes it,
// so v11 always renders the "热门" tab active.
type ShareCodePage struct {
	// SiteName is the site name appended after the page title in <title>
	// (v11 `片单分享 - {{ site.name }}`).
	SiteName string `json:"site_name,omitempty"`
	// Title is the page title; v11 sets page_title = T.t('pt_playlist_share',
	// lang) ("片单分享") and hardcodes the same text in block title.
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical), when the upstream
	// page API supplies it.
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Items are the playlist cards (v11 items). Playlist::shareCode passes an
	// empty list, so the grid is empty by default; the loop is still modelled
	// for the internal page API contract.
	Items []PlaylistCard `json:"items,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// PlaylistCard is one playlist card. Faithful to the fields share_code.twig
// reads from each item: id, pic, title, sub and num.
type PlaylistCard struct {
	// ID is the playlist id; the card link is always /playlists/{id}.
	ID int64 `json:"id,omitempty"`
	// Title is the card title (v11 it.title).
	Title string `json:"title,omitempty"`
	// Sub is the card meta prefix (v11 it.sub|default('')).
	Sub string `json:"sub,omitempty"`
	// Num is the film count (v11 it.num|default(0)).
	Num int `json:"num,omitempty"`
	// Pic is the cover image (v11 it.pic|default('')); empty falls back to the
	// placeholder poster.
	Pic string `json:"pic,omitempty"`
}

// TitleOr returns Title, falling back to DefaultTitle (v11 pt_playlist_share
// "片单分享").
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

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p ShareCodePage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// Href returns the card link: "/playlists/{id}" (v11 hardcoded in
// share_code.twig, unlike explore/mine which read it.href/url_play).
func (c PlaylistCard) Href() string {
	return fmt.Sprintf("/playlists/%d", c.ID)
}

// PicOr returns the card cover, falling back to the placeholder poster when
// empty (v11 empty `_pic` resolves to the placeholder `_ph`).
func (c PlaylistCard) PicOr() string {
	if c.Pic != "" {
		return c.Pic
	}
	return placeholderPoster
}

// Render executes the kanju playlist share-code template into w.
func Render(w io.Writer, p ShareCodePage) error {
	return tmpl.Execute(w, p)
}
