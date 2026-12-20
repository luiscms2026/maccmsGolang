// Package short_drama_index renders the kanju (看剧) theme short-drama vertical
// feed landing page (theme/kanju/html/short_drama/index.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model against
// templates/*.html); that dispatch-by-theme wiring is pending integration
// (待联调).
//
// Faithful to v11 (theme/kanju/html/short_drama/index.twig): the empty state, the
// vertical `.k-short` shell (data-k-short / data-index="0" / data-total /
// --sd-dbl-w / data-k-asset-base / data-feed-url / data-feed-cursor), one slide
// per feed item, the PC "接下来" (up-next) cover list and the prev/next switch are
// all rendered server-side. The progressive-enhancement hooks (data-k-*) are
// emitted as inert attributes that Alpine.js/htmx consume later, so the first
// screen stays readable and navigable without JavaScript.
//
// 关键对齐点（与 v11 逐字核对）：
//   - 幻灯片与「查看更多」链接使用不同的 href 回退：v11
//     `data-href="{{ it.href|default('/short-drama/' ~ (it.id|default(0))) }}"`
//     默认 id=0，而「查看更多」
//     `href="{{ it.href|default('/short-drama/' ~ (it.id|default(1))) }}"`
//     默认 id=1，见 Item.SlideHref / Item.MoreHref。
//   - `data-vod-id="{{ it.vod_id|default(it.id|default(0)) }}"`：非零 vod_id 优先，
//     否则回退 id，见 Item.VodIDOr。
//   - 封面图 `_pic = it.poster_url|default(it.pic|default(""))`，空时回退内置占位
//     海报，见 Item.Poster / Item.Src。
//   - 「接下来」列表 `items|slice(1, 8)`（下标 1 起、最多 8 条），按钮
//     `data-k-short-goto="{{ loop.index }}"` 为 1 基序（非 0 基），见 Page.Next。
//   - `<video>` 的 `playsinline webkit-playsinline` 为无值布尔属性，原样输出。
//
// 与 v11 的已登记差异（待联调）：
//  1. render.Render 的 embed 通配（internal/render/render.go `//go:embed
//     templates/*.html`）不递归 templates/kanju/html-short_drama-index-twig/*.html，
//     本模板尚未进入受信模板集。
//  2. 内部页面 API 需在 kanju 主题命中 /short-drama 时返回本包 Page 模型 JSON
//     （含 site_name/items/next_cursor/…），并按主题分发到本包 Render。
//  3. v11 的 `theme_ads`（slot=vod_r）侧边栏广告依赖主题配置与 ad_code_html()，
//     SSR 页面模型不含广告数据，未渲染（与同类组件取舍一致）。
//  4. 文案固定 zh-Hans（「接下来」「播放」「全屏」「片单」「查看更多」等），
//     `T.t('short_next_up', lang)` 的多语言由控制器注入 lang，本包未接 i18n。
//  5. 右侧浮层对联宽度 `_dbl_w = theme('ads').double.w|default('160px')` 只作为
//     Page.DoubleAdWidth 字段传入，默认 160px。
//  6. `data-href` 等以 -href/-src/-url/-action 结尾的 data-* 属性在 Go
//     html/template 中按 URL 上下文过滤（javascript: → #ZgotmplZ），而 v11 仅
//     `e('html_attr')`（不滤 URL）；属安全增强，不影响正常 href 输出。
package short_drama_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
)

//go:embed index.html
var tmplFS embed.FS

// Asset / URL constants for the kanju theme (v11 asset() + page_css block)。
// The two stylesheet URLs, the JS asset base, the feed URL and the "接下来"
// label are rendered as literals in index.html (faithful to v11); the poster
// placeholder, default lang, default ad width and short-drama URL format are
// referenced by the resolution helpers below.
const (
	// placeholderPoster is the built-in poster fallback
	// (v11 asset('images/placeholder/poster-1.svg')).
	placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultDoubleAdWidth is theme('ads').double.w|default('160px').
	defaultDoubleAdWidth = "160px"
	// shortDramaHrefFmt is the v11 fallback short-drama detail URL
	// ('/short-drama/' ~ id).
	shortDramaHrefFmt = "/short-drama/%d"
)

