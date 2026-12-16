// Package vodindex renders the lulu (噜噜视频) theme vod browse page
// (v11 theme/lulu/html/vod/index.twig) as a server-side, JavaScript-free
// first screen.
//
// It is a self-contained feature slice: it owns the typed browse-page model,
// the embedded html/template and the render entrypoint. It is not yet wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly or the shared renderer must learn to dispatch by theme —
// that wiring is pending integration (待联调).
//
// Faithful to v11 vod/index.twig (+ widget/content_card.twig +
// widget/cover_ratio.twig + widget/icon.twig + widget/bottom_tabbar.twig +
// layout/base.twig document-shell essentials): the first screen (back bar,
// page title, channel navigation, filter chips, year chips, the
// server-rendered card grid and the bottom tabbar) is fully server-rendered.
// The v11 infinite-scroll data-k-* hints are inert HTML metadata; the actual
// pagination fetch (lulu-pager.js / htmx) and the per-image onerror fallback
// are progressive enhancement and are intentionally absent here so the first
// screen stays readable without JavaScript.
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise the
// href is derived from id + type_id (a series-type vod links to /series/:id,
// any other vod links to url_play(id,1,1), i.e. the default url_rule
// /play/{id}/1/1.html), and only a card with neither URL nor id falls back to
// "#". Because this slice cannot reach the server-side url_rule engine, the
// fallback uses the v11 factory-default play rule; when a site overrides
// url_rule the internal page API must pre-resolve Card.URL (the fallback only
// applies when URL is empty).
package vodindex

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
	"time"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// maxChannels mirrors v11's children|slice(0, 16) cap on the channel nav and
// the filter chips.
const maxChannels = 16

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset. The content_card.twig
// no-pic placeholder images live under this prefix; the page API should emit
// the same server-resolved path, this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// Defaults mirroring v11 (zh-Hans) constants.
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "视频"   // v11 i18n pt_vod
	defaultBase      = "/vod" // v11 channel_base
	defaultEmptyText = "暂无内容"
	defaultPerPage   = 20
	defaultPageNum   = 1
)

// Page is the typed model for the lulu theme vod browse page first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 block title).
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
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the in-page heading (k-page__bar-title and <h1>); empty
	// defaults to "视频" (v11 i18n pt_vod, zh-Hans).
	PageTitle string `json:"page_title,omitempty"`

	// Base is the channel base URL used for the ?tid= and ?year= filter links;
	// empty defaults to "/vod" (v11 channel_base).
	Base string `json:"base,omitempty"`

	// Channels are the vod type children; only the first 16 are rendered
	// (v11 children|slice(0, 16)).
	Channels []Channel `json:"channels,omitempty"`

	// Years are the year filter values rendered in the year chips. When empty,
	// Render falls back to the current year down to current-9 (v11
	// range("now"|date("Y"), "now"|date("Y") - 9)).
	Years []int `json:"years,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose cards link to /series/:id instead of /play/:id/1/1.
	// The internal page API resolves this from LuluThemeConfig; empty means no
	// type is treated as a series type.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// TypeCovers mirrors v11 mac_type_cover(type_id) -> {w,h}, the cover ratio
	// used by widget/cover_ratio.twig to size the poster. Entries with w<=0 or
	// h<=0 are ignored.
	TypeCovers []TypeCover `json:"type_covers,omitempty"`

	// Items are the vod content cards rendered in the grid.
	Items []Card `json:"items,omitempty"`

	// Page is the current page number (default 1); TotalPages > 1 enables the
	// v11 infinite-scroll metadata and load-more hint; PerPage defaults to 20.
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
	PerPage    int `json:"per_page,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// LiveEnabled controls the 直播 entry in the bottom tabbar (issue #2322,
	// shared with the lulu home shell). A nil pointer means "not configured"
	// and, matching the Twig guard "lulu_live_enabled is not defined or
	// lulu_live_enabled", the entry is shown.
	LiveEnabled *bool `json:"live_enabled,omitempty"`
}

// Channel is one vod type child link. Href is the pre-resolved type URL
// (v11 url_type({en})); when empty the link falls back to Base?tid=ID.
type Channel struct {
	Name string `json:"name"`
	Href string `json:"href,omitempty"`
	ID   int64  `json:"id,omitempty"`
}

