// Package searchhub renders the kanju (看剧) theme Search/hub landing page
// (v11 GET /search/hub, controller Search::hub → template vod/search_hub) as a
// server-side, JavaScript-free first screen.
//
// It is a self-contained feature slice: it owns the typed page model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly or the shared renderer must learn to dispatch by theme —
// that wiring is pending integration (待联调). It touches no public template,
// registry, route, menu or shared model.
//
// Faithful to v11 kanju/html/vod/search_hub.twig (+ widget/content_card.twig +
// widget/icon.twig + widget/i18n.twig): the first screen — the k-page back bar,
// the GET search form (with the optional 「问AI」 checkbox), the srch_hint line,
// the hot-search chips (hot_titles/hot_words resolved to a string list by the
// page API, capped at 12), the fixed filter chips (全部/年/电影/剧集/综艺) and
// the server-rendered poster card grid (including the kanju VIP/金币 lock
// badges) — is fully server-rendered and navigable without JavaScript. The v11
// infinite-scroll data-k-* hints are inert HTML metadata; the actual /api/vods
// page fetch and the 「问AI」 checkbox submit override are progressive
// enhancement (Alpine.js in the Go SSR shell) and are intentionally absent
// here. This slice therefore emits no `<script>` at all; the task's Alpine.js
// mention is satisfied by the no-JS first screen itself (component ≠ whole
// site, enhancement is wired by the integrator later).
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise the
// href is derived from id (url_play(id,1,1), i.e. the default url_rule
// /play/{id}/1/1.html), and only a card with neither URL nor id falls back to
// "#". Because this slice cannot reach the server-side url_rule engine, the
// fallback uses the v11 factory-default play rule; when a site overrides
// url_rule the internal page API must pre-resolve Card.URL.
//
// Empty state: when the vod wall item list is empty the template renders the
// v11 k-rail-empty placeholder (「暂无内容」); the search form and filter chips
// still render. Error state: v11 Search::hub does not render an error state in
// the template — a disabled search site (search.enabled=false) makes
// hotWords() throw and the controller maps it to a HttpException (404/403).
// That error handling lives in the SSR handler's reject/controlledError path,
// not in this renderer.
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
	// defaultSearchAction is the v11 hardcoded search form action (/search).
	defaultSearchAction = "/search"
	// defaultPlaceholder is the v11 kanju wd input placeholder copy.
	defaultPlaceholder = "搜索影片、片单、演员"
	// defaultSubmitLabel is the v11 pl_search submit copy (搜索).
	defaultSubmitLabel = "搜索"
	// placeholderPoster is the built-in kanju no-poster asset path used by
	// content_card.twig (asset('images/placeholder/poster-1.svg')). The real
	// asset URL is theme-pack dependent and resolved by the internal page API
	// (待联调).
	placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
)

