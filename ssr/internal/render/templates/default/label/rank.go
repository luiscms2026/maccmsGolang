// Package labelrank renders the default theme label/rank page (排行榜,
// GET /label/rank and GET /:lang/label/rank, v11 Label::rank,
// theme/default/html/label/rank.twig + widget/label_rank_item.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed rank page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11: the first screen — the document title
// (rank_title + " - " + site.name), the fixed SEO keywords/description, the
// canonical + hreflang alternates, the three radio+label tabs (周榜/月榜/总榜,
// tab1/tab2/tab3 bound to name="tab-control"), the per-tab rank rows (up to six
// type sections, each a numbered item list with cover/poster, serial badge,
// score, year/area/type meta and remarks/status) and the per-panel empty
// placeholder (暂无内容~~) — is fully server-rendered and readable without
// JavaScript. Tabs switch via CSS :checked (no script), matching v11's
// radio+label pattern; the v11 mobile swiper, lazy-load images, friend-link and
// ads widgets are progressive enhancement / separate slices and are
// intentionally absent here.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href/src
// attributes (javascript: becomes #ZgotmplZ). The model re-declares the render
// half of the rank page data (the server LabelPageService::rank view) instead
// of importing it because the SSR module and the server module are separate Go
// modules; the integrator maps rank_rows (week/month/all) + rank_title +
// site.name straight into Page.
package labelrank

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

// ChannelBase is the canonical base path for the rank page (v11
// page.canonical = "/label/rank" for the default language; the integrator
// prefixes "/:lang" for a non-default language and makes it absolute).
const ChannelBase = "/label/rank"

// DefaultRankTitle is the rank heading/title source when rank_title is empty
// (v11 LabelPageService::rank uses '排行榜' as the factory title).
const DefaultRankTitle = "排行榜"

// DefaultKeywords is the fixed SEO meta keywords from v11 rank.twig.
const DefaultKeywords = "电影排行榜,电视剧排行榜,综艺排行榜,动漫排行榜,热播影视排行榜"

// DefaultDescription is the fixed SEO meta description from v11 rank.twig.
const DefaultDescription = "本站提供最新最全热播影视排行榜数据"

// playURLFmt is the v11 default `url_rule.play` template
// (`/play/{id}/{sid}/{nid}.html`); url_play(id, 1, 1) is the item-link
// fallback used when a rank item carries no explicit detail/play URL.
const playURLFmt = "/play/%d/1/1.html"

//go:embed rank.html
var rankFS embed.FS

// inc adds one so the 0-based range index becomes the v11 1-based loop.index.
func inc(i int) int { return i + 1 }

var rankTmpl = template.Must(template.New("rank.html").Funcs(template.FuncMap{
	"inc": inc,
}).ParseFS(rankFS, "rank.html"))

// Alternate is one hreflang alternate link (v11 page.alternates, built by
// LabelPageService::page for each enabled language).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeInfo is the rank section's category identity (v11 rank_rows[tab][].type).
type TypeInfo struct {
	// ID is the category id (0 for the all-site fallback row, v11 rank_all_site).
	ID int64 `json:"id"`
	// Name is the category display name used in the section heading and the
	// item meta line (v11 type.name).
	Name string `json:"name"`
	// En is the category url alias (v11 type.en); carried for the wire contract.
	En string `json:"en,omitempty"`
}

// RankItem is one entry in a rank section (v11 label_rank_item.twig). It
// carries the display fields the v11 widget needs for a server-side row.
type RankItem struct {
	// ID is the vod id (v11 item.id), used for the url_play(id,1,1) href
	// fallback when URL is empty.
	ID int64 `json:"id,omitempty"`
	// URL is the resolved detail/play link (v11 url_vod(id) or url_play(id,1,1)).
	// When empty, Href falls back to /play/{ID}/1/1.html or "#".
	URL string `json:"url,omitempty"`
	// Name is the title (v11 item.name), escaped contextually in the link title
	// and the h4.
	Name string `json:"name"`
	// Poster is the poster image URL (v11 item.pic_thumb|default(item.pic)).
	Poster string `json:"poster,omitempty"`
	// Score is the pre-formatted rating (v11 item.score), rendered as "X分"
	// when non-empty; empty (or "0") renders nothing.
	Score string `json:"score,omitempty"`
	// Year is the release year (v11 item.year); empty or "0" renders "暂无".
	Year string `json:"year,omitempty"`
	// Area is the region (v11 item.area); empty renders "暂无".
	Area string `json:"area,omitempty"`
	// Remarks is the status badge text (v11 item.remarks). When empty, StatusText
	// falls back to 已完结/连载中 based on IsEnd.
	Remarks string `json:"remarks,omitempty"`
	// IsEnd marks a finished series (v11 item.is_end); drives the status
	// fallback and the serial badge.
	IsEnd bool `json:"is_end,omitempty"`
}

// Href resolves the item link (v11
// `url_play(item.id,1,1)` / `url_vod(item.id)`): the explicit URL wins,
// otherwise the default play URL /play/{id}/1/1.html when ID is set, otherwise
// "#".
func (r RankItem) Href() string {
	if r.URL != "" {
		return r.URL
	}
	if r.ID != 0 {
		return fmt.Sprintf(playURLFmt, r.ID)
	}
	return "#"
}

