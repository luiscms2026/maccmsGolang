// Package userulog renders the default theme 会员中心「我的记录」page — the
// JavaScript-free first screen of the login-gated GET /user/ulog — as an
// independent Go html/template page that reuses the existing page.Item model
// for the left member navigation.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/ulog.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserCenterPages.php:76
// ulog() which reads UserRecordService::legacyUlogList()): the first screen —
// the document shell (body class="page-user-ulog", title 我的记录 - site.name),
// the left member navigation, the mobile back-to-member-center header, the
// two filter-tab rows (mid: 全部/视频/文章/专题/演员, type:
// 全部/浏览/收藏/想看/播放/下载, each tab's active class and no-JS query
// href), the record list (per-row mid/type name + i18n key, #rid and the
// 时间：created_at line) and the server-side prev/next pager — is fully
// server-rendered. The v11 data-records-json payload is emitted as an inert
// `<script type="application/json">` island (the only <script> element, and it
// never executes). Unlike kanju/lulu (which reduce ulog to a generic member
// shell), the default theme ulog is a dedicated page with its own filter tabs
// and list, reproduced here 1:1.
//
// The v11 user_css link (css/user-plog.css) and the base.twig scripts are theme
// pipeline / progressive-enhancement concerns; they are intentionally absent so
// the first screen stays a minimal, script-free document — consistent with the
// other JS-free first screens in this tree (user_comment, html-*-twig).
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template; unsafe URL schemes are neutralized in href
// attributes (javascript: becomes #ZgotmplZ). The mid/type display names and
// data-lang i18n keys are fixed literals selected from the model's numeric
// mid/type by whitelist lookup — no record field is ever emitted as a tag or
// attribute name. The data-records-json island re-marshals the records
// envelope with encoding/json (whose default HTML escaping turns < > & into
// \u003c/\u003e/\u0026) and marks it template.JS so no string value can break
// out of the script island.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so Page has no
//     Canonical field and the template renders none.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate (opt-in), and /user/ulog is a per-user private
//     list, so this package performs no cache read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/ulog 302 到 /user/login（v11
//     UserCenterPages::requireLogin），不在本切片，由整合人在 SSR 路由/守卫
//     层接线（依赖 08-member 身份）。
//  2. 数据源：records 信封（items/total/page/per_page，v11
//     UserRecordService::legacyUlogList()，mid 只认 1/2/3/8、type 只认 1–5）
//     由整合人在 server 侧实现并经内部页面 API 映射进本包 Page；本包不直连
//     业务库。
//  3. render.Render 的 embed 通配目前不递归 templates/default/*，需整合人
//     扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
//
// V/G 对照：对应 web 路由 routes.tsv:976 GET /user/ulog →
// UserCenterPages::ulog（UserCenterPages.php:76）。该页是前台 web 页（D05 SSR
// 域），trace.tsv 无对应 V 方法行 ID（trace 只列 API 方法），故无 V 编号，
// 以正反例渲染/转义/空态测试锁定行为。
package userulog

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed ulog.html
var ulogFS embed.FS

var ulogTmpl = template.Must(template.ParseFS(ulogFS, "ulog.html"))

// DefaultPerPage is the v11 legacyUlogList minimum page size (UserCenterPages
// MIN_LIMIT = 20): the records envelope per_page default.
const DefaultPerPage = 20

// midNames/midLangs mirror the v11 ulog.twig `_mid_names`/`_mid_langs` maps.
// midOrder preserves the v11 `{% for m, name in _mid_names %}` iteration order
// (Twig maps iterate in insertion order: 1, 2, 3, 8).
var (
	midNames = map[int]string{1: "视频", 2: "文章", 3: "专题", 8: "演员"}
	midLangs = map[int]string{1: "ui_7fcf42edf5", 2: "ui_c75625dccf", 3: "string_topic", 8: "ui_696204cd45"}
	midOrder = []int{1, 2, 3, 8}

	typeNames = map[int]string{1: "浏览", 2: "收藏", 3: "想看", 4: "播放", 5: "下载"}
	typeLangs = map[int]string{1: "string_topic_feed_views", 2: "string_fav", 3: "ui_6b2d91d510", 4: "string_vod_bofang", 5: "string_play_xz1"}
	typeOrder = []int{1, 2, 3, 4, 5}
)

