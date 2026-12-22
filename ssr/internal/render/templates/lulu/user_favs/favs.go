// Package user_favs renders the lulu (噜噜视频) theme member-center 我的收藏
// page (GET /user/favs, v11 theme/lulu/html/user/favs.twig, driven by
// app/web/controller/UserRecords.php::favs()) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed favs-page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/user/favs.twig: the document shell (title =
// `T.t('member_favs', lang) - _doc_site`, no canonical — see below), the
// mine-shell compact header (back-to-/user/index link, 我的收藏 title, theme
// toggle), the "FAVORITES" page header, the server-rendered favourite list (one
// <li> per record with cover/name/type-name/time), the empty state and the
// "load more" button are all produced without JavaScript. The search filter
// (data-k-favs-filter) and the load-more fetch (data-k-favs-more) are
// progressive enhancement driven by JavaScript and are intentionally not
// scripted here so the first screen stays readable and navigable without
// JavaScript.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so no model here
//     has a Canonical field and no template renders one — a canonical URL is
//     structurally impossible. Acceptance G08: GET /user/favs renders with no
//     page.canonical.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate
//     (opt-in), so the pages are per-user and structurally uncacheable. This
//     package performs no cache read/write either; render is stateless.
//
// The favs list row shape mirrors v11 UserRecordMemberTwigService::buildUlogList
// (the `list` array fed to favs.twig): each row carries a `data` payload
// (id/name/pic/link/type.type_name/type.type_id) plus `ulog_time` (the raw unix
// timestamp of the record). The cover aspect-ratio is resolved server-side by
// v11 `mac_type_cover(_tid)` (TypeCover::forType, reading type_extend.cover up
// the parent chain); because this render slice cannot reach the type table, the
// internal page API must pre-resolve Row.Cover{W,H,Orient} from the type id
// before rendering. The time label is formatted here from Row.UlogTime in the
// v11 PHP default timezone Asia/Shanghai (config/app.php
// default_timezone=Asia/Shanghai).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/favs 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）——不在本切片（页壳渲染），由整合人在
//     SSR 路由/守卫层接线（v11 UserRecords::favs() 走 requireLogin()）。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/*.html，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API
//     直接调用本包的 Render。
//  3. 收藏搜索过滤（data-k-favs-filter）与「加载更多」（data-k-favs-more，
//     通过 Bearer API 拉下一页）是 JS 渐进增强，需要整合人接上前台内部 API
//     与主题脚本。
package user_favs

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed favs.html
var favsFS embed.FS

// favsTmpl parses the embedded template. ParseFS names it by its base name
// ("favs.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page. The FuncMap provides the
// lulu inline SVG icon renderer (widget/icon.twig) used by the compact header
// and the search box.
var favsTmpl = template.Must(template.New("favs.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(favsFS, "favs.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// mineCSS is the v11 built-in lulu member-center stylesheet URL (favs.twig
// page_css block: asset('css/lulu-mine.css')?v=1797650500).
const mineCSS = defaultAssetBase + "/css/lulu-mine.css?v=1797650500"

// placeholderPoster is the no-pic poster placeholder asset (v11 favs.twig
// `asset('images/placeholder/poster-2.svg')`).
const placeholderPoster = defaultAssetBase + "/images/placeholder/poster-2.svg"

// Zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang              = "zh-Hans"
	defaultTitle             = "我的收藏"      // v11 member_favs
	defaultUnknownName       = "未知影片"      // v11 hist_unknown
	defaultSearchPlaceholder = "在收藏中查找"    // v11 favs_search_ph
	defaultEmptyTitle        = "还没有收藏影片"   // v11 favs_empty
	defaultLoadMore          = "加载更多"      // v11 favs_load_more
	defaultLoading           = "加载中…"      // v11 favs_loading
	defaultLoadFail          = "加载失败，点击重试" // v11 favs_load_fail
	defaultNoMore            = "没有更多收藏了"   // v11 favs_no_more

	// defaultPerPage is the v11 DEFAULT_PER_PAGE (UserRecords.php), the
	// per-page request limit used by the load-more button when the page API
	// does not supply one (v11 param.limit|default(20)).
	defaultPerPage = 20
)

// shanghaiTZ is the v11 PHP default timezone (config/app.php
// default_timezone=Asia/Shanghai). China has no DST, so a fixed +8 zone is
// exactly equivalent and avoids a runtime tzdata dependency.
var shanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)

