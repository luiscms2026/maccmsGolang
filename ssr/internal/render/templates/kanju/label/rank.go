// Package label renders the kanju theme label/rank page (大家都在看 / 排行榜,
// GET /label/rank and GET /:lang/label/rank, v11 Label::rank,
// theme/kanju/html/label/rank.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed rank page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the first screen — the document title
// (page_title|trend_title + " - " + site.name), the SEO description/keywords
// (config-driven, optional), the canonical + hreflang alternates, the three
// tabs (week/month/all → hits_week/hits_month/hits), the per-tab trend card
// grid (poster, badge, heat, name, "year · type" meta line, area tag) and the
// per-panel empty placeholder — is fully server-rendered and readable without
// JavaScript. The v11 tab-switching inline script is progressive enhancement
// and is intentionally absent here; its inert data hooks (data-k-trend,
// data-k-trend-tabs, data-k-trend-tab, data-k-trend-panel) are preserved so
// the theme's runtime (Alpine.js/theme script, wired by the integrator) can
// bind them without re-rendering. Without JavaScript the week panel is visible
// and the month/all panels carry the native `hidden` attribute, exactly as v11
// rank.twig emits them.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ). The model re-declares the render
// half of the rank page data (the server service/ssr rank view) instead of
// importing it because the SSR module and the server module are separate Go
// modules; the integrator maps rank_rows (week/month/all) + page_title +
// site.name straight into Page.
package label

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
)

// ChannelBase is the canonical base path for the rank page (v11
// page.canonical = "/label/rank" for the default language; the integrator
// prefixes "/:lang" for a non-default language and makes it absolute).
const ChannelBase = "/label/rank"

// DefaultTitle is the trend_title i18n value for zh-Hans ("大家都在看"),
// used as the page heading/title when page_title is empty (v11
// rank.twig `_title = page_title|default(T.t('trend_title', lang))`).
const DefaultTitle = "大家都在看"

// DefaultSub is the trend_sub i18n value for zh-Hans (v11 rank.twig
// `_sub = T.t('trend_sub', lang)`).
const DefaultSub = "按热度和片库信号整理的冷启动片单。"

// DefaultLang is the html lang fallback (the only enabled language this phase).
const DefaultLang = "zh-Hans"

// MaxCards is the v11 `_flat|slice(0, 24)` cap on rendered cards per tab.
const MaxCards = 24

// playURLFmt is the v11 default `url_rule.play` template
// (`/play/{id}/{sid}/{nid}.html`); url_play(id, 1, 1) is the card-link
// fallback used when a rank item carries an id but no explicit URL.
const playURLFmt = "/play/%d/1/1.html"

// searchURL is the v11 url_search base (`/search?wd=...`); used when a card
// has no id and no explicit URL but carries a name.
const searchURL = "/search"

// vodURL is the v11 fallback card target when neither id nor name is present
// (v11 rank.twig `_href = _id ? url_play(...) : (_name ? url_search(...) :
// '/vod')`).
const vodURL = "/vod"

//go:embed rank.html
var rankFS embed.FS