// FilterOption is one mid/type filter tab in v11 order (Value = the numeric
// filter value, Name = the visible label, Lang = the v11 data-lang i18n key).
type FilterOption struct {
	Value int
	Name  string
	Lang  string
}

// UlogItem is one 访问记录 row, mirroring the v11 UserRecordService::format()
// output field-for-field (id/mid/type/rid/sid/nid/position/duration/percent/
// finished/created_at) — the shape legacyUlogList() returns and the
// data-records-json island serializes. Only id/mid/type/rid/created_at are
// rendered into the visible list; the rest travel verbatim in the JSON island
// for progressive enhancement. Every field reaches the browser via
// html/template contextual escaping or json.Marshal's HTML escaping.
type UlogItem struct {
	ID        int64  `json:"id"`
	Mid       int    `json:"mid"`
	Type      int    `json:"type"`
	RID       int    `json:"rid"`
	SID       int    `json:"sid"`
	NID       int    `json:"nid"`
	Position  int    `json:"position"`
	Duration  int    `json:"duration"`
	Percent   int    `json:"percent"`
	Finished  bool   `json:"finished"`
	CreatedAt string `json:"created_at"`
}

// MidName returns the v11 `_mid_names` label for the row's mid, or "" for an
// unknown mid (v11 `_mid_names[row.mid]|default("")`).
func (u UlogItem) MidName() string { return midNames[u.Mid] }

// MidLang returns the v11 `_mid_langs` data-lang key for the row's mid, or ""
// for an unknown mid (v11 `if _mid_langs[row.mid] is defined`).
func (u UlogItem) MidLang() string { return midLangs[u.Mid] }

// TypeName returns the v11 `_type_names` label for the row's type, or "" for an
// unknown type (v11 `_type_names[row.type]|default("")`).
func (u UlogItem) TypeName() string { return typeNames[u.Type] }

// TypeLang returns the v11 `_type_langs` data-lang key for the row's type, or
// "" for an unknown type (v11 `if _type_langs[row.type] is defined`).
func (u UlogItem) TypeLang() string { return typeLangs[u.Type] }

// Page renders GET /user/ulog. It has no Canonical field — see the package doc.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 我的记录 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Mid/Type are the v11 active filter values from the query string
	// (`mid` ∈ {0,1,2,3,8}, `type` ∈ {0,1,2,3,4,5}; 0 = 全部). They drive the
	// active tab class, the tab/pager hrefs and the data-mid/data-type attrs.
	Mid  int `json:"mid,omitempty"`
	Type int `json:"type,omitempty"`

	// Items/Total/Page/PerPage are the records envelope (v11
	// records.items/total/page/per_page from legacyUlogList).
	Items   []UlogItem `json:"items,omitempty"`
	Total   int        `json:"total,omitempty"`
	Page    int        `json:"page,omitempty"`
	PerPage int        `json:"per_page,omitempty"`
}

// MidOptions returns the mid filter tabs in v11 order (视频/文章/专题/演员).
func (p Page) MidOptions() []FilterOption {
	out := make([]FilterOption, 0, len(midOrder))
	for _, v := range midOrder {
		out = append(out, FilterOption{Value: v, Name: midNames[v], Lang: midLangs[v]})
	}
	return out
}

// TypeOptions returns the type filter tabs in v11 order
// (浏览/收藏/想看/播放/下载).
func (p Page) TypeOptions() []FilterOption {
	out := make([]FilterOption, 0, len(typeOrder))
	for _, v := range typeOrder {
		out = append(out, FilterOption{Value: v, Name: typeNames[v], Lang: typeLangs[v]})
	}
	return out
}

// MidAllHref builds the mid-tab 全部 link: /user/ulog with only the active
// type filter preserved (v11 `/user/ulog{{ type ? '?type=' ~ type : "" }}`).
func (p Page) MidAllHref() string {
	if p.Type != 0 {
		return "/user/ulog?type=" + strconv.Itoa(p.Type)
	}
	return "/user/ulog"
}