// Card is one vod content card (v11 widget/content_card.twig).
//
// URL is the resolved play/series/detail link and always wins; when empty the
// link is derived from ID + TypeID (see Page.CardHref). Pic is the poster image
// and PicThumb is its fallback (v11 pic/pic_thumb); an empty or "no pic" value
// renders the placeholder image. Badge is the corner remark (remarks). Sub is
// the sub line and Blurb its fallback (v11 sub/blurb); when empty or equal to
// the title, SubText derives it from Year and Area (year · area). CardModule
// selects the placeholder asset (vod default, art, manga); the browse page is
// always vod.
type Card struct {
	Title        string `json:"title,omitempty"`
	NameFallback string `json:"name_fallback,omitempty"`
	URL          string `json:"url,omitempty"`
	ID           int64  `json:"id,omitempty"`
	TypeID       int64  `json:"type_id,omitempty"`
	TypeID1      int64  `json:"type_id_1,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	Badge        string `json:"badge,omitempty"`
	Sub          string `json:"sub,omitempty"`
	Blurb        string `json:"blurb,omitempty"`
	Year         int    `json:"year,omitempty"`
	Area         string `json:"area,omitempty"`
	CardModule   string `json:"card_module,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeCover is one cover ratio row (v11 mac_type_cover result).
type TypeCover struct {
	TypeID int64 `json:"type_id"`
	W      int   `json:"w"`
	H      int   `json:"h"`
}

// DocTitle builds the document <title> (v11 "{page_title} - {site_name}").
// An explicit Title wins; otherwise the page title is joined with SiteName.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitle
	if pt == "" {
		pt = defaultPageTitle
	}
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// Infinite reports whether the v11 infinite-scroll hint is enabled
// (total_pages > 1).
func (p Page) Infinite() bool {
	return p.TotalPages > 1
}

// LiveShown reports whether the 直播 tabbar entry must be rendered. A nil
// LiveEnabled means "not configured" and defaults to shown, matching the v11
// live_enabled default of true.
func (p Page) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

// CardName returns the card display name (v11 _name = name|name_fallback).
func (p Page) CardName(c Card) string {
	if c.Title != "" {
		return c.Title
	}
	return c.NameFallback
}

// CardPic returns the poster image (v11 _pic = pic|pic_thumb).
func (p Page) CardPic(c Card) string {
	if c.Pic != "" {
		return c.Pic
	}
	return c.PicThumb
}

// CardPlaceholder returns the no-pic placeholder asset path (v11 _ph), selected
// by card_module: manga -> manga-cover.svg, art -> novel-cover.svg, otherwise
// poster-1.svg.
func (p Page) CardPlaceholder(c Card) string {
	name := "images/placeholder/poster-1.svg"
	switch c.CardModule {
	case "manga":
		name = "images/placeholder/manga-cover.svg"
	case "art":
		name = "images/placeholder/novel-cover.svg"
	}
	return defaultAssetBase + "/" + name
}

// CardPicSrc returns the <img> src: the resolved poster, or the placeholder
// when the poster is empty or a "no pic" sentinel (v11 _is_nopic). v11 always
// renders an <img> for a card, so this never returns an empty string.
func (p Page) CardPicSrc(c Card) string {
	pic := p.CardPic(c)
	if isNoPic(pic) {
		return p.CardPlaceholder(c)
	}
	return pic
}

// CardSub returns the card sub line (v11 _sub): Sub (or Blurb) when it is
// present and distinct from the name, otherwise the year · area combination.
func (p Page) CardSub(c Card) string {
	s := c.Sub
	if s == "" {
		s = c.Blurb
	}
	if s == "" || s == p.CardName(c) {
		switch {
		case c.Year != 0 && c.Area != "":
			s = strconv.Itoa(c.Year) + " · " + c.Area
		case c.Year != 0:
			s = strconv.Itoa(c.Year)
		case c.Area != "":
			s = c.Area
		default:
			s = ""
		}
	}
	return s
}

// CardHref returns the card link (v11 content_card.twig): a resolved URL wins;
// otherwise a vod with an id links to /series/:id when its type is a series
// type, else to url_play(id,1,1) (the default url_rule /play/{id}/1/1.html);
// only a card with neither URL nor id falls back to "#".
func (p Page) CardHref(c Card) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		if p.hasSeriesType(c.TypeID) {
			return fmt.Sprintf("/series/%d", c.ID)
		}
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// PosterStyle returns the cover_ratio.style_attr value for a card (v11
// widget/cover_ratio.twig): "aspect-ratio: w / h; --k-cover-ratio: w / h;
// height: auto;" when the card's type has a configured cover ratio, else "".
// TypeID is consulted first, then TypeID1 (v11 _type_id order).
//
// The value is composed solely from the integer cover dimensions (never from
// user or template input), so it is returned as template.CSS to emit the
// style attribute verbatim rather than run it through html/template's CSS
// context filter (which rejects CSS custom properties like --k-cover-ratio).
func (p Page) PosterStyle(c Card) template.CSS {
	for _, tid := range []int64{c.TypeID, c.TypeID1} {
		if tid <= 0 {
			continue
		}
		for _, tc := range p.TypeCovers {
			if tc.TypeID == tid && tc.W > 0 && tc.H > 0 {
				return template.CSS(fmt.Sprintf("aspect-ratio: %d / %d; --k-cover-ratio: %d / %d; height: auto;", tc.W, tc.H, tc.W, tc.H))
			}
		}
	}
	return ""
}

func (p Page) hasSeriesType(tid int64) bool {
	if tid <= 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == tid {
			return true
		}
	}
	return false
}

// isNoPic reports whether pic is empty or a "no pic" sentinel (v11 _is_nopic):
// empty, containing "[db:", or a filename of nopic / no_pic (optionally with a
// dot extension).
func isNoPic(pic string) bool {
	trim := strings.TrimSpace(pic)
	lc := strings.ToLower(trim)
	if trim == "" || strings.Contains(lc, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lc, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name == "nopic" || name == "no_pic" ||
		strings.HasPrefix(name, "nopic.") || strings.HasPrefix(name, "no_pic.")
}

// defaultYears returns the current year down to current-9 (inclusive), the
// v11 range("now"|date("Y"), "now"|date("Y") - 9).
func defaultYears(current int) []int {
	years := make([]int, 0, 10)
	for y := current; y >= current-9; y-- {
		years = append(years, y)
	}
	return years
}

// Render executes the lulu vod browse page template into w. Defaults are
// applied to a local copy (language, page title, base, empty text, page size,
// channel cap and the year range) so the embedded template can read fields
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.Base == "" {
		p.Base = defaultBase
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	if p.Page <= 0 {
		p.Page = defaultPageNum
	}
	if p.PerPage <= 0 {
		p.PerPage = defaultPerPage
	}
	if len(p.Channels) > maxChannels {
		p.Channels = p.Channels[:maxChannels]
	}
	if len(p.Years) == 0 {
		p.Years = defaultYears(time.Now().Year())
	}
	return indexTmpl.Execute(w, p)
}
