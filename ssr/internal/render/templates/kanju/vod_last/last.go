// Package vodlast renders the kanju (看剧) theme 全站最近更新页 (`/vod/last`,
// v11 `Vod::last()` at app/web/controller/Vod.php:407, theme
// kanju/html/vod/last.twig) as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/kanju/html/vod/last.twig + _generic/list.twig +
// widget/content_card.twig): the document shell, SEO metadata (title =
// "视频 - site.name" via `T.t('pt_vod', lang)`, site-level keywords/description,
// canonical /vod/last with hreflang alternates), the header bar / h1 title, the
// type-grouped sections and the server-rendered content-card grid are all
// rendered server-side. The page has no pagination and accepts no query
// parameters (v11 last() passes an empty allowedQueryKeys), so this slice
// renders no pager and no filter chips.
//
// v11 差异说明（B02 要求单列，不静默改写）：v11 的 kanju/html/vod/last.twig 是
// 一个 3 行占位模板，仅 `extends _generic/list.twig` 并设 `page_title =
// T.t('pt_vod', lang)`，既不消费控制器下发的 `last_groups`，也没有独立的分组
// 版面；因此 v11 下 kanju 主题的 /vod/last 实际只会渲染「视频」标题 + 空列表。
// default（`theme_lang('title_vod_last','最近更新')` + 分组 `last_groups`）与
// lulu（「最新视频」+ 扁平化 `last_groups`）都消费了 `last_groups`。本切片按
// 跨主题共享的 `Vod::last()` 控制器契约复现分组「最近更新」内容（每组一个顶级
// 影片分类 + 该分类下按更新时间倒序的卡片），并沿用 kanju 的 k-page/k-lcard
// 设计语言与 `pt_vod`（「视频」）标题，避免把 v11 的占位空列表当作可交付行为。
//
// The v11 shell's theme toggle, i18n-routing inline scripts and htmx
// infinite-scroll payloads are progressive enhancement (Alpine.js in the Go
// rewrite, D1b) and are intentionally absent here so the first screen stays
// readable and navigable without any <script>. The `data-k-*` attributes are
// inert markup hooks, not executable JavaScript.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and a same-package Render entrypoint.
// Every field that reaches the browser is escaped contextually by html/template.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/kanju/vod_last/*`，
//     因此本模板尚未进入受信模板集，`render.Render` 查不到它。
//  2. 前台内部页面 API 命中 /vod/last 的 "miss" 时，须返回本包的 LastPage
//     形状（site_name/title/keywords/description/canonical/robots/lang/
//     alternates/groups/empty_text 及可选的 error），并由整合人把该页型分派
//     到本包 Render；page.Model 当前只有 title/description/canonical/robots/
//     data，不含 keywords/alternates/groups，故本页需扩展契约后才能由
//     render.Render 直接覆盖。
//  3. `/vod/last` 与 `/:lang/vod/last` 的路由/注册/菜单接线不属本卡
//     （卡面禁止改公共注册）。
//  4. Alpine.js 运行时资产（主题静态资源管线）与 shell 级交互（主题切换、
//     侧栏、htmx 导航）由整合人接线；本切片只渲染无 JS 首屏与 data-k-* 钩子。
package vodlast

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed last.html
var lastFS embed.FS

// lastTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "last.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/kanju/vod_last/*.html.
var lastTmpl = template.Must(template.ParseFS(lastFS, "last.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is T.t('pt_vod', 'zh-Hans') — the v11 kanju page_title for
	// the /vod/last page (theme/kanju/html/vod/last.twig). It is the generic
	// 「视频」 label, not a 「最近更新」 label; this is a v11 kanju-theme
	// discrepancy documented in the package comment.
	DefaultTitle = "视频"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (暂无内容).
	DefaultEmptyText = "暂无内容"
	// DefaultErrorText is the controlled page error placeholder used when the
	// internal page API surfaces a content load failure.
	DefaultErrorText = "加载失败，请稍后重试"
	// DefaultSectionPrefix is the v11 grouped-section heading prefix
	// (theme/default/html/vod/last.twig renders 「最新」 + category name).
	DefaultSectionPrefix = "最新"
	// DefaultMoreText is the v11 grouped-section "更多" category link label.
	DefaultMoreText = "更多"
	// PlaceholderPoster is the server-rendered poster placeholder. v11 uses
	// `asset('images/placeholder/poster-1.svg')`; the SSR process does not
	// resolve theme asset packs, so it emits the stable static path.
	PlaceholderPoster = "/static/images/placeholder/poster-1.svg"
)

// LastPage is the typed model for the kanju 最近更新页 first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type LastPage struct {
	// SiteName is site.name — the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 「视频 - site.name」).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 site-level keywords fallback).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 site-level description
	// fallback; this page has no item/type-specific SEO text).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, fixed literal
	// /vod/last or /{lang}/vod/last).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Error, when non-empty, renders the error state instead of the groups
	// (the internal page API surfaces a content load failure as a controlled
	// page error rather than a bare 5xx).
	Error string `json:"error,omitempty"`
	// Groups are the type-grouped latest sections (v11 last_groups), one per
	// visible top-level movie category (or a single all-site fallback group
	// with Type.ID == 0).
	Groups []Group `json:"groups,omitempty"`
	// EmptyText overrides the empty-list placeholder.
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Group is one type-grouped latest section (v11 last_groups[] entry):
// {type: {id, name, en}, items: [...]}.
type Group struct {
	// Type is the section's top-level movie category.
	Type TypeLink `json:"type"`
	// Items is the server-rendered content-card grid for this section.
	Items []Item `json:"items,omitempty"`
}

// TypeLink is one movie category link (v11 group.type {id, name, en}). Href,
// when set by the internal page API, overrides the factory-default url_type
// address derived from En.
type TypeLink struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	En   string `json:"en,omitempty"`
	Href string `json:"href,omitempty"`
}

// Item is one content card (v11 content_card.twig fed by the list-item shape).
// Faithful to the kanju card: name/pic/remarks/sub/blurb are resolved strings
// (name_fallback is the only fallback flag, not a display value); the card link
// falls back to url_play(id,1,1) and the meta line derives "year · area".
type Item struct {
	// ID is the content id; used to derive the factory-default url_play link.
	ID int64 `json:"id,omitempty"`
	// URL, when non-empty, takes precedence over the id-derived link.
	URL string `json:"url,omitempty"`
	// Name is the resolved display name (v11 name).
	Name string `json:"name,omitempty"`
	// NameFallback is the name fallback (v11 name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// Pic / PicThumb are the cover image and thumbnail fallback.
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner status text (v11 remarks, e.g. 更新至第12集).
	Remarks string `json:"remarks,omitempty"`
	// Sub / Blurb are the subtitle line candidates (v11 sub/blurb).
	Sub   string `json:"sub,omitempty"`
	Blurb string `json:"blurb,omitempty"`
	// Year / Area derive the "year · area" meta line.
	Year int    `json:"year,omitempty"`
	Area string `json:"area,omitempty"`

	// TypeIsVipExclusive / VodPointsPlay / VodPoints are the lock-badge inputs
	// (v11 type_is_vip_exclusive / vod_points_play / vod_points).
	TypeIsVipExclusive bool `json:"type_is_vip_exclusive,omitempty"`
	VodPointsPlay      int  `json:"vod_points_play,omitempty"`
	VodPoints          int  `json:"vod_points,omitempty"`

	// CoverW/CoverH, when both > 0, render the poster aspect-ratio style
	// (v11 cover.style_attr from mac_type_cover). The SSR process cannot read
	// type cover config, so these are resolved upstream and default to no style.
	CoverW int `json:"cover_w,omitempty"`
	CoverH int `json:"cover_h,omitempty"`
}

