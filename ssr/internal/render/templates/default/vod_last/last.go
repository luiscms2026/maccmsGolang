// Package vodlast renders the default theme 全站最近更新页 (`/vod/last`,
// v11 `Vod::last()` at app/web/controller/Vod.php:407, theme
// default/html/vod/last.twig) as a server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/default/html/vod/last.twig + widget/vod_box.twig +
// widget/poster_type_slot.twig): the document shell, SEO metadata
// (title = "最近更新 - site.name", static keywords "最近更新,最新影片,最新上映",
// description "site.name 全站最近更新影片列表", canonical /vod/last with
// hreflang alternates), the type-grouped sections (each top-level movie
// category with its own "最新" heading, poster direction class/style and a
// "更多" link to url_type) and the server-rendered poster card grid (cover,
// remarks badge, serial status badge, name link, subtitle) are all rendered
// server-side. The page has no pagination and accepts no query parameters
// (v11 last() passes an empty allowedQueryKeys), so this slice renders no
// pager.
//
// The v11 last-vod.js script (lazy-loading, tab interactions) is progressive
// enhancement and is intentionally absent here, so the first screen stays
// readable and navigable without any <script>. The base layout header/footer
// chrome is likewise out of scope for this self-contained slice.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and a same-package Render entrypoint. It
// reuses the shared first-screen list model (page.Item) for the card name/link
// pair so it does not invent a parallel item type. Every field that reaches
// the browser is escaped contextually by html/template.
//
// The directory is named "default/vod_last" (mirroring the theme id and page
// id), but "default" is a Go reserved keyword, so the package is named vodlast
// (mirroring the sibling default/vod_show package vodshow).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/vod_last/*`，
//     因此本模板尚未进入受信模板集，`render.Render` 查不到它。
//  2. 前台内部页面 API 命中 /vod/last 的 "miss" 时，须返回本包的 LastPage
//     形状（site_name/title/keywords/description/canonical/robots/lang/
//     alternates/groups/empty_text 及可选的 error），并由整合人把该页型分派
//     到本包 Render；page.Model 当前只有 title/description/canonical/robots/
//     data，不含 keywords/alternates/groups，故本页需扩展契约后才能由
//     render.Render 直接覆盖。
//  3. `/vod/last` 与 `/:lang/vod/last` 的路由/注册/菜单接线不属本卡
//     （卡面禁止改公共注册）。
package vodlast

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed last.html
var lastFS embed.FS

var lastTmpl = template.Must(template.ParseFS(lastFS, "last.html"))

// Defaults mirroring the v11 factory configuration (zh-Hans first).
const (
	// DefaultTitle is theme_lang('title_vod_last', '最近更新') — the v11
	// document <title> head segment for the 最近更新 page.
	DefaultTitle = "最近更新"
	// DefaultKeywords is the v11 static meta keywords for this page.
	DefaultKeywords = "最近更新,最新影片,最新上映"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder.
	DefaultEmptyText = "暂无内容~~"
	// DefaultErrorText is the v11 channel error placeholder
	// (mac-catalog-show__error, string_load_err).
	DefaultErrorText = "加载失败，请稍后重试"
	// DefaultPosterClass is the v11 poster_type_slot default orientation class
	// (mac_type_cover 未配置时 orient 回落 'v').
	DefaultPosterClass = "mac-poster--v"
)

// LastPage is the typed model for the default theme 最近更新页 first screen.
type LastPage struct {
	// SiteName is site.name — the <title> suffix and the description source.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 最近更新 - site.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 static 最近更新,最新影片,最新上映).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 site.name 全站最近更新影片列表).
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
	// (v11 mac-catalog-show__error; the internal page API surfaces a load
	// failure as a controlled page error rather than a bare 5xx).
	Error string `json:"error,omitempty"`
	// Groups are the type-grouped latest sections (v11 last_groups), one per
	// visible top-level movie category.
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
// {type: {id, name, en}, items: [...]}, plus the resolved poster direction
// class/style (v11 poster_type_slot poster_class/poster_style).
type Group struct {
	// Type is the section's top-level movie category.
	Type TypeLink `json:"type"`
	// PosterClass is the cover direction class (mac-poster--v / mac-poster--h);
	// empty defaults to mac-poster--v.
	PosterClass string `json:"poster_class,omitempty"`
	// PosterStyle is the optional --tpl-poster-* CSS override (v11
	// poster_type_slot poster_style).
	PosterStyle string `json:"poster_style,omitempty"`
	// Items is the server-rendered poster card grid for this section.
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

// Item is one poster card (v11 vod_box.twig, mid=1). It reuses the shared
// ssr/internal/page.Item model (Title = movie name, URL = the resolved
// url_vod/url_play link) and adds the fields the v11 vod_box card needs.
type Item struct {
	page.Item
	// ID is the movie id (v11 item.id), used to derive the factory-default
	// url_vod address when the API-supplied URL is empty.
	ID int64 `json:"id,omitempty"`
	// Pic is the cover image URL (v11 item.pic|img_url).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 item.pic_thumb|img_url).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the corner status text (v11 item.remarks, e.g. 更新至第12集).
	Remarks string `json:"remarks,omitempty"`
	// Sub is the subtitle line (v11 item.sub).
	Sub string `json:"sub,omitempty"`
	// IsEnd is the serial status flag (v11 item.is_end, 1 = 已完结).
	IsEnd int `json:"is_end,omitempty"`
}

// Render executes the default theme 最近更新页 template into w.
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

// HasGroups reports whether at least one type group is present.
func (p LastPage) HasGroups() bool { return len(p.Groups) > 0 }

// TypeHref returns the "更多" category link: the API-resolved Href, else the
// factory-default url_type({en}) address when En is non-empty, else "#".
func (g Group) TypeHref() string {
	if g.Type.Href != "" {
		return g.Type.Href
	}
	if g.Type.En != "" {
		return "/type/" + g.Type.En + ".html"
	}
	return "#"
}

// PosterClassOr returns the cover direction class, defaulting to
// mac-poster--v (v11 poster_type_slot fallback).
func (g Group) PosterClassOr() string {
	if g.PosterClass != "" {
		return g.PosterClass
	}
	return DefaultPosterClass
}

// Poster returns Pic or PicThumb (v11 `item.pic_thumb|default(item.pic)`).
func (it Item) Poster() string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// IsEnded reports whether the serial status badge marks the movie as finished
// (v11 vod_box `_is_end = item.is_end == 1`).
func (it Item) IsEnded() bool { return it.IsEnd == 1 }

// CardHref returns the card target (v11 vod_box mid=1:
// theme('playlink').btn ? url_play(id,1,1) : url_vod(id)). The internal page
// API supplies the resolved URL; when absent the factory-default url_vod
// address (/vod/{id}.html, matching the v11 default playlink.btn=false) is
// derived from ID, else "#".
func (it Item) CardHref() string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID > 0 {
		return "/vod/" + strconv.FormatInt(it.ID, 10) + ".html"
	}
	return "#"
}

// Subtitle returns the card subtitle (v11 vod_box: item.sub, else
// item.remarks, else 暂无).
func (it Item) Subtitle() string {
	if it.Sub != "" {
		return it.Sub
	}
	if it.Remarks != "" {
		return it.Remarks
	}
	return "暂无"
}
