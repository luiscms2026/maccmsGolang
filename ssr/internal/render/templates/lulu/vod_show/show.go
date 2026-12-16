// Package vodshow renders the lulu theme "全部影片" (vod show) list page as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/lulu/html/vod/show.twig, which extends
// _generic/list.twig and renders each entry through widget/content_card.twig
// and the pager through widget/browse_pager.twig): the document title and SEO
// metadata, the page title bar, the category/year filter chips, the poster-card
// grid and the pager are all server-rendered. The theme's infinite-scroll
// (data-k-infinite), chip-filter (data-k-filter) and pager-jump hooks are
// progressive enhancement and are intentionally absent here so the first
// screen stays readable without JavaScript.
//
// This package is a self-contained feature slice: it owns the typed show page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme and page — that wiring is pending integration (待联调).
//
// v11 route: GET /vod/show and /:lang/vod/show -> ModuleShow/vod (app/web/
// route/route.php:66-67); channel_base is therefore "/vod/show".
package vodshow

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
	"time"
)

//go:embed show.html
var showFS embed.FS

var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// PlaceholderPoster is the placeholder poster asset rendered when a card has no
// usable poster image (v11 content_card.twig asset('images/placeholder/
// poster-1.svg') resolved against the built-in lulu pack).
const PlaceholderPoster = "/theme/lulu/asset/images/placeholder/poster-1.svg"

// maxFilterChildren is v11 _generic/list.twig `children|slice(0, 16)`.
const maxFilterChildren = 16

// ShowPage is the typed model for the lulu theme "全部影片" (vod show) list
// page first screen. Every field that reaches the browser is escaped
// contextually by html/template.
type ShowPage struct {
	// SiteName is the brand/site name used as the document-title fallback
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty it falls back to
	// PageTitle + " - " + SiteName (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// PageTitle is the page title-bar and <h1> text (v11 page_title =
	// T.t('show_vod', lang) = "全部影片").
	PageTitle string `json:"page_title,omitempty"`
	// ChannelBase is the base href for the filter chips (v11 channel_base,
	// the ModuleShow cachePath "/vod/show").
	ChannelBase string `json:"channel_base,omitempty"`

	// Children are the category filter chips (v11 children; the template
	// renders at most the first 16, matching `children|slice(0, 16)`).
	Children []FilterChip `json:"children,omitempty"`
	// Years are the year filter chips, newest first. When empty the template
	// generates the v11 default `_years` list (current year down to
	// currentYear-9).
	Years []int `json:"years,omitempty"`
	// SeriesTypeIDs are the type ids whose cards link to /series/:id instead
	// of the play page (v11 lulu_series_type_ids from
	// LuluThemeConfig.seriesPlayTypeIds()).
	SeriesTypeIDs []int `json:"series_type_ids,omitempty"`

	// Items are the poster cards in the grid (v11 items).
	Items []Card `json:"items,omitempty"`
	// Pagination drives the server-rendered pager (v11 pagination).
	Pagination Pagination `json:"pagination,omitempty"`
	// EmptyText is the empty-state text; empty defaults to "暂无内容".
	EmptyText string `json:"empty_text,omitempty"`
}

// FilterChip is one category filter chip (v11 children entry: id + name).
type FilterChip struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Card is one poster card in the grid. Its fields mirror the v11 `it` context
// consumed by widget/content_card.twig (id/type_id/name/name_fallback/url/
// pic/pic_thumb/remarks/sub/blurb/year/area).
type Card struct {
	// ID is the content id (v11 it.id), used for the link fallback.
	ID int `json:"id,omitempty"`
	// TypeID is the content type id (v11 it.type_id), used to detect series.
	TypeID int `json:"type_id,omitempty"`
	// Name is the card title (v11 it.name, fallback it.name_fallback).
	Name string `json:"name"`
	// NameFallback is the translated fallback title (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// URL is the explicit card link (v11 it.url); empty triggers the fallback.
	URL string `json:"url,omitempty"`
	// Pic is the poster image URL (v11 it.pic, fallback it.pic_thumb).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the poster thumbnail fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner badge (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the secondary line (v11 it.sub, fallback it.blurb, then
	// "year · area").
	Sub string `json:"sub,omitempty"`
	// Blurb is the secondary line fallback (v11 it.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Year is the release year (v11 it.year), used for the meta fallback.
	Year int `json:"year,omitempty"`
	// Area is the region (v11 it.area), used for the meta fallback.
	Area string `json:"area,omitempty"`
}