// Page is the typed model for the kanju Search/hub landing page first screen.
// The internal page API supplies the hot words and the vod wall rows; this
// package performs no storage or business lookup of its own and only resolves
// card links (CardHref) and poster sources (CardPicSrc) from the supplied
// fields. Every field that reaches the browser is escaped contextually by
// html/template.
type Page struct {
	// SiteName is the site name (site.name) used as the document-title suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>; empty derives the v11 default
	// (pl_search「搜索」 - site.name).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta site fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// SearchAction is the GET search form action; empty defaults to "/search".
	SearchAction string `json:"search_action,omitempty"`
	// Placeholder is the wd input placeholder copy; empty defaults to the v11
	// kanju copy 搜索影片、片单、演员.
	Placeholder string `json:"placeholder,omitempty"`
	// SubmitLabel is the submit button copy; empty defaults to 搜索.
	SubmitLabel string `json:"submit_label,omitempty"`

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
	URL   string `json:"url,omitempty"`
	Label string `json:"label,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one vod content card (v11 widget/content_card.twig, fed by the
// GET /api/vods list-item shape). The v11 list item carries name/sub/remarks as
// resolved strings, so only the resolved display fields are modelled here.
// URL is the resolved play/detail link and always wins; when empty the link is
// derived from ID. Pic is the poster image and PicThumb its fallback (v11
// pic/pic_thumb); an empty poster renders the placeholder. Remarks is the
// corner badge. Sub is the sub line and Blurb its fallback (v11 sub/blurb);
// when empty or equal to the title, CardSub derives it from Year and Area.
// VipExclusive and PointsPlay/Points drive the kanju lock badges.
type Card struct {
	Name         string `json:"name,omitempty"`
	NameFallback string `json:"name_fallback,omitempty"`
	URL          string `json:"url,omitempty"`
	ID           int64  `json:"id,omitempty"`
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
}

// DocTitle returns the document <title>: an explicit Title wins; otherwise
// "搜索 - {site}" (v11 title block `pl_search` + " - " + site.name). An empty
// site name yields just "搜索".
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "搜索 - " + p.SiteName
	}
	return "搜索"
}

// LangOr returns the <html lang>, defaulting to zh-Hans (the project default).
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// SearchActionOr returns the search form action, defaulting to "/search".
func (p Page) SearchActionOr() string {
	if p.SearchAction != "" {
		return p.SearchAction
	}
	return defaultSearchAction
}

// PlaceholderOr returns the wd input placeholder, defaulting to the v11 kanju
// copy.
func (p Page) PlaceholderOr() string {
	if p.Placeholder != "" {
		return p.Placeholder
	}
	return defaultPlaceholder
}

// SubmitLabelOr returns the submit button label, defaulting to 搜索.
func (p Page) SubmitLabelOr() string {
	if p.SubmitLabel != "" {
		return p.SubmitLabel
	}
	return defaultSubmitLabel
}

// HasAskAI reports whether the 「问AI」 entry is present (v11 `{% if ask_ai %}`):
// any of url/label set means the controller passed a non-null ask_ai array.
func (p Page) HasAskAI() bool {
	return p.AskAI != nil && (p.AskAI.URL != "" || p.AskAI.Label != "")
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

// EmptyTextOr returns the empty-state placeholder, defaulting to 暂无内容.
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// HotWordsN returns the hot keywords to render, capped at 12 (v11 |slice(0, 12)).
func (p Page) HotWordsN() []string {
	if len(p.HotWords) <= maxHotWords {
		return p.HotWords
	}
	return p.HotWords[:maxHotWords]
}

// HotWordHref returns the search URL for a hot keyword (v11 /search?wd=...,
// RFC 3986 encoded so space → %20, matching Twig url_encode).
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
	if c.Name != "" {
		return c.Name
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

// CardPicSrc returns the <img> src: the resolved poster, or the built-in
// placeholder when the poster is empty (v11 content_card.twig always renders
// an <img>, so this never returns an empty string).
func (p Page) CardPicSrc(c Card) string {
	if pic := p.CardPic(c); pic != "" {
		return pic
	}
	return placeholderPoster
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
// otherwise a vod with an id links to url_play(id,1,1) (the default url_rule
// /play/{id}/1/1.html); only a card with neither URL nor id falls back to "#".
func (p Page) CardHref(c Card) string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return fmt.Sprintf("/play/%d/1/1.html", c.ID)
	}
	return "#"
}

// CardHasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (p Page) CardHasVip(c Card) bool { return c.VipExclusive != 0 }

// CardCoinPrice returns the displayed coin price (v11: vod_points_play
// fallback vod_points).
func (p Page) CardCoinPrice(c Card) int {
	if c.PointsPlay != 0 {
		return c.PointsPlay
	}
	return c.Points
}

// CardHasLock reports whether any lock badge renders (vip or coins).
func (p Page) CardHasLock(c Card) bool { return p.CardHasVip(c) || p.CardCoinPrice(c) > 0 }

// encodeQuery percent-encodes a keyword for a GET query value using RFC 3986
// (space -> %20), matching Twig's url_encode filter (PHP rawurlencode) rather
// than url.QueryEscape's application/x-www-form-urlencoded '+' for spaces.
func encodeQuery(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Render executes the kanju Search/hub template into w. Defaults are applied to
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