var rankTmpl = template.Must(template.ParseFS(rankFS, "rank.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// LabelPageService::page for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeInfo is the rank section's category identity (v11
// rank_rows[tab][].type: id, name, en).
type TypeInfo struct {
	// ID is the category id (0 for the all-site fallback row, v11 rank_all_site).
	ID int64 `json:"id"`
	// Name is the category display name, injected as the card's type label
	// (v11 type.name → item.type_label).
	Name string `json:"name"`
	// En is the category url alias (v11 type.en); carried for the wire contract.
	En string `json:"en,omitempty"`
}

// RankItem is one entry in a rank section (v11 rank_rows[tab][].items). It
// carries the display fields the v11 trend card needs for a server-side row.
type RankItem struct {
	// ID is the vod id (v11 item.id); drives the url_play(id,1,1) href
	// fallback when URL is empty.
	ID int64 `json:"id,omitempty"`
	// URL is the resolved detail/play link (v11 url_play(item.id,1,1)). When
	// empty, the card href falls back to /play/{ID}/1/1.html, then
	// /search?wd={Name}, then /vod.
	URL string `json:"url,omitempty"`
	// Name is the title (v11 item.name, falling back to item.vod_name).
	Name string `json:"name"`
	// Poster is the poster image URL (v11 item.pic).
	Poster string `json:"poster,omitempty"`
	// Remarks is the badge text (v11 item.remarks, falling back to item.badge).
	Remarks string `json:"remarks,omitempty"`
	// Year is the release year (v11 item.year) for the meta line.
	Year string `json:"year,omitempty"`
	// Area is the region (v11 item.area), used in the meta line fallback and
	// the area tag.
	Area string `json:"area,omitempty"`
	// HitsWeek is the weekly heat (v11 item.hits_week), the week tab's value.
	HitsWeek int64 `json:"hits_week,omitempty"`
	// HitsMonth is the monthly heat (v11 item.hits_month), the month tab value.
	HitsMonth int64 `json:"hits_month,omitempty"`
	// Hits is the all-time heat (v11 item.hits), the all tab value and the
	// fallback for the other tabs when their value is zero/absent.
	Hits int64 `json:"hits,omitempty"`
}

// RankRow is one category section within a tab (v11 rank_rows[tab][] with
// type + items).
type RankRow struct {
	// Type is the section category (v11 row.type).
	Type TypeInfo `json:"type"`
	// Items is the item list (v11 row.items).
	Items []RankItem `json:"items,omitempty"`
}

// Page is the typed model for the kanju theme label/rank first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the document <title> suffix (v11 title block
	// "{{_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the page_title override (v11 rank.twig `page_title`). When
	// empty, TitleOr falls back to DefaultTitle (trend_title).
	Title string `json:"title,omitempty"`
	// Sub is the trend subtitle (v11 `_sub = T.t('trend_sub', lang)`). When
	// empty, SubOr falls back to DefaultSub.
	Sub string `json:"sub,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig fallback to
	// site_config().description — config-driven, optional).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig fallback to
	// site_config().keywords — config-driven, optional).
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical = "/label/rank" or
	// "/:lang/label/rank", made absolute by the integrator).
	Canonical string `json:"canonical,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Week/Month/All are the three rank lists, keyed like v11 rank_rows
	// (week → hits_week, month → hits_month, all → hits).
	Week  []RankRow `json:"week,omitempty"`
	Month []RankRow `json:"month,omitempty"`
	All   []RankRow `json:"all,omitempty"`

	// Error is the server-rendered error state. When non-empty the page renders
	// a friendly error notice instead of the rank lists (the SSR must not leak
	// internal failure details to the browser).
	Error string `json:"error,omitempty"`
}

// TitleOr returns the page heading/title: the page_title override, falling
// back to DefaultTitle (v11 trend_title).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// SubOr returns the trend subtitle, falling back to DefaultSub (v11 trend_sub).
func (p Page) SubOr() string {
	if p.Sub != "" {
		return p.Sub
	}
	return DefaultSub
}

// DocumentTitle resolves the document <title>: "{TitleOr} - {SiteName}", and
// the bare title when no site name is present (v11 title block).
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// LangAttr resolves the html lang attribute, defaulting to DefaultLang.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// Tab is one of the three fixed rank tabs (v11 rank.twig _dims: week/month/all,
// each bound to its heat field hits_week/hits_month/hits).
type Tab struct {
	Key   string    `json:"key"`
	Label string    `json:"label"`
	Rows  []RankRow `json:"rows,omitempty"`
}

// Tabs returns the three rank tabs in v11 order (week/month/all), each bound
// to its rows, so the template renders the tab buttons and the content panels
// from a single source and the three lists stay identical.
func (p Page) Tabs() []Tab {
	return []Tab{
		{Key: "week", Label: "周榜", Rows: p.Week},
		{Key: "month", Label: "月榜", Rows: p.Month},
		{Key: "all", Label: "总榜", Rows: p.All},
	}
}

// heatOf returns the numeric heat for a tab's item: the tab's own heat field,
// falling back to the all-time hits when the field is zero/absent (v11
// `attribute(it, dim.heat)|default(it.hits|default(0))`).
func (t Tab) heatOf(it RankItem) int64 {
	switch t.Key {
	case "week":
		if it.HitsWeek != 0 {
			return it.HitsWeek
		}
	case "month":
		if it.HitsMonth != 0 {
			return it.HitsMonth
		}
	}
	return it.Hits
}

// TrendCard is one flattened, display-ready card in a tab's grid (v11
// rank.twig `_flat` item merged with type_label and sliced to 24).
type TrendCard struct {
	// ID is the vod id (v11 item.id).
	ID int64 `json:"id,omitempty"`
	// URL is the authoritative, API-resolved link; when empty, Href derives
	// the v11 fallback (url_play / url_search / /vod).
	URL string `json:"url,omitempty"`
	// Name is the card title (v11 item.name).
	Name string `json:"name"`
	// Poster is the poster image URL (v11 item.pic).
	Poster string `json:"poster,omitempty"`
	// Badge is the badge text (v11 item.remarks|badge).
	Badge string `json:"badge,omitempty"`
	// Heat is the pre-formatted heat value ("1.2万" / "123" / ""), ready to be
	// rendered after the "热度" label (v11 `trend_heat` + `_heat`).
	Heat string `json:"heat,omitempty"`
	// Year is the release year for the meta line (v11 item.year).
	Year string `json:"year,omitempty"`
	// TypeName is the section category name injected as type_label (v11
	// row.type.name), the preferred meta line value.
	TypeName string `json:"type_name,omitempty"`
	// Area is the region tag (v11 item.area), also the meta line fallback.
	Area string `json:"area,omitempty"`
}

// Href resolves the card link (v11
// `_href = _id ? url_play(_id,1,1) : (_name ? url_search({wd:_name}) :
// '/vod')`): the explicit URL wins, then the default play URL when ID is set,
// then the search URL when Name is set, otherwise /vod.
func (c TrendCard) Href() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID != 0 {
		return fmt.Sprintf(playURLFmt, c.ID)
	}
	if c.Name != "" {
		return searchURL + "?" + url.Values{"wd": {c.Name}}.Encode()
	}
	return vodURL
}