// Render executes the kanju 最近更新页 template into w.
func Render(w io.Writer, p LastPage) error {
	return lastTmpl.Execute(w, p)
}

// TitleOr returns Title, falling back to DefaultTitle.
func (p LastPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	return DefaultTitle
}

// LangOr returns Lang, falling back to DefaultLang.
func (p LastPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return DefaultLang
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p LastPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// ErrorOr returns Error, falling back to DefaultErrorText.
func (p LastPage) ErrorOr() string {
	if p.Error != "" {
		return p.Error
	}
	return DefaultErrorText
}

// HasError reports whether the page must render the error state.
func (p LastPage) HasError() bool { return p.Error != "" }

// MoreText returns the section "更多" link label (v11 pc_more).
func (p LastPage) MoreText() string { return DefaultMoreText }

// HasGroups reports whether at least one type group is present.
func (p LastPage) HasGroups() bool { return len(p.Groups) > 0 }

// DocumentTitle returns the <title> text: "{{title}} - {{site.name}}" (v11
// block title). When SiteName is empty only the title is returned.
func (p LastPage) DocumentTitle() string {
	t := p.TitleOr()
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// TypeHref returns the section's "更多" category link: the API-resolved Href,
// else the factory-default url_type({en}) address when En is non-empty, else
// "#". A group with Type.ID == 0 (the all-site fallback) renders no link.
func (g Group) TypeHref() string {
	if g.Type.Href != "" {
		return g.Type.Href
	}
	if g.Type.En != "" {
		return "/type/" + g.Type.En + ".html"
	}
	return "#"
}

// SectionTitle returns the section heading: 「最新」 + category name (v11
// default last.twig renders 「最新」 + name; the kanju page uses the same
// grouped model).
func (g Group) SectionTitle() string {
	return DefaultSectionPrefix + g.Type.Name
}

// NameValue resolves the card name (v11 name|default(name_fallback)).
func (it Item) NameValue() string { return firstNonEmpty(it.Name, it.NameFallback) }

// PicValue resolves the poster image (v11 pic|default(pic_thumb)).
func (it Item) PicValue() string { return firstNonEmpty(it.Pic, it.PicThumb) }

// Placeholder returns the built-in poster placeholder path used when an item
// has no cover image.
func (it Item) Placeholder() string { return PlaceholderPoster }

// SubValue resolves the card meta line per content_card.twig: use sub/blurb,
// or derive "year · area" / year / area when sub is empty or equals the name.
func (it Item) SubValue() string {
	s := firstNonEmpty(it.Sub, it.Blurb)
	if s == "" || s == it.NameValue() {
		switch {
		case it.Year != 0 && it.Area != "":
			return strconv.Itoa(it.Year) + " · " + it.Area
		case it.Year != 0:
			return strconv.Itoa(it.Year)
		case it.Area != "":
			return it.Area
		default:
			return ""
		}
	}
	return s
}

// CardHref returns the card target per content_card.twig for the vod module:
// explicit URL → url_play(id,1,1) → "#".
func (it Item) CardHref() string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID > 0 {
		return "/play/" + strconv.FormatInt(it.ID, 10) + "/1/1.html"
	}
	return "#"
}

// CoinPrice returns the coin/points price badge value (v11 vod_points_play
// falling back to vod_points).
func (it Item) CoinPrice() int {
	if it.VodPointsPlay > 0 {
		return it.VodPointsPlay
	}
	return it.VodPoints
}

// HasVip reports the vip-exclusive lock (v11 type_is_vip_exclusive).
func (it Item) HasVip() bool { return it.TypeIsVipExclusive }

// Locked reports whether any lock badge renders (v11 vip exclusive or coins).
func (it Item) Locked() bool { return it.HasVip() || it.CoinPrice() > 0 }

// HasCoverStyle reports whether the poster aspect-ratio style renders (both
// dimensions positive).
func (it Item) HasCoverStyle() bool { return it.CoverW > 0 && it.CoverH > 0 }

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
