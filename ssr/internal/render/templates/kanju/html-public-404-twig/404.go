// Package public404 renders the kanju (看剧) theme 自定义 404 页
// (theme/kanju/html/public/404.twig, the v11 `template.page_404` factory
// default used by app/common/service/NotFoundPageService.php when a detail
// page cannot load its content) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/kanju/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/kanju/html/public/404.twig + widget/icon.twig +
// widget/i18n.twig + widget/ad_slot.twig): the k-watch head (back link + the
// err_loading <h1> + the current-year sub line + the theme-toggle and feedback
// tools), the k-player--error stage (the role=alert k-errbox with
// err_reading / err_reading_d and the reload / feedback actions), the k-aside
// (the three k-aside__tabs, the icon1 ad slot and the empty k-eps rail with
// err_no_eps) and the k-fab quick-action button are all rendered server-side.
// The data-k-* attributes are inert progressive-enhancement hooks consumed by
// Alpine.js/htmx later, so the first screen stays readable and navigable
// without any <script>.
//
// 关键对齐点（与 v11 逐字核对）：
//   - <title> 用 `title|default(T.t('err_loading', lang))` + " - " + site.name，
//     而 <h1> 恒用 err_loading（「正在读取影片」）。NotFoundPageService 传入的
//     title 是 web.page_not_found（「页面不存在」），因此页面标题与正文
//     「服务器正在更新中」并存的观感是 v11 原样，未静默改写。
//   - `_year` = "now"|date("Y")，由 yearFunc（可变，测试可固定）取当前年。
//   - ad_slot.twig 的 icon1 广告位（ad_slot_rows('icon1')）为空时渲染 12 个
//     placeholder（asset('images/placeholder/poster-N.svg')，N=(i%8)+1）；
//     NotFoundPageService 对该页恒传 k_cfg.ads=[]，故不建模 _cfg.ads 分支。
//
// 与 v11 的已登记差异（待联调）：
//  1. render.Render 的 embed 通配（internal/render/render.go `//go:embed
//     templates/*.html`）不递归 templates/kanju/html-public-404-twig/*.html，
//     本模板尚未进入受信模板集。
//  2. 内部页面 API 需在详情页取不到内容（abort(404)）时，按主题分发到本包
//     Render，并以 HTTP 404 状态码响应（v11 NotFoundPageService::render 的
//     ->code(404)）。
//  3. 多语言 i18n 标签按 zh-Hans 出厂值固化（与其余 kanju 切片一致），由内部
//     页面 API 在多语言站点解析后覆盖；本切片只提供 zh-Hans 默认。
//  4. base.twig 的共享壳（favicon、CSS/JS、侧栏/顶栏/底栏、theme_ads 的
//     banner1/all/bottom/double/sitejs 位）不属于本切片；404.twig 把
//     show_topnav=false、hide_tabbar=true 的壳提示留给整合人接线。
package public404

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"time"
)

//go:embed 404.html
var notFoundFS embed.FS

// notFoundTmpl parses the embedded template; ParseFS names it by its base name
// ("404.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var notFoundTmpl = template.Must(template.ParseFS(notFoundFS, "404.html"))

// yearFunc returns the current calendar year rendered in k-watch__sub (v11
// `"now"|date("Y")`). It is a variable (not a const) so tests can pin it and
// assert deterministically without depending on the wall clock.
var yearFunc = func() int { return time.Now().Year() }

// Defaults mirroring the v11 factory configuration (zh-Hans first). These are
// the theme i18n values (widget/i18n.twig) hardcoded in 404.html; they are
// declared here so tests and the wire contract can reference them.
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultLoadingTitle is T.t('err_loading', 'zh-Hans') — the <h1> text
	// ("正在读取影片") and the <title> fallback.
	DefaultLoadingTitle = "正在读取影片"
	// DefaultBackLabel is T.t('page_back', 'zh-Hans') — the back link aria-label.
	DefaultBackLabel = "返回"
	// DefaultThemeLabel is T.t('rail_theme', 'zh-Hans') — the theme-toggle aria-label.
	DefaultThemeLabel = "切换主题"
	// DefaultFeedbackLabel is T.t('watch_feedback', 'zh-Hans') — the feedback action label.
	DefaultFeedbackLabel = "反馈"
	// DefaultReadingTitle is T.t('err_reading', 'zh-Hans') — the k-errbox <h2>.
	DefaultReadingTitle = "服务器正在更新中"
	// DefaultReadingDesc is T.t('err_reading_d', 'zh-Hans') — the k-errbox description.
	DefaultReadingDesc = "影片信息暂时未准备好，请重新读取或稍后再试"
	// DefaultReloadLabel is T.t('err_reload', 'zh-Hans') — the reload button.
	DefaultReloadLabel = "重新读取"
	// DefaultTabbarLabel is T.t('watch_tabbar', 'zh-Hans') — the k-aside tabs aria-label.
	DefaultTabbarLabel = "信息栏"
	// DefaultEpisodesLabel is T.t('watch_episodes', 'zh-Hans') — the episodes tab and k-eps title.
	DefaultEpisodesLabel = "选集"
	// DefaultTalkLabel is T.t('watch_talk', 'zh-Hans') — the comment tab label.
	DefaultTalkLabel = "讨论"
	// DefaultQuickLabel is T.t('watch_quick', 'zh-Hans') — the k-fab label.
	DefaultQuickLabel = "快捷操作"
	// DefaultNoEpisodesLabel is T.t('err_no_eps', 'zh-Hans') — the empty k-eps rail.
	DefaultNoEpisodesLabel = "暂无选集信息"
	// DefaultAdSlotLabel is T.t('ads_slot', 'zh-Hans') — the ad slot aria-label.
	DefaultAdSlotLabel = "推广位"
	// DefaultAdLabel is T.t('ads_label', 'zh-Hans') — the ad slot head label.
	DefaultAdLabel = "广告"
)

