// Package ai_search_index renders the kanju (看剧) theme AI 搜索落地页
// (theme/kanju/html/ai_search/index.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model against
// templates/*.html); that dispatch-by-theme wiring is pending integration
// (待联调).
//
// Faithful to v11 (theme/kanju/html/ai_search/index.twig + _ais_row.twig +
// _overlays.twig + widget/composer.twig): the header bar, the three states
// (empty / not-found / results), the filter chips, the result rows and the
// static overlays (detail drawer / filter-more drawer / pip) are rendered
// server-side. The progressive-enhancement hooks (data-k-*) are emitted as
// inert attributes that Alpine.js/htmx consume later, so the first screen stays
// readable and navigable without JavaScript.
//
// 关键对齐点（与 v11 逐字核对）：
//   - 结果行链接优先级：v11 _ais_row.twig
//     `{% set _href = r.id ? url_play(r.id, 1, 1) : (r.href|default('#')) %}`，
//     即「有 id 时强制 url_play(id,1,1)，无 id 才用 href」，见 Row.ResolvedHref。
//   - `data-k-msg-text` 是无值属性：v11
//     `<div class="k-msg__bubble" data-k-msg-text>{{ _wd }}</div>`，关键词只作为
//     文本内容，不再重复写入属性值。
//   - 结果摘要 `data-k-ais-sub-count` 的 ais_versions 自带前导空格，输出为
//     「已整理 N  个相关版本」（双空格），见 index.html。
//
// 与 v11 的已登记差异（待联调）：
//  1. render.Render 的 embed 通配（internal/render/render.go `//go:embed
//     templates/*.html`）不递归 templates/kanju/html-ai_search-index-twig/*.html，
//     本模板尚未进入受信模板集。
//  2. 内部页面 API 需在 kanju 主题命中 /ai-search 时返回本包 Page 模型 JSON
//     （含 wd/scope/mode/filters/total/rows/fallback），并按主题分发到本包 Render。
//  3. v11 旧 `/ai-search` 路由（plugin/kanjutheme/controller/AiSearch.php::index）
//     现只做 302 跳转到 /ai-chat，index.twig 是保留的历史模板；本包按 v11 模板
//     原样复现，未伪造控制器调用。
//  4. _ais_row.twig 的 cover.style_attr(r)（封面比例 style）依赖主题配置与类型
//     封面维度，SSR 页面模型不含这些数据，未渲染（与同类组件取舍一致）。
//  5. 文案为 zh-Hans 默认（与其余 kanju 组件一致）；多语言由控制器注入 lang。
package ai_search_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed index.html
var tmplFS embed.FS

// i18n copy (zh-Hans) — v11 theme/kanju/html/widget/i18n.twig。
const (
	// scopeKeys are the `_scope_key` resolutions (cmenu_chip_*), used only in
	// the summary mode chip.
	scopeKeyAll   = "综合"
	scopeKeyTitle = "片名"
	scopeKeyCast  = "演员导演"
	// modeKeys are the `_mode_key` resolutions (mode_fast / mode_smart).
	modeKeyFast  = "快速"
	modeKeySmart = "智能"
)

// Asset / URL constants for the kanju theme (v11 asset() + url_rule defaults)。
const (
	// chatCSS is the kanju AI chat stylesheet (v11 `{% block page_css %}` with
	// its hardcoded cache-busting version query).
	chatCSS = "/theme/kanju/asset/css/ai-chat.css?v=1797248900"
	// placeholderPoster is the built-in poster fallback
	// (v11 asset('images/placeholder/poster-1.svg')).
	placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	// playURLFmt is the v11 factory url_rule.play template
	// (`/play/{id}/{sid}/{nid}.html`); url_play(id, 1, 1) is the row-link
	// fallback used when a row carries an id.
	playURLFmt = "/play/%d/1/1.html"
)