var indexTmpl = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"inc": func(i int) int { return i + 1 },
}).ParseFS(tmplFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one short-drama feed card (v11 index.twig `it`, mapped by
// ShortDramaFeedService::mapFeedItems).
type Item struct {
	// ID is the vod id (v11 it.id).
	ID int64 `json:"id,omitempty"`
	// VodID is the vod_id (v11 it.vod_id), used for data-vod-id.
	VodID int64 `json:"vod_id,omitempty"`
	// Title is the card title (v11 it.title).
	Title string `json:"title,omitempty"`
	// PosterURL is the resolved poster (v11 it.poster_url).
	PosterURL string `json:"poster_url,omitempty"`
	// Pic is the raw poster (v11 it.pic), fallback after PosterURL.
	Pic string `json:"pic,omitempty"`
	// Ep is the episode/remark line (v11 it.ep).
	Ep string `json:"ep,omitempty"`
	// Heat is the hit count (v11 it.heat).
	Heat int64 `json:"heat,omitempty"`
	// CommentCount is the comment count (v11 it.comment_count).
	CommentCount int64 `json:"comment_count,omitempty"`
	// Href is the explicit short-drama detail URL (v11 it.href).
	Href string `json:"href,omitempty"`
}

// VodIDOr resolves data-vod-id exactly as v11
// `it.vod_id|default(it.id|default(0))`: a non-zero vod_id wins, otherwise the
// id, otherwise 0.
func (it Item) VodIDOr() int64 {
	if it.VodID != 0 {
		return it.VodID
	}
	return it.ID
}

// Poster resolves the poster URL (v11 `_pic = it.poster_url|default(it.pic|default(""))`).
func (it Item) Poster() string {
	if it.PosterURL != "" {
		return it.PosterURL
	}
	return it.Pic
}

// Src resolves the displayable poster (v11 `_src = _pic != "" ? _pic : _ph`),
// falling back to the built-in placeholder poster.
func (it Item) Src() string {
	if p := it.Poster(); p != "" {
		return p
	}
	return placeholderPoster
}

// SlideHref resolves the slide data-href exactly as v11
// `it.href|default('/short-drama/' ~ (it.id|default(0)))`: explicit href wins,
// otherwise /short-drama/{id} with id defaulting to 0.
func (it Item) SlideHref() string {
	if it.Href != "" {
		return it.Href
	}
	return fmt.Sprintf(shortDramaHrefFmt, it.ID)
}

// MoreHref resolves the "查看更多" link exactly as v11
// `it.href|default('/short-drama/' ~ (it.id|default(1)))`: explicit href wins,
// otherwise /short-drama/{id} with id defaulting to 1 (not 0).
func (it Item) MoreHref() string {
	if it.Href != "" {
		return it.Href
	}
	id := it.ID
	if id == 0 {
		id = 1
	}
	return fmt.Sprintf(shortDramaHrefFmt, id)
}

// Page is the typed model for the kanju short-drama feed first screen. Every
// field that reaches the browser is escaped contextually by html/template;
// unsafe URL schemes are neutralized in href/src/style-url contexts.
type Page struct {
	// SiteName is the brand/site name (v11 site.name), used as the <title>
	// suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty it is derived as
	// "短剧 - {site.name}" (v11 `{% block title %}`).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Alternates are the hreflang alternates for every enabled language (v11
	// page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
	// Items are the short-drama feed cards (v11 items, default []).
	Items []Item `json:"items,omitempty"`
	// NextCursor is the feed cursor for the next page (v11 next_cursor).
	NextCursor string `json:"next_cursor,omitempty"`
	// DoubleAdWidth is the right-side floating ad width (v11
	// theme('ads').double.w, default "160px"), rendered into --sd-dbl-w.
	DoubleAdWidth string `json:"double_ad_width,omitempty"`
}

// TitleOr resolves the document <title>: explicit Title wins, otherwise
// "短剧 - {site.name}" (v11 title block), then "短剧".
func (p Page) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return "短剧 - " + p.SiteName
	}
	return "短剧"
}

// LangOr resolves the html lang attribute, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// HasItems reports whether any feed items are present.
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// ItemCount returns the rendered item count (v11 `items|length`).
func (p Page) ItemCount() int { return len(p.Items) }

// Next returns the PC up-next cover list (v11 `items|slice(1, 8)`: start at
// index 1, at most 8 items).
func (p Page) Next() []Item {
	if len(p.Items) <= 1 {
		return nil
	}
	end := len(p.Items)
	if end > 9 {
		end = 9
	}
	return p.Items[1:end]
}

// HasNext reports whether the up-next list is non-empty (v11
// `{% if _next|length == 0 %} hidden{% endif %}`).
func (p Page) HasNext() bool { return len(p.Next()) > 0 }

// DoubleAdWidthOr resolves the --sd-dbl-w width, defaulting to "160px".
func (p Page) DoubleAdWidthOr() string {
	if p.DoubleAdWidth != "" {
		return p.DoubleAdWidth
	}
	return defaultDoubleAdWidth
}

// Render executes the kanju short-drama feed template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
