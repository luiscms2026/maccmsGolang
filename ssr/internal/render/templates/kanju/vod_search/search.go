// Package vod_search renders the kanju (看剧) theme video search page
// (GET /search) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed search
// page model, the embedded html/template and the render entrypoint. It is not
// yet wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/kanju/html/vod/search.twig + widgets
// i18n/icon/cover_ratio): the search form, the hot-word chips and the first
// page of results are fully server-rendered, including the two no-JS link
// fallbacks — the rate-limit "改用 AI 智能搜" link (ai_search_enabled) and the
// result `url_play(id,1,1)`/`#` href fallback. The theme's progressive-
// enhancement hooks — infinite scroll (data-k-inf-target/data-k-infinite),
// form cooldown (data-k-search-cooldown) and the rate-limit retry button
// (data-k-search-retry) — are emitted as inert data-k attributes that
// Alpine.js/htmx consume later, so the first screen stays readable and
// navigable without JavaScript. The search_v theme ad slot and the cover
// aspect-ratio style are omitted because the SSR page model carries no ad or
// type-cover data (see the 待联调 note below).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）不递归
//     `templates/kanju/vod_search/*.html`，本模板尚未进入受信模板集。
//  2. 内部页面 API 需为 kanju 主题 /search 命中 "miss" 时返回本包
//     SearchPage 模型 JSON（含 keyword/hot_words/results/total/rate_limited/
//     ai_search_enabled），并按主题分发到本包的 Render 入口。
//  3. search_v 广告位、封面比例 style（cover_ratio/mac_type_cover）依赖
//     主题配置与类型封面维度，SSR 页面模型不含这些数据，未渲染。
//  4. v11 的 hot_titles（对象列表，逐项取 .keyword）与 hot_words（字符串）
//     由页面 API 在服务端归一为字符串列表 HotWords 后下发给本包。
package vod_search

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed search.html
var searchFS embed.FS

// maxHotWords is the v11 hot-word rail cap (`|slice(0, 10)`).
const maxHotWords = 10

// playURLFmt is the v11 default `url_rule.play` template
// (`/play/{id}/{sid}/{nid}.html`); url_play(id, 1, 1) is the result-link
// fallback used when a result carries no explicit play/detail URL.
const playURLFmt = "/play/%d/1/1.html"