// MidHref builds a mid-tab link for value m (v11
// `/user/ulog?mid={{ m }}{{ type ? '&type=' ~ type : "" }}`).
func (p Page) MidHref(m int) string {
	s := "/user/ulog?mid=" + strconv.Itoa(m)
	if p.Type != 0 {
		s += "&type=" + strconv.Itoa(p.Type)
	}
	return s
}

// TypeAllHref builds the type-tab 全部 link: /user/ulog with only the active
// mid filter preserved (v11 `/user/ulog{{ mid ? '?mid=' ~ mid : "" }}`).
func (p Page) TypeAllHref() string {
	if p.Mid != 0 {
		return "/user/ulog?mid=" + strconv.Itoa(p.Mid)
	}
	return "/user/ulog"
}

// TypeHref builds a type-tab link for value t (v11
// `/user/ulog?{{ mid ? 'mid=' ~ mid ~ '&' : "" }}type={{ t }}`).
func (p Page) TypeHref(t int) string {
	s := "/user/ulog?"
	if p.Mid != 0 {
		s += "mid=" + strconv.Itoa(p.Mid) + "&"
	}
	return s + "type=" + strconv.Itoa(t)
}

// queryPrefix returns the v11 `_q` pager prefix
// `(mid ? 'mid=' ~ mid ~ '&' : "") ~ (type ? 'type=' ~ type ~ '&' : "")`.
func (p Page) queryPrefix() string {
	s := ""
	if p.Mid != 0 {
		s += "mid=" + strconv.Itoa(p.Mid) + "&"
	}
	if p.Type != 0 {
		s += "type=" + strconv.Itoa(p.Type) + "&"
	}
	return s
}

// TotalPages returns ceil(Total/PerPage), the v11 `_pages` value (0 when there
// is no pagination data or a non-positive per_page).
func (p Page) TotalPages() int {
	if p.PerPage <= 0 || p.Total <= 0 {
		return 0
	}
	return (p.Total + p.PerPage - 1) / p.PerPage
}

// HasPrev reports whether the 上一页 link renders (v11 `records.page > 1`).
func (p Page) HasPrev() bool { return p.Page > 1 }

// HasNext reports whether the 下一页 link renders (v11 `records.page < _pages`).
func (p Page) HasNext() bool { return p.Page < p.TotalPages() }

// PrevHref builds the 上一页 link (v11 `/user/ulog?{{ _q }}page={{ page-1 }}`).
func (p Page) PrevHref() string {
	return "/user/ulog?" + p.queryPrefix() + "page=" + strconv.Itoa(p.Page-1)
}

// NextHref builds the 下一页 link (v11 `/user/ulog?{{ _q }}page={{ page+1 }}`).
func (p Page) NextHref() string {
	return "/user/ulog?" + p.queryPrefix() + "page=" + strconv.Itoa(p.Page+1)
}

// RecordsJSON re-marshals the records envelope for the v11 data-records-json
// island (`records|default({items: []})|json_encode|raw`). encoding/json's
// default HTML escaping (< > & become \u003c/\u003e/\u0026) plus the
// template.JS marker keep the island inert and unbreakable.
func (p Page) RecordsJSON() template.JS {
	type envelope struct {
		Items   []UlogItem `json:"items"`
		Total   int        `json:"total"`
		Page    int        `json:"page"`
		PerPage int        `json:"per_page"`
	}
	items := p.Items
	if items == nil {
		items = []UlogItem{}
	}
	b, err := json.Marshal(envelope{Items: items, Total: p.Total, Page: p.Page, PerPage: p.PerPage})
	if err != nil {
		// The envelope holds only ints, a bool and strings; marshal cannot fail.
		return template.JS(`{"items":[],"total":0,"page":1,"per_page":20}`)
	}
	return template.JS(b)
}

// Render executes the default theme 我的记录 template into w.
func Render(w io.Writer, p Page) error {
	return ulogTmpl.ExecuteTemplate(w, "ulog.html", p)
}