// MetaType returns the meta-line type value: the injected type label (row type
// name), falling back to the area (v11 `_type = it.type_label|default(it.area)`).
func (c TrendCard) MetaType() string {
	if c.TypeName != "" {
		return c.TypeName
	}
	return c.Area
}

// Meta returns the "year · type" meta line, omitting empty/zero parts (v11
// `[_year, _type]|filter(...)|join(' · ')`, dropping the empty/0/null parts).
func (c TrendCard) Meta() string {
	parts := make([]string, 0, 2)
	if c.Year != "" && c.Year != "0" {
		parts = append(parts, c.Year)
	}
	if t := c.MetaType(); t != "" && t != "0" {
		parts = append(parts, t)
	}
	return strings.Join(parts, " · ")
}

// HasTag reports whether the area tag renders (v11 `_tag != empty and _tag !=
// _type`): the area is non-empty and differs from the meta type value.
func (c TrendCard) HasTag() bool {
	return c.Area != "" && c.Area != c.MetaType()
}

// Cards flattens a tab's rows into a deduplicated, capped card grid (v11
// `_flat`): items are merged with the row type name as type_label, deduplicated
// by id (id 0 items always pass through), and truncated to MaxCards.
func (t Tab) Cards() []TrendCard {
	seen := make(map[int64]bool)
	cards := make([]TrendCard, 0, MaxCards)
	for _, row := range t.Rows {
		for _, it := range row.Items {
			if it.ID != 0 {
				if seen[it.ID] {
					continue
				}
				seen[it.ID] = true
			}
			cards = append(cards, TrendCard{
				ID:       it.ID,
				URL:      it.URL,
				Name:     it.Name,
				Poster:   it.Poster,
				Badge:    it.Remarks,
				Heat:     formatHeat(t.heatOf(it)),
				Year:     it.Year,
				TypeName: row.Type.Name,
				Area:     it.Area,
			})
		}
	}
	if len(cards) > MaxCards {
		cards = cards[:MaxCards]
	}
	return cards
}

// formatHeat mirrors v11 rank.twig's `_heat` derivation: >= 10000 renders
// "%.1f万" (one decimal), > 0 renders the integer, otherwise the empty string.
func formatHeat(n int64) string {
	switch {
	case n >= 10000:
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	case n > 0:
		return strconv.FormatInt(n, 10)
	default:
		return ""
	}
}

// Render executes the kanju theme label/rank template into w.
func Render(w io.Writer, p Page) error {
	return rankTmpl.Execute(w, p)
}