// urlencode mirrors v11's Twig `url_encode` filter (RFC 3986, space → %20).
// Go's url.QueryEscape encodes the space as '+' (application/x-www-form-urlencoded);
// replacing the '+' with %20 yields the same bytes as PHP rawurlencode / Twig
// url_encode. The result is returned as template.URL so html/template treats it
// as an already-encoded URL substring: it applies scheme filtering but does not
// percent-encode it a second time, matching v11's serialized output exactly.
func urlencode(s string) template.URL {
	return template.URL(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"))
}

var searchTmpl = template.Must(template.New("search.html").Funcs(template.FuncMap{
	"urlencode": urlencode,
}).ParseFS(searchFS, "search.html"))

// placeholderPoster is the built-in poster fallback used when a result has no
// resolved image (v11 asset('images/placeholder/poster-1.svg'), builtin path).
const placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"

// SearchPage is the typed model for the kanju theme video search first screen.
// Every field that reaches the browser is escaped contextually by
// html/template; unsafe URL schemes are neutralized in href/src attributes.
type SearchPage struct {
	// SiteName is the site/brand name used to derive the <title> fallback
	// (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived from
	// Keyword and SiteName, mirroring v11's title block "{wd} - 搜索 - {site}".
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta fallback to
	// site.description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta fallback to
	// site.keywords). Empty omits the meta tag.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Alternates are the hreflang alternates for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Keyword is the search keyword (v11 wd). Empty renders the initial
	// (hot-word) state; non-empty renders the result list.
	Keyword string `json:"keyword,omitempty"`

	// HotWords are the trending search keywords (v11 hot_titles/hot_words
	// resolved to a string list), each rendered as a /search link, capped at
	// the first 10 (see TrendingWords).
	HotWords []string `json:"hot_words,omitempty"`

	// Results are the first page of search results, rendered server-side.
	Results []Result `json:"results,omitempty"`

	// Total is the result count shown in the summary (v11 _pg.total, falling
	// back to len(Results) when unset).
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page (v11 _pg.page). It is carried for the
	// wire contract; the no-JS first screen renders only the first page.
	Page int `json:"page,omitempty"`
	// TotalPages is the number of result pages (v11 _pg.total_pages), carried
	// for the wire contract.
	TotalPages int `json:"total_pages,omitempty"`

	// RateLimited shows the server-rendered rate-limit alert (v11
	// rate_limited) instead of results.
	RateLimited bool `json:"rate_limited,omitempty"`
	// RetryAfter is the cooldown seconds (v11 retry_after), carried for the
	// wire contract.
	RetryAfter int `json:"retry_after,omitempty"`

	// AISearchEnabled shows the "问 AI" / "改用 AI 智能搜" links (v11
	// ai_search_enabled).
	AISearchEnabled bool `json:"ai_search_enabled,omitempty"`
}

// Result is one search result row (v11 the `items` entries).
type Result struct {
	// ID is the vod id (v11 it.id), used for the url_play(id,1,1) href
	// fallback when URL is empty.
	ID int64 `json:"id,omitempty"`
	// URL is the play/detail link (v11 it.url). When empty, Href falls back to
	// url_play(ID, 1, 1) or "#".
	URL string `json:"url,omitempty"`
	// Pic is the resolved poster image URL.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail poster URL (v11 it.pic_thumb), used when Pic
	// is empty (v11 `pic|default(pic_thumb)`).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Name is the title (v11 it.name).
	Name string `json:"name"`
	// Remarks is the subtitle meta line (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// UpdatedAt is the video update time (v11 it.updated_at), used as the
	// meta-line fallback when Remarks is empty.
	UpdatedAt string `json:"updated_at,omitempty"`
}

// DocumentTitle resolves the document <title>: an explicit Title wins;
// otherwise it mirrors v11's title block — "{keyword} - 搜索 - {site}" when a
// keyword is present, "搜索 - {site}" otherwise.
func (p SearchPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	const label = "搜索"
	if p.Keyword != "" {
		return p.Keyword + " - " + label + " - " + p.SiteName
	}
	return label + " - " + p.SiteName
}

// LangAttr resolves the html lang attribute, defaulting to "zh-Hans" (the only
// enabled language for this phase).
func (p SearchPage) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// ResultCount resolves the summary count: an explicit non-zero Total wins,
// otherwise it is the rendered result count (v11
// `_pg.total|default(_items|length)`).
func (p SearchPage) ResultCount() int {
	if p.Total > 0 {
		return p.Total
	}
	return len(p.Results)
}

// RetryAfterValue resolves the cooldown seconds used by both the form
// data-k-search-cooldown hook and the rate-limit data-retry-after attribute
// (v11 `retry_after|default(3)`).
func (p SearchPage) RetryAfterValue() int {
	if p.RetryAfter > 0 {
		return p.RetryAfter
	}
	return 3
}

// PageValue resolves the infinite-scroll page hook (v11
// `_pg.page|default(1)`).
func (p SearchPage) PageValue() int {
	if p.Page > 0 {
		return p.Page
	}
	return 1
}

// TotalPagesValue resolves the infinite-scroll total hook (v11
// `_pg.total_pages|default(1)`).
func (p SearchPage) TotalPagesValue() int {
	if p.TotalPages > 0 {
		return p.TotalPages
	}
	return 1
}

// TrendingWords returns at most the first maxHotWords hot words (v11
// `hot_titles|default(hot_words|default([]))|slice(0, 10)`).
func (p SearchPage) TrendingWords() []string {
	if len(p.HotWords) <= maxHotWords {
		return p.HotWords
	}
	return p.HotWords[:maxHotWords]
}

// PosterURL resolves the poster image URL in v11 order
// (`pic|default(pic_thumb)` then the asset placeholder fallback).
func (r Result) PosterURL() string {
	if r.Pic != "" {
		return r.Pic
	}
	if r.PicThumb != "" {
		return r.PicThumb
	}
	return placeholderPoster
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Href resolves the result link (v11
// `it.url|default(_id ? url_play(_id, 1, 1) : '#')`): the explicit URL wins,
// otherwise the default play URL /play/{id}/1/1.html when ID is set, otherwise
// "#".
func (r Result) Href() string {
	if r.URL != "" {
		return r.URL
	}
	if r.ID != 0 {
		return fmt.Sprintf(playURLFmt, r.ID)
	}
	return "#"
}

// MetaLine resolves the result subtitle (v11
// `it.remarks|default(it.updated_at|default(空串))`): Remarks wins, then
// UpdatedAt, then the empty string.
func (r Result) MetaLine() string {
	if r.Remarks != "" {
		return r.Remarks
	}
	return r.UpdatedAt
}

// Render executes the kanju search template into w.
func Render(w io.Writer, p SearchPage) error {
	return searchTmpl.Execute(w, p)
}