// Pagination is the server-rendered pager state (v11 pagination).
type Pagination struct {
	Page       int    `json:"page"`
	TotalPages int    `json:"total_pages"`
	Prev       string `json:"prev,omitempty"`
	Next       string `json:"next,omitempty"`
}

// ChannelBaseOr returns the filter-chip base href, defaulting to "/vod/show"
// (v11 ModuleShow cachePath).
func (p ShowPage) ChannelBaseOr() string {
	if p.ChannelBase != "" {
		return p.ChannelBase
	}
	return "/vod/show"
}

// DocumentTitle returns the document <title>: Title when set, otherwise
// PageTitle + " - " + SiteName (v11 list.twig title block), falling back to
// SiteName alone.
func (p ShowPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.PageTitle != "" {
		if p.SiteName != "" {
			return p.PageTitle + " - " + p.SiteName
		}
		return p.PageTitle
	}
	return p.SiteName
}

// FilterChildren returns at most the first 16 category chips, mirroring
// v11 _generic/list.twig `children|slice(0, 16)`.
func (p ShowPage) FilterChildren() []FilterChip {
	if len(p.Children) <= maxFilterChildren {
		return p.Children
	}
	return p.Children[:maxFilterChildren]
}

// YearFilter returns the year chips to render: Years when provided, otherwise
// the default v11 `_years` list (current year down to currentYear-9).
func (p ShowPage) YearFilter() []int {
	if len(p.Years) > 0 {
		return p.Years
	}
	return YearsFrom(time.Now().Year())
}

// YearsFrom returns the ten year filter values from year down to year-9,
// mirroring v11 _generic/list.twig `range("now"|date("Y"),
// "now"|date("Y") - 9)` for the vod list.
func YearsFrom(year int) []int {
	out := make([]int, 0, 10)
	for y := year; y >= year-9; y-- {
		out = append(out, y)
	}
	return out
}

// CardHref resolves the card link following v11 content_card.twig: the
// explicit URL when set, otherwise /series/{id} when the item's type is a
// series type, otherwise /play/{id}/1/1.html (url_play(id,1,1) under the
// default url_rule), otherwise "#".
func (p ShowPage) CardHref(c Card) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		if p.isSeriesType(c.TypeID) {
			return fmt.Sprintf("/series/%d", c.ID)
		}
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

func (p ShowPage) isSeriesType(typeID int) bool {
	if typeID == 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == typeID {
			return true
		}
	}
	return false
}

// PosterPlaceholder returns the placeholder poster asset URL rendered when a
// card has no usable poster (v11 content_card.twig placeholder image).
func (ShowPage) PosterPlaceholder() string {
	return PlaceholderPoster
}

// Title returns the resolved card title: Name, else NameFallback.
func (c Card) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.NameFallback
}

// Meta returns the resolved secondary line (v11 content_card.twig _sub):
// Sub, else Blurb; when empty or equal to the title it falls back to
// "year · area", "year" or "area".
func (c Card) Meta() string {
	sub := c.Sub
	if sub == "" {
		sub = c.Blurb
	}
	name := c.Title()
	if sub != "" && sub != name {
		return sub
	}
	switch {
	case c.Year != 0 && c.Area != "":
		return fmt.Sprintf("%d · %s", c.Year, c.Area)
	case c.Year != 0:
		return strconv.Itoa(c.Year)
	case c.Area != "":
		return c.Area
	}
	return ""
}

// Poster returns the resolved poster image URL: Pic, else PicThumb; empty (or
// a "no picture" placeholder marker) resolves to "", which renders the
// placeholder poster instead.
func (c Card) Poster() string {
	pic := c.Pic
	if pic == "" {
		pic = c.PicThumb
	}
	pic = strings.TrimSpace(pic)
	if isNoPic(pic) {
		return ""
	}
	return pic
}

// isNoPic mirrors v11 content_card.twig `_is_nopic`: an empty picture, a
// "[db:..." marker, or a file named nopic/no_pic (optionally suffixed) is
// treated as "no picture" and renders the placeholder.
func isNoPic(pic string) bool {
	if pic == "" {
		return true
	}
	lower := strings.ToLower(pic)
	if strings.Contains(lower, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lower, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base == "nopic" || base == "no_pic" ||
		strings.HasPrefix(base, "nopic.") || strings.HasPrefix(base, "no_pic.")
}

// HasPager reports whether the pager should render (v11 browse_pager renders
// only when total_pages > 1).
func (p Pagination) HasPager() bool {
	return p.TotalPages > 1
}

// Render executes the lulu vod-show template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}