// urlencode mirrors v11's Twig `url_encode` filter (RFC 3986, space → %20).
// Go's url.QueryEscape encodes the space as '+' (application/x-www-form-urlencoded);
// replacing the '+' with %20 yields the same bytes as PHP rawurlencode / Twig
// url_encode. The result is returned as template.URL so html/template treats it
// as an already-encoded URL substring: it applies scheme filtering but does not
// percent-encode it a second time, matching v11's serialized output exactly.
func urlencode(s string) template.URL {
	return template.URL(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"))
}

var indexTmpl = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"urlencode": urlencode,
}).ParseFS(tmplFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Filter is one filter chip (v11 _filters[] {key, label, n, on}).
type Filter struct {
	Key   string `json:"key,omitempty"`
	Label string `json:"label"`
	N     int    `json:"n,omitempty"`
	On    bool   `json:"on,omitempty"`
}

// FilterKey resolves the chip data attribute (v11 `f.key|default(f.label)`).
func (f Filter) FilterKey() string {
	if f.Key != "" {
		return f.Key
	}
	return f.Label
}

// Row is one AI search result row (v11 _ais_row.twig `r`).
type Row struct {
	// ID is the vod id (v11 r.id). When non-zero it takes precedence over Href
	// for every row link, mirroring `r.id ? url_play(r.id,1,1) : ...`.
	ID int64 `json:"id,omitempty"`
	// Href is the explicit play/detail link (v11 r.href). Only used when ID is
	// zero; otherwise url_play(ID,1,1) wins.
	Href string `json:"href,omitempty"`
	// Pic is the resolved poster image URL (v11 r.pic), falling back to the
	// placeholder poster.
	Pic string `json:"pic,omitempty"`
	// Badge is the version badge (v11 r.badge), falling back to "正片".
	Badge string `json:"badge,omitempty"`
	// TypeRoot is the type_root label rendered as a secondary version chip
	// (v11 r.type_root).
	TypeRoot string `json:"type_root,omitempty"`
	// Year is the release year (v11 r.year).
	Year int `json:"year,omitempty"`
	// Hits is the hit count (v11 r.hits).
	Hits int `json:"hits,omitempty"`
	// UpdatedAt is the update timestamp (v11 r.updated_at).
	UpdatedAt string `json:"updated_at,omitempty"`
	// Title is the row title (v11 r.title).
	Title string `json:"title"`
	// Meta is the meta line (v11 r.meta).
	Meta string `json:"meta,omitempty"`
	// Remarks is the remarks line (v11 r.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Area is the production area (v11 r.area).
	Area string `json:"area,omitempty"`
	// Tags are the tag chips (v11 r.tags).
	Tags []string `json:"tags,omitempty"`
}

// ResolvedHref resolves the row link exactly as v11 _ais_row.twig does:
// `{% set _href = r.id ? url_play(r.id, 1, 1) : (r.href|default('#')) %}` —
// a non-zero id forces url_play(id, 1, 1), the explicit href is only used when
// id is zero, and "#" is the final fallback.
func (r Row) ResolvedHref() string {
	if r.ID != 0 {
		return fmt.Sprintf(playURLFmt, r.ID)
	}
	if r.Href != "" {
		return r.Href
	}
	return "#"
}

// Poster resolves the poster URL (v11 `_pic`), falling back to the built-in
// placeholder poster.
func (r Row) Poster() string {
	if r.Pic != "" {
		return r.Pic
	}
	return placeholderPoster
}

// BadgeOr resolves the version badge (v11 `_ver`), falling back to "正片".
func (r Row) BadgeOr() string {
	if r.Badge != "" {
		return r.Badge
	}
	return "正片"
}

// TagsJoined returns the tags joined by "|" for the data-tags attribute
// (v11 `(r.tags|default([]))|join('|')`).
func (r Row) TagsJoined() string {
	return strings.Join(r.Tags, "|")
}

// Page is the typed model for the kanju theme AI 搜索落地页 first screen. Every
// field that reaches the browser is escaped contextually by html/template;
// unsafe URL schemes are neutralized in href/src attributes.
type Page struct {
	// SiteName is the brand/site name (v11 site.name), used in the header bar
	// and as the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived as
	// "AI 搜索 - {site.name}" (v11 `{% block title %}`).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// Scope is the search scope (all/title/cast, v11 scope, default "all").
	Scope string `json:"scope,omitempty"`
	// Mode is the search mode (quick/smart, v11 mode, default "quick").
	Mode string `json:"mode,omitempty"`
	// WD is the search keyword (v11 wd). Empty renders the initial (empty)
	// state; non-empty renders the not-found or results state.
	WD string `json:"wd,omitempty"`
	// Filters are the filter chips (v11 filters).
	Filters []Filter `json:"filters,omitempty"`
	// Total is the result count (v11 total); when 0 it falls back to len(Rows)
	// via TotalCount (v11 `total|default(rows|length)`).
	Total int `json:"total,omitempty"`
	// Rows are the AI search result rows (v11 rows).
	Rows []Row `json:"rows,omitempty"`
	// Fallback switches the summary to the fallback wording (v11 fallback).
	Fallback bool `json:"fallback,omitempty"`
}

// TitleOr resolves the document <title>: explicit Title wins, otherwise
// "AI 搜索 - {site.name}" (v11 title block), then "AI 搜索".
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "AI 搜索 - " + p.SiteName
	}
	return "AI 搜索"
}

// LangOr resolves the html lang attribute, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// Stylesheet returns the kanju AI chat stylesheet URL (v11 `{% block page_css %}`,
// asset('css/ai-chat.css') with the hardcoded version query).
func (p Page) Stylesheet() string {
	return chatCSS
}

// ScopeOr resolves the raw scope attribute (v11 `scope|default('all')`).
func (p Page) ScopeOr() string {
	if p.Scope != "" {
		return p.Scope
	}
	return "all"
}

// ModeOr resolves the raw mode attribute (v11 `mode|default('quick')`).
func (p Page) ModeOr() string {
	if p.Mode != "" {
		return p.Mode
	}
	return "quick"
}

// HasWD reports whether a keyword is present (v11 `_has_wd`).
func (p Page) HasWD() bool { return p.WD != "" }

// HasRows reports whether any result rows are present.
func (p Page) HasRows() bool { return len(p.Rows) > 0 }

// RowCount returns the number of rendered rows (v11 `_rows|length`).
func (p Page) RowCount() int { return len(p.Rows) }

// TotalCount resolves the result count (v11
// `_total = total|default(rows|default([])|length)`). When Total is unset
// (0) it falls back to the rendered row count; in practice total=0 implies
// rows=0, so the observable result matches v11.
func (p Page) TotalCount() int {
	if p.Total > 0 {
		return p.Total
	}
	return len(p.Rows)
}

// ScopeKey resolves the summary scope chip label (v11 `_scope_key`:
// all→cmenu_chip_all, title→cmenu_chip_title, cast→cmenu_chip_cast, otherwise
// cmenu_chip_all).
func (p Page) ScopeKey() string {
	switch p.Scope {
	case "title":
		return scopeKeyTitle
	case "cast":
		return scopeKeyCast
	default:
		return scopeKeyAll
	}
}

// ModeKey resolves the summary mode chip label (v11 `_mode_key`: smart →
// mode_smart, otherwise mode_fast).
func (p Page) ModeKey() string {
	if p.Mode == "smart" {
		return modeKeySmart
	}
	return modeKeyFast
}

// Render executes the kanju AI 搜索落地页 template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
