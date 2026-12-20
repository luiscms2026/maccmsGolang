// Package searchhub renders the lulu (噜噜视频) theme Search/hub landing page
// (v11 GET /search/hub, controller Search::hub → template vod/search_hub) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly or the shared renderer must learn to dispatch by theme —
// that wiring is pending integration (待联调).
//
// Faithful to v11 lulu/html/vod/search_hub.twig (+ widget/content_card.twig +
// widget/icon.twig + layout/base.twig document-shell essentials): the first
// screen — the k-page back bar, the GET search form (with the optional 「问AI」
// checkbox), the srch_hint line, the hot-search chips, the fixed filter chips
// (全部/年/电影/剧集/综艺) and the server-rendered poster card grid — is fully
// server-rendered and navigable without JavaScript. The v11 infinite-scroll
// data-k-* hints are inert HTML metadata; the actual /api/vods page fetch
// (lulu-pager.js / htmx) and the per-image onerror fallback are progressive
// enhancement and are intentionally absent here.
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise the
// href is derived from id + type_id (a series-type vod links to /series/:id,
// any other vod links to url_play(id,1,1), i.e. the default url_rule
// /play/{id}/1/1.html), and only a card with neither URL nor id falls back to
// "#". Because this slice cannot reach the server-side url_rule engine, the
// fallback uses the v11 factory-default play rule; when a site overrides
// url_rule the internal page API must pre-resolve Card.URL.
//
// Error state: v11 Search::hub does not render an error state in the template —
// a disabled search site (search.enabled=false) makes hotWords() throw and the
// controller maps it to a HttpException (404/403). That error handling lives in
// the SSR handler's reject/controlledError path, not in this renderer, so the
// template only renders the empty state (k-rail-empty 「暂无内容」) when the
// item list is empty.
package searchhub

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed search_hub.html
var hubFS embed.FS

var hubTmpl = template.Must(template.ParseFS(hubFS, "search_hub.html"))

const (
	// defaultLang is the v11 zh-Hans-only active language.
	defaultLang = "zh-Hans"
	// defaultPerPage mirrors v11 Search::hub's vod wall page size (24).
	defaultPerPage = 24
	// defaultPageNum is the 1-based page default.
	defaultPageNum = 1
	// maxHotWords mirrors v11's hot chips |slice(0, 12) cap.
	maxHotWords = 12
	// defaultEmptyText is the v11 empty-state copy (k-rail-empty).
	defaultEmptyText = "暂无内容"
	// defaultAssetBase is the built-in lulu theme asset prefix; the
	// content_card.twig no-pic placeholder images live under it.
	defaultAssetBase = "/theme/lulu/asset"
)

// Page is the typed model for the lulu Search/hub landing page first screen.
// The internal page API supplies the hot words and the vod wall rows; this
// package performs no storage or business lookup of its own and only resolves
// card links (CardHref), poster sources (CardPicSrc) and the poster aspect
// ratio (PosterStyle) from the supplied fields. Every field that reaches the
// browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the site name (site.name) used as the document-site fallback.
	SiteName string `json:"site_name,omitempty"`
	// Brand is the lulu brand name (lulu_brand.name) preferred over SiteName
	// for the document site (v11 _doc_site).
	Brand string `json:"brand,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// AskAI is the optional 「问AI」 entry (v11 ask_ai). nil means the
	// ai_search feature is disabled and the checkbox is not rendered.
	AskAI *AskAI `json:"ask_ai,omitempty"`

	// WD is the echoed search keyword in the form input. v11 Search::hub always
	// supplies an empty keyword; the field exists so the renderer echoes the
	// value exactly as the template does (value="{{ wd|default('') }}").
	WD string `json:"wd,omitempty"`

	// HotWords are the hot-search chips (v11 hot_titles resolved by the page
	// API, falling back to hot_words). At most the first 12 are rendered
	// (v11 |slice(0, 12)).
	HotWords []string `json:"hot_words,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of
	// vod type ids whose cards link to /series/:id instead of /play/:id/1/1.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// TypeCovers mirrors v11 mac_type_cover(type_id) -> {w,h}, the cover ratio
	// used by widget/cover_ratio.twig to size the poster. Entries with w<=0 or
	// h<=0 are ignored.
	TypeCovers []TypeCover `json:"type_covers,omitempty"`

	// Items are the vod content cards rendered in the grid (v11 vodWall items).
	Items []Card `json:"items,omitempty"`

	// Page is the current page number (default 1); TotalPages > 1 enables the
	// v11 infinite-scroll metadata and load-more hint; PerPage defaults to 24.
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
	PerPage    int `json:"per_page,omitempty"`

	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 k-rail-empty).
	EmptyText string `json:"empty_text,omitempty"`
}