// ScoreText renders the rating suffix: "8.5分" when Score is set, otherwise
// the empty string (v11 `{% if item.score %}...分{% endif %}`, where "0" is
// falsy and renders nothing).
func (r RankItem) ScoreText() string {
	if r.Score == "" || r.Score == "0" {
		return ""
	}
	return r.Score + "分"
}

// StatusText renders the remarks/status line (v11
// `item.remarks|default(is_end ? 已完结 : 连载中)`): Remarks wins, then 已完结
// when IsEnd, otherwise 连载中.
func (r RankItem) StatusText() string {
	if r.Remarks != "" {
		return r.Remarks
	}
	if r.IsEnd {
		return "已完结"
	}
	return "连载中"
}

// YearText mirrors v11 `item.year|default(0) ? item.year : 暂无` for the meta
// line: an empty or zero year renders the "暂无" placeholder (v11
// string_type_no_data).
func (r RankItem) YearText() string {
	if r.Year == "" || r.Year == "0" {
		return "暂无"
	}
	return r.Year
}

// AreaText mirrors v11 `item.area|default("") ? item.area : 暂无` for the meta
// line: an empty area renders the "暂无" placeholder (v11 string_type_no_data).
func (r RankItem) AreaText() string {
	if r.Area == "" {
		return "暂无"
	}
	return r.Area
}

// RankRow is one category section within a tab (v11 rank_rows[tab][] with
// type + items).
type RankRow struct {
	// Type is the section category (v11 row.type).
	Type TypeInfo `json:"type"`
	// Items is the numbered item list (v11 row.items).
	Items []RankItem `json:"items,omitempty"`
}

// TypeLabel mirrors v11 `section_type_name|default("") ? section_type_name :
// 暂无` for the item meta line: an empty type name renders "暂无".
func (r RankRow) TypeLabel() string {
	if r.Type.Name == "" {
		return "暂无"
	}
	return r.Type.Name
}

// Page is the typed model for the default theme label/rank first screen.
// Every field that reaches the browser is escaped contextually by
// html/template.
type Page struct {
	// SiteName is site.name, the document <title> suffix (v11 title block
	// "{{rank_title}} - {{site.name}}").
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived from
	// RankTitle and SiteName (v11 title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 fixed rank description).
	// When empty, MetaDescription returns DefaultDescription.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 fixed rank keywords). When empty,
	// MetaKeywords returns DefaultKeywords.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical = "/label/rank" or
	// "/:lang/label/rank", made absolute by the integrator).
	Canonical string `json:"canonical,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// RankTitle is the rank heading/title (v11 rank_title, factory "排行榜").
	RankTitle string `json:"rank_title,omitempty"`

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

// RankHeading returns the resolved rank title, defaulting to the factory
// "排行榜" when RankTitle is empty (v11 LabelPageService::rank).
func (p Page) RankHeading() string {
	if p.RankTitle == "" {
		return DefaultRankTitle
	}
	return p.RankTitle
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise "{RankHeading} - {SiteName}" (v11 title block).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.RankHeading() + " - " + p.SiteName
}

// MetaDescription resolves the SEO meta description (v11 fixed text when the
// integrator supplies none).
func (p Page) MetaDescription() string {
	if p.Description != "" {
		return p.Description
	}
	return DefaultDescription
}

// MetaKeywords resolves the SEO meta keywords (v11 fixed text when the
// integrator supplies none).
func (p Page) MetaKeywords() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return DefaultKeywords
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// SectionHeading renders a rank section heading (v11 rank.twig): when
// rank_title is the factory "排行榜" (or empty) the heading is
// "{typeName}排行榜", otherwise it is "{typeName}{rankTitle}".
func (p Page) SectionHeading(typeName string) string {
	if p.RankTitle == "" || p.RankTitle == DefaultRankTitle {
		return typeName + DefaultRankTitle
	}
	return typeName + p.RankTitle
}

// Tab is one of the three fixed rank tabs (v11 rank.twig _dims: week/month/all,
// each bound to its radio id, i18n lang key and heat field).
type Tab struct {
	// Key is the rank_rows key (week/month/all) and the v11
	// js-label-rank-{key}-root data attribute value.
	Key string `json:"key"`
	// Label is the visible tab text (周榜/月榜/总榜).
	Label string `json:"label"`
	// Lang is the v11 data-lang i18n key (string_zhoub/string_yueb/string_zongb).
	Lang string `json:"lang"`
	// RadioID is the v11 radio id (tab1/tab2/tab3) bound to name="tab-control".
	RadioID string `json:"radio_id"`
	// Rows are the tab's rank sections.
	Rows []RankRow `json:"rows,omitempty"`
}

// Tabs returns the three rank tabs in v11 order (week/month/all), each bound
// to its rows, radio id and i18n lang key. The template renders the radio
// inputs, the tab labels and the content sections from this single source so
// the three lists stay identical and the v11 radio+label (no-JS) switching
// pattern is preserved.
func (p Page) Tabs() []Tab {
	return []Tab{
		{Key: "week", Label: "周榜", Lang: "string_zhoub", RadioID: "tab1", Rows: p.Week},
		{Key: "month", Label: "月榜", Lang: "string_yueb", RadioID: "tab2", Rows: p.Month},
		{Key: "all", Label: "总榜", Lang: "string_zongb", RadioID: "tab3", Rows: p.All},
	}
}

// Render executes the default theme label/rank template into w.
func Render(w io.Writer, p Page) error {
	return rankTmpl.Execute(w, p)
}