// iconBodies maps icon.twig names to their inner SVG path markup. These are
// static, trusted strings (never user input); svgIcon embeds them into the
// fixed inline-SVG shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
	"search":   `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M10.5 3.75a6.75 6.75 0 1 0 0 13.5 6.75 6.75 0 0 0 0-13.5ZM2.25 10.5a8.25 8.25 0 1 1 14.59 5.28l4.69 4.69a.75.75 0 1 1-1.06 1.06l-4.69-4.69A8.25 8.25 0 0 1 2.25 10.5Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the inline-SVG shell of v11 widget/icon.twig for the given
// icon name and size (size defaults to 20).
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// Page is the typed model for the lulu theme 我的收藏 first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The member-page envelope deliberately has no Canonical/Robots/alternates
// fields: member pages are outside url_rule and must never emit
// page.canonical (08-member.md E + G08). The resolved site name, the favs list
// (with per-row cover ratio) and the pagination are produced by the internal
// page API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title overrides the page heading/title (v11 _title). Empty defaults to
	// "我的收藏" (v11 member_favs, zh-Hans).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Items are the current page favourite rows (v11 _list).
	Items []Row `json:"items,omitempty"`
	// Pagination drives the "load more" button (v11 __PAGING__ page_current /
	// page_total).
	Pagination Pagination `json:"pagination,omitempty"`
	// Mid is the module filter request param (v11 param.mid, one of
	// 0/1/2/3/8/12), carried on the load-more button.
	Mid int `json:"mid,omitempty"`
	// PerPage is the per-page limit (v11 param.limit); empty defaults to 20.
	PerPage int `json:"per_page,omitempty"`
}

// Row is one favourite record (v11 favs.twig `row`): the resolved `data`
// payload (id/name/pic/link/type) plus the raw record time. The cover ratio is
// the pre-resolved v11 mac_type_cover result (TypeCover::forType), supplied by
// the page API from the row's type id.
type Row struct {
	// ID is the content id (v11 data.id), carried for the wire contract.
	ID int64 `json:"id,omitempty"`
	// Name is the content name (v11 data.name).
	Name string `json:"name,omitempty"`
	// Pic is the cover image URL (v11 data.pic).
	Pic string `json:"pic,omitempty"`
	// Link is the pre-resolved detail link (v11 data.link); it always wins
	// over the "#" fallback.
	Link string `json:"link,omitempty"`
	// TypeName is the resolved category name (v11 data.type.type_name fallback
	// data.type.name).
	TypeName string `json:"type_name,omitempty"`
	// TypeID is the resolved category id (v11 data.type.type_id fallback
	// data.type_id).
	TypeID int64 `json:"type_id,omitempty"`
	// Cover is the pre-resolved cover aspect ratio (v11 mac_type_cover result).
	Cover Cover `json:"cover,omitempty"`
	// UlogTime is the record time as a raw unix timestamp (v11 row.ulog_time).
	UlogTime int64 `json:"ulog_time,omitempty"`
}

// Cover is the v11 mac_type_cover result (TypeCover::forType): the resolved
// width/height plus the derived orientation ("v"/"h"). A zero-value Cover
// means no ratio was configured (v11 empty {}).
type Cover struct {
	W      int    `json:"w,omitempty"`
	H      int    `json:"h,omitempty"`
	Orient string `json:"orient,omitempty"`
}

// Pagination is the raw pager state supplied by the page API (v11 __PAGING__
// page_current / page_total). It drives the "load more" button only: the favs
// list is loaded incrementally via JavaScript, there is no server-side pager.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// TitleOr returns the page heading/title, falling back to "我的收藏" (v11
// member_favs, zh-Hans).
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultTitle
}

// DocTitle builds the document <title> (v11 favs.twig title block
// `{{ _title }} - {{ _doc_site }}`): the heading joined with the site name.
// v11 always emits the " - " separator, even when the site name is empty.
func (p Page) DocTitle() string {
	return p.TitleOr() + " - " + p.SiteName
}

// LangAttr returns the html lang attribute value, defaulting to zh-Hans.
func (p Page) LangAttr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// MineCSS returns the lulu-mine.css asset URL (v11 favs.twig page_css block).
func (Page) MineCSS() string { return mineCSS }

// SearchPlaceholder returns the search-box placeholder (v11 favs_search_ph).
func (Page) SearchPlaceholder() string { return defaultSearchPlaceholder }

// EmptyTitle returns the empty-state heading (v11 favs_empty).
func (Page) EmptyTitle() string { return defaultEmptyTitle }

// LoadMoreLabel returns the load-more button label (v11 favs_load_more).
func (Page) LoadMoreLabel() string { return defaultLoadMore }

// LoadingLabel returns the load-more loading label (v11 favs_loading).
func (Page) LoadingLabel() string { return defaultLoading }

// LoadFailLabel returns the load-more failure label (v11 favs_load_fail).
func (Page) LoadFailLabel() string { return defaultLoadFail }

// NoMoreLabel returns the load-more end label (v11 favs_no_more).
func (Page) NoMoreLabel() string { return defaultNoMore }

// HasItems reports whether the list has any rows (v11 _list|length).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// PageCurrent returns the clamped current page (v11 __PAGING__.page_current
// fallback param.page|default(1)).
func (p Page) PageCurrent() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// PageTotal returns the total page count (v11 __PAGING__.page_total).
func (p Page) PageTotal() int { return p.Pagination.TotalPages }

// ShowMore reports whether the load-more button must render (v11
// `_pageTotal > _pageCur`).
func (p Page) ShowMore() bool { return p.PageTotal() > p.PageCurrent() }

// NextPage returns the next page number (v11 data-next-page = _pageCur + 1).
func (p Page) NextPage() int { return p.PageCurrent() + 1 }

// MidValue returns the module filter (v11 param.mid|default(0)).
func (p Page) MidValue() int { return p.Mid }

// PerPageValue returns the per-page limit, defaulting to 20 (v11
// param.limit|default(20)).
func (p Page) PerPageValue() int {
	if p.PerPage < 1 {
		return defaultPerPage
	}
	return p.PerPage
}

// Href returns the row link (v11 _href = _d.link|default('#')): the resolved
// link wins, otherwise "#".
func (r Row) Href() string {
	if r.Link != "" {
		return r.Link
	}
	return "#"
}

// DisplayName returns the content display name (v11
// `_d.name|default(T.t('hist_unknown', lang))`), falling back to "未知影片".
func (r Row) DisplayName() string {
	if r.Name != "" {
		return r.Name
	}
	return defaultUnknownName
}

// CoverSrc returns the <img> src: the pic when set, otherwise the poster-2.svg
// placeholder (v11 `_d.pic|default(”) != ” ? _d.pic : asset(...)`).
func (r Row) CoverSrc() string {
	if r.Pic != "" {
		return r.Pic
	}
	return placeholderPoster
}

// HasCover reports whether the cover has a resolved ratio (v11 _hasCov =
// `_cw > 0 and _ch > 0`).
func (r Row) HasCover() bool { return r.Cover.W > 0 && r.Cover.H > 0 }

// IsPortrait mirrors v11 _isPortrait: orient == 'v', or a resolved ratio with
// h > w.
func (r Row) IsPortrait() bool {
	if r.Cover.Orient == "v" {
		return true
	}
	return r.HasCover() && r.Cover.H > r.Cover.W
}

// CoverClass returns the cover orientation class (v11 `is-portrait` /
// `is-landscape`).
func (r Row) CoverClass() string {
	if r.IsPortrait() {
		return "is-portrait"
	}
	return "is-landscape"
}

// CoverRatio returns the aspect-ratio value ("W / H") for the inline style
// (v11 `aspect-ratio: {{ _cw }} / {{ _ch }}`); empty when there is no ratio.
// It is returned as template.CSS so html/template does not run its CSS value
// filter over the ratio: the value is always two integers (W and H are resolved
// by the page API from a v11-validated ratio token whose sides are in [1,100]),
// so it is safe to emit verbatim — this is the same trust boundary as v11
// TypeCover::forType, which only returns reduced integer pairs.
func (r Row) CoverRatio() template.CSS {
	if !r.HasCover() {
		return ""
	}
	return template.CSS(strconv.Itoa(r.Cover.W) + " / " + strconv.Itoa(r.Cover.H))
}

// HasTypeName reports whether the row has a category name (v11 _typeName != ”).
func (r Row) HasTypeName() bool { return r.TypeName != "" }

// HasTime reports whether the row has a record time (v11 _ts > 0).
func (r Row) HasTime() bool { return r.UlogTime > 0 }

// TimeLabel formats the record time as "Y-m-d H:i" in Asia/Shanghai (v11
// `_ts|date('Y-m-d H:i')`).
func (r Row) TimeLabel() string {
	return time.Unix(r.UlogTime, 0).In(shanghaiTZ).Format("2006-01-02 15:04")
}

// MetaText builds the <small> meta line (v11 favs.twig):
//
//   - type name + time  → "typeName · time"
//   - type name only    → "typeName"
//   - time only         → "time"
//   - neither           → "—"
func (r Row) MetaText() string {
	switch {
	case r.HasTypeName() && r.HasTime():
		return r.TypeName + " · " + r.TimeLabel()
	case r.HasTypeName():
		return r.TypeName
	case r.HasTime():
		return r.TimeLabel()
	default:
		return "—"
	}
}

// Render executes the lulu 我的收藏 template into w. Defaults are applied to a
// local copy (language) so the embedded template can read fields directly
// without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return favsTmpl.Execute(w, p)
}