// placeholderPosterPrefix is the v11 asset() base for the ad_slot empty-state
// placeholder posters (asset('images/placeholder/poster-N.svg')), matching the
// kanju theme asset URL used elsewhere (ai_search_index).
const placeholderPosterPrefix = "/theme/kanju/asset/images/placeholder/poster-"

// placeholderCount is the number of empty-state ad placeholders ad_slot.twig
// renders when no icon1 ads are configured (`for i in 1..12`).
const placeholderCount = 12

// Alternate is one hreflang alternate link (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// IconAd is one icon1 ad-slot row (v11 ad_slot_rows('icon1') entry: url /
// text / note / image). URL is the ad target, Text the label (falling back to
// Note then the ads_slot label), Image the resolved media URL.
type IconAd struct {
	URL   string `json:"url,omitempty"`
	Text  string `json:"text,omitempty"`
	Note  string `json:"note,omitempty"`
	Image string `json:"image,omitempty"`
}

// AdPlaceholder is one empty-state ad placeholder row (v11 ad_slot.twig
// `for i in 1..12`), carrying the resolved placeholder poster URL and the
// "推广位 N" label.
type AdPlaceholder struct {
	PosterURL string
	Label     string
}

// Page is the typed model for the kanju theme 404 first screen. Every field
// that reaches the browser is escaped contextually by html/template; unsafe
// URL schemes are neutralized in href/src attributes.
type Page struct {
	// SiteName is site.name — the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title> label (v11 `title|default(err_loading)`;
	// NotFoundPageService passes web.page_not_found). Empty defaults to
	// DefaultLoadingTitle.
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Description is the SEO meta description (v11 site-level fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 site-level fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (optional).
	Robots string `json:"robots,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// IconAds is the icon1 ad-slot data (v11 ad_slot_rows('icon1')). When
	// empty the v11 empty-state 12 placeholders are rendered.
	IconAds []IconAd `json:"icon_ads,omitempty"`
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// TitleOr returns the document <title> label (v11 `title|default(err_loading)`),
// defaulting to DefaultLoadingTitle.
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultLoadingTitle
}

// DocumentTitle returns the document <title>: "{title} - {site.name}" (v11
// `{% block title %}{{ title|default(err_loading) }} - {{ site.name }}`),
// falling back to the bare title label when SiteName is empty.
func (p Page) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// YearOr returns the current calendar year string rendered in k-watch__sub
// (v11 `"now"|date("Y")`), sourced from yearFunc so tests can pin it.
func (p Page) YearOr() string {
	return strconv.Itoa(yearFunc())
}

// HasIconAds reports whether any icon1 ad rows are present (v11
// `_icons|length > 0`).
func (p Page) HasIconAds() bool { return len(p.IconAds) > 0 }

// IconLabel resolves an icon1 ad's accessible label exactly as ad_slot.twig:
// text when non-empty, otherwise note, otherwise the ads_slot label ("推广位").
func (p Page) IconLabel(a IconAd) string {
	if a.Text != "" {
		return a.Text
	}
	if a.Note != "" {
		return a.Note
	}
	return DefaultAdSlotLabel
}

// PlaceholderAds returns the v11 ad_slot.twig empty-state grid: 12 placeholder
// rows cycling poster-N.svg (N = (i % 8) + 1) with labels "推广位 1..12".
func (p Page) PlaceholderAds() []AdPlaceholder {
	out := make([]AdPlaceholder, 0, placeholderCount)
	for i := 1; i <= placeholderCount; i++ {
		n := (i % 8) + 1
		out = append(out, AdPlaceholder{
			PosterURL: fmt.Sprintf("%s%d.svg", placeholderPosterPrefix, n),
			Label:     DefaultAdSlotLabel + " " + strconv.Itoa(i),
		})
	}
	return out
}

// Render executes the kanju theme 404 page template into w.
func Render(w io.Writer, p Page) error {
	return notFoundTmpl.Execute(w, p)
}
