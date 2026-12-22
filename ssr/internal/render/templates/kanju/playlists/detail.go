// Playlist detail page (v11 GET /playlists/:id, Playlist::show,
// theme/kanju/html/playlists/detail.twig) rendered as a server-side,
// JavaScript-free first screen. This file lives in the shared `playlists`
// package next to the mine / share_code / explore slices; every symbol here is
// Detail-prefixed to avoid collisions.
//
// Faithful to v11: the first screen is the back bar ("片单详情" + back to
// /playlists), the "missing" empty state (playlist_id empty/"none", or a
// name-less, item-less playlist → "片单不存在或已删除"), and otherwise the
// head (visibility tag + h1 title), the meta line (summary, item count ·
// author · favs · likes) and the item list. The v11 collect/edit/manage/share
// actions and the manage toolbar are progressive enhancement driven by
// data-k-* hooks and are rendered as inert attributes, so the first screen
// stays readable and navigable without JavaScript.
package playlists

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed detail.html
var detailFS embed.FS

var detailTmpl = template.Must(template.ParseFS(detailFS, "detail.html"))

const (
	// detailDefaultTitle is T.t('pl_detail', 'zh-Hans') ("片单详情"), the
	// back-bar title.
	detailDefaultTitle = "片单详情"
	// detailFallbackName is the document-title fallback when the playlist has
	// no name (v11 `_title != '' ? _title : '片单'`).
	detailFallbackName = "片单"
	// detailMissing is the "missing" empty-state copy (v11 detail.twig
	// is_missing branch).
	detailMissing = "片单不存在或已删除"
	// detailPublic / detailPrivate are the visibility tag labels.
	detailPublic  = "公开"
	detailPrivate = "私密"
)

// DetailPage is the typed model for the kanju playlist detail first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type DetailPage struct {
	// SiteName is the site.name used as the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override; empty derives
	// "{name|片单} - {site}".
	Title string `json:"title,omitempty"`
	// Description/Keywords/Robots are the SEO head metas.
	Description string `json:"description,omitempty"`
	Keywords    string `json:"keywords,omitempty"`
	Robots      string `json:"robots,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`

	// PlaylistID is the playlist id as a string (v11 playlist_id); empty or
	// "none" marks the missing state.
	PlaylistID string `json:"playlist_id,omitempty"`
	// PlaylistName is the playlist title (v11 playlist_name).
	PlaylistName string `json:"playlist_name,omitempty"`
	// PlaylistSummary is the playlist description (v11 playlist_summary).
	PlaylistSummary string `json:"playlist_summary,omitempty"`
	// PlaylistVisibility is 1 public / 0 private (v11 playlist_visibility).
	PlaylistVisibility int `json:"playlist_visibility,omitempty"`
	// PlaylistAuthor is the author label (v11 playlist_author, 系统/用户片单).
	PlaylistAuthor string `json:"playlist_author,omitempty"`
	// PlaylistIsOwner / PlaylistIsSaved / PlaylistIsSystem drive the action
	// buttons (v11 playlist_is_owner/playlist_is_saved/playlist_is_system).
	PlaylistIsOwner  bool `json:"playlist_is_owner,omitempty"`
	PlaylistIsSaved  bool `json:"playlist_is_saved,omitempty"`
	PlaylistIsSystem bool `json:"playlist_is_system,omitempty"`
	// PlaylistCount / PlaylistFavs / PlaylistLikes feed the meta line.
	PlaylistCount int `json:"playlist_count,omitempty"`
	PlaylistFavs  int `json:"playlist_favs,omitempty"`
	PlaylistLikes int `json:"playlist_likes,omitempty"`

	// Items are the playlist's vod entries (v11 items: id/title/name/pic/
	// meta/href).
	Items []DetailItem `json:"items,omitempty"`
}

// DetailItem is one vod entry in the playlist detail (v11 items entry).
type DetailItem struct {
	ID    int64  `json:"id,omitempty"`
	Title string `json:"title,omitempty"`
	Name  string `json:"name,omitempty"`
	Pic   string `json:"pic,omitempty"`
	Meta  string `json:"meta,omitempty"`
	Href  string `json:"href,omitempty"`
}

// LangOr returns Lang, falling back to DefaultLang.
func (p DetailPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// NameOr returns the playlist display name, falling back to "片单".
func (p DetailPage) NameOr() string {
	if p.PlaylistName != "" {
		return p.PlaylistName
	}
	return detailFallbackName
}

// DocTitle returns the document <title>: "{name|片单} - {site}".
func (p DetailPage) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := p.NameOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// IsMissing reports the v11 missing state (playlist_id empty/"none", or a
// name-less and item-less playlist).
func (p DetailPage) IsMissing() bool {
	if p.PlaylistID == "" || p.PlaylistID == "none" {
		return true
	}
	return p.PlaylistName == "" && len(p.Items) == 0
}

// VisibilityTag returns the visibility label (公开/私密).
func (p DetailPage) VisibilityTag() string {
	if p.PlaylistVisibility == 1 {
		return detailPublic
	}
	return detailPrivate
}

// CountOr returns the item count, falling back to len(Items).
func (p DetailPage) CountOr() int {
	if p.PlaylistCount > 0 {
		return p.PlaylistCount
	}
	return len(p.Items)
}

// DisplayName returns the item title (v11 it.name/title).
func (it DetailItem) DisplayName() string {
	if it.Title != "" {
		return it.Title
	}
	return it.Name
}

// Poster returns the item poster (v11 it.pic).
func (it DetailItem) Poster() string { return it.Pic }

// CardHref returns the item link (v11 it.href, pre-resolved by the controller
// to /play/{id}/1/1.html).
func (it DetailItem) CardHref() string {
	if it.Href != "" {
		return it.Href
	}
	if it.ID > 0 {
		return "/play/" + strconv.FormatInt(it.ID, 10) + "/1/1.html"
	}
	return "#"
}

// RenderDetail executes the kanju playlist detail template into w.
func RenderDetail(w io.Writer, p DetailPage) error {
	return detailTmpl.Execute(w, p)
}