// AskAI is the optional 「问AI」 entry (v11 ask_ai = {url, label}).
type AskAI struct {
	URL   string `json:"url"`
	Label string `json:"label"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one vod content card (v11 widget/content_card.twig).
//
// URL is the resolved play/series/detail link and always wins; when empty the
// link is derived from ID + TypeID (see Page.CardHref). Pic is the poster image
// and PicThumb its fallback (v11 pic/pic_thumb); an empty or "no pic" value
// renders the placeholder. Badge is the corner remark (remarks). Sub is the sub
// line and Blurb its fallback (v11 sub/blurb); when empty or equal to the
// title, SubText derives it from Year and Area (year · area). CardModule
// selects the placeholder asset (vod default, art, manga); the hub page is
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

// TypeCover is one cover ratio row (v11 mac_type_cover result).
type TypeCover struct {
	TypeID int64 `json:"type_id"`
	W      int   `json:"w"`
	H      int   `json:"h"`
}

// DocSite returns the document site name: the lulu brand when set, else the
// site name (v11 _doc_site).
func (p Page) DocSite() string {
	if p.Brand != "" {
		return p.Brand
	}
	return p.SiteName
}

// DocTitle returns the document <title>: "搜索 - {site}" (v11 title block
// `pl_search` + " - " + _doc_site). An empty document site yields just "搜索".
func (p Page) DocTitle() string {
	if s := p.DocSite(); s != "" {
		return "搜索 - " + s
	}
	return "搜索"
}

// Infinite reports whether the v11 infinite-scroll hint is enabled
// (total_pages > 1).
func (p Page) Infinite() bool {
	return p.TotalPages > 1
}

// PerPageN returns the grid page size, defaulting to v11's 24.
func (p Page) PerPageN() int {
	if p.PerPage <= 0 {
		return defaultPerPage
	}
	return p.PerPage
}

// PageN returns the current page number, defaulting to 1.
func (p Page) PageN() int {
	if p.Page <= 0 {
		return defaultPageNum
	}
	return p.Page
}

// HotWordsN returns the hot keywords to render, capped at 12 (v11 |slice(0, 12)).
func (p Page) HotWordsN() []string {
	if len(p.HotWords) <= maxHotWords {
		return p.HotWords
	}
	return p.HotWords[:maxHotWords]
}

// HotWordHref returns the search URL for a hot keyword (v11 /search?wd=...).
func (p Page) HotWordHref(w string) string {
	return "/search?wd=" + encodeQuery(w)
}

// FilterYear returns the current year for the year filter chips (v11
// "now"|date("Y")).
func (p Page) FilterYear() int {
	return time.Now().Year()
}

// FilterPrevYear returns the previous year (v11 "now"|date("Y") - 1).
func (p Page) FilterPrevYear() int {
	return time.Now().Year() - 1
}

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

// encodeQuery percent-encodes a keyword for a GET query value using RFC 3986
// (space -> %20), matching Twig's url_encode filter (PHP rawurlencode) rather
// than url.QueryEscape's application/x-www-form-urlencoded '+' for spaces.
func encodeQuery(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Render executes the lulu Search/hub template into w. Defaults are applied to
// a local copy (language, page number, page size and empty text) so the
// embedded template can read fields directly without mutating the caller's
// Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.Page <= 0 {
		p.Page = defaultPageNum
	}
	if p.PerPage <= 0 {
		p.PerPage = defaultPerPage
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	return hubTmpl.Execute(w, p)
}
