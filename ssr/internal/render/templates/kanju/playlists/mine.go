// Mine* (Playlist/mine) — the kanju 片单 "mine" page (GET /playlists).
//
// Faithful to v11 theme/kanju/html/playlists/mine.twig + Playlist::mine
// (plugin/kanjutheme/controller/Playlist.php:20). The controller resolves the
// page user and, for a signed-in member, loads the created / collected /
// midnight playlists through PlaylistService; for a guest it renders only the
// "登录后管理片单" prompt. Every state (logged-in grid, guest prompt, the three
// empty states and the error state) is server-rendered, so the first screen is
// a complete, navigable HTML document without JavaScript.
//
// Progressive enhancement — the kind tabs (movies/midnight), the created/
// collected sub-tabs, the create-playlist and login overlays — survives only as
// data-k-* attributes read by the enhancement scripts; the inline <script> from
// mine.twig is intentionally absent here, so the first screen has no <script>.
//
// Like the sibling share_code.go, this slice is not yet wired into the shared
// render.Render (which drives page.Model against templates/*.html); dispatch by
// theme is pending integration (待联调). The description/canonical/robots meta
// must be supplied by the internal page API through the optional fields.
package playlists

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
)

//go:embed mine.html
var mineFS embed.FS

var mineTmpl = template.Must(template.ParseFS(mineFS, "mine.html"))

const (
	// MineDefaultTitle is the v11 page_title for the mine page — T.t('pt_playlist',
	// lang) / T.t('pl_title', lang), both resolving to "片单" for zh-Hans, the
	// only enabled language (B02).
	MineDefaultTitle = "片单"
	// MineDefaultLimit is the v11 Playlist::LIMIT (20) rendered as the
	// data-k-pl-limit attribute and the quota denominator.
	MineDefaultLimit = 20
)

// MinePage is the typed model for the kanju 片单 mine page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type MinePage struct {
	// SiteName is the brand/site name appended after the title in <title>
	// (v11: "片单 - {{ site.name }}").
	SiteName string `json:"site_name,omitempty"`
	// Title is an explicit document <title> override. When empty, DocumentTitle
	// falls back to "片单 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig site-level
	// description fallback).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// LoggedIn mirrors v11 pl_logged_in: true renders the member panels
	// (created/collected grids + search), false renders the guest prompt.
	LoggedIn bool `json:"logged_in"`
	// Limit mirrors v11 pl_limit (Playlist::LIMIT, default 20) used for the
	// quota badge and data-k-pl-limit.
	Limit int `json:"limit,omitempty"`
	// FavoritesCount mirrors v11 pl_favorites_count — the item_count of the
	// system "我的收藏" playlist.
	FavoritesCount int `json:"favorites_count,omitempty"`
	// FavoritesCover mirrors v11 pl_favorites_cover. When empty, FavCover falls
	// back to the first collected or created cover, exactly like mine.twig.
	FavoritesCover string `json:"favorites_cover,omitempty"`
	// Created mirrors v11 pl_created — the member's own movies playlists.
	Created []MineCard `json:"created,omitempty"`
	// CreatedMidnight mirrors v11 pl_created_midnight — midnight playlists.
	CreatedMidnight []MineCard `json:"created_midnight,omitempty"`
	// Collected mirrors v11 pl_collected — playlists favorited by the member.
	Collected []MineCard `json:"collected,omitempty"`
	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the panels. v11 has no in-band
	// error state for this page (the controller always renders); this slice
	// renders the failure in-band so the first screen stays readable.
	Error string `json:"error,omitempty"`
}

// MineCard is one playlist card (v11 Playlist::dtoToCard: id, title, sub, num,
// pic/poster). It mirrors only the fields the twig reads. Sub is kept for wire
// fidelity even though mine.twig only renders it for the collected cards.
type MineCard struct {
	// ID is the playlist id used for the card link (v11 /playlists/{id}).
	ID int64 `json:"id,omitempty"`
	// Pic is the playlist cover image (v11 it.pic); empty falls back to the
	// placeholder poster.
	Pic string `json:"pic,omitempty"`
	// Title is the playlist display name (v11 it.title).
	Title string `json:"title"`
	// Sub is the visibility label (v11 "公开"/"私密" or "我收藏的"). mine.twig
	// does not render sub on created cards; only the collected meta line renders
	// the fixed "我收藏的" prefix.
	Sub string `json:"sub,omitempty"`
	// Num is the playlist item count rendered in the meta suffix (v11 it.num,
	// default 0).
	Num int `json:"num,omitempty"`
}

// RenderMine executes the kanju playlist mine template into w.
func RenderMine(w io.Writer, p MinePage) error {
	return mineTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to MineDefaultTitle ("片单").
func (p MinePage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return MineDefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p MinePage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// DocumentTitle returns the <title> text: an explicit Title wins verbatim;
// otherwise the v11 block title "片单 - {site.name}" (or the bare "片单" when
// SiteName is empty).
func (p MinePage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	t := MineDefaultTitle
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// LimitOr returns Limit, falling back to MineDefaultLimit (20).
func (p MinePage) LimitOr() int {
	if p.Limit > 0 {
		return p.Limit
	}
	return MineDefaultLimit
}

// HasError reports whether the page must render the error state.
func (p MinePage) HasError() bool { return p.Error != "" }

// FavCover returns the system "我的收藏" card cover exactly like mine.twig:
// FavoritesCover wins; otherwise the first collected cover; otherwise the first
// created cover; otherwise empty (rendering the decorative empty cover).
func (p MinePage) FavCover() string {
	if p.FavoritesCover != "" {
		return p.FavoritesCover
	}
	if len(p.Collected) > 0 && p.Collected[0].Pic != "" {
		return p.Collected[0].Pic
	}
	if len(p.Created) > 0 && p.Created[0].Pic != "" {
		return p.Created[0].Pic
	}
	return ""
}

// Quota returns the "created|length/limit" badge (v11 pl_quota).
func (p MinePage) Quota() string {
	return fmt.Sprintf("%d/%d", len(p.Created), p.LimitOr())
}

// Href returns the card target: the fixed v11 /playlists/{id} address.
func (it MineCard) Href() string {
	return "/playlists/" + strconv.FormatInt(it.ID, 10)
}

// Poster returns the card cover image, falling back to the placeholder poster
// (v11: pic, else the placeholder poster).
func (it MineCard) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return PlaceholderPoster
}

// Meta returns the created/midnight card meta line exactly as v11 renders it:
// "{{num}} 部影片" (pl_unit_films, no sub).
func (it MineCard) Meta() string {
	return fmt.Sprintf("%d 部影片", it.Num)
}

// SavedMeta returns the collected card meta line: "我收藏的 · {{num}} 部影片"
// (v11 pl_saved + pl_unit_films).
func (it MineCard) SavedMeta() string {
	return fmt.Sprintf("我收藏的 · %d 部影片", it.Num)
}
