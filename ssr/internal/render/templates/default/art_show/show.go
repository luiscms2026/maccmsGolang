// Package artshow renders the default theme's /art/show page — the site-wide
// article filter list (全站文章筛选列表, v10 `art/show`, issue #1563) — as a
// server-side, JavaScript-free first screen.
//
// Faithful to v11 (theme/default/html/art/show.twig): that template extends
// type/index.twig's mid == 2 (article) branch — the same list, filter and
// pager, only the title changes to the article channel SEO name (v11
// `_seos.arti_name` falling back to `maccms.seo.art.name`, plus the `第N页`
// suffix on page > 1 and the ` - site.name` suffix). The data is a virtual
// category row (type id=0, mid=2, empty name/en/seo_*, see v11
// ModuleShow::channelTypeRow) with the same channel fields; `items` is the
// article list (v11 ArtPublicService::list) rendered through the
// widget/type_art.twig -> widget/art_box.twig row shape.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and a same-package Render entrypoint, so it does
// not invent a parallel item type or touch the shared render registry.
//
// The full v11 channel page also ships a JS-driven filter drawer, sort bar,
// tag wall, lazy-loaded covers and paging-jump scripts. Those are progressive
// enhancement and are intentionally absent here: the first screen (title, SEO
// metadata, the article channel heading, the server-rendered article row list
// and the no-JS pager) stays readable without any <script>, and every model
// field is escaped contextually by html/template.
//
// The directory is named "default/html-art-show-twig" (mirroring the theme id
// and page id); "default" is a Go reserved keyword, so the package is named
// artshow (the sibling art_read slice uses artread, vod_show uses vodshow).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. render.Render 的 embed 通配（internal/render/render.go 中
//     `//go:embed templates/*.html`）目前不递归 `templates/default/*`，
//     因此本模板尚未进入受信模板集，`render.Render` 查不到它。
//  2. 前台内部页面 API 命中 /art/show（及 /:lang/art/show）的 "miss" 时，须
//     返回本包的 ShowPage 形状（title/description/keywords/canonical +
//     type_name/total/page/total_pages + items/prev/next），并由整合人把该
//     页型分派到本包 Render；page.Model 当前只有 title/description/canonical/
//     robots/data，不含 keywords/type_name 与文章条目字段（blurb/author/
//     remarks/hits/updated_at/pic），故本页需扩展契约后才能由 render.Render
//     直接覆盖。
//
// 本包测试用与 render 相同的 ParseFS 基名语义加载模板，锁定输出契约；
// 接线完成后即可由整合人把本包 Render 接入页面分派（无需改动本包）。
package artshow

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed show.html
var showFS embed.FS

var showTmpl = template.Must(template.ParseFS(showFS, "show.html"))

// ShowPage is the typed model for the default theme /art/show first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type ShowPage struct {
	// SiteName is site.name, the <title> suffix and the fallback brand text.
	SiteName string `json:"site_name,omitempty"`
	// Title is the pre-resolved document <title> (v11: arti_name ?: seo.art.name
	// + optional "第N页" + " - site.name"); empty falls back to TitleOr().
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 _seos.arti_des).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 _seos.arti_key).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /art/show or
	// /:lang/art/show).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// TypeName is the article channel SEO name (v11
	// `_seos.arti_name|default('') ?: maccms.seo.art.name`), rendered as the
	// visible page heading. Empty falls back to 小说.
	TypeName string `json:"type_name,omitempty"`
	// Total is the matched article count (v11 pagination.total).
	Total int64 `json:"total,omitempty"`
	// Page is the current 1-based page number (v11 pagination.page).
	Page int `json:"page,omitempty"`
	// TotalPages is the total page count (v11 pagination.total_pages).
	TotalPages int `json:"total_pages,omitempty"`

	// Items is the server-rendered article list (v11 items via type_art/art_box).
	Items []ArtItem `json:"items,omitempty"`
	// Prev is the previous-page href (v11 type_paging prev).
	Prev string `json:"prev,omitempty"`
	// Next is the next-page href (v11 type_paging next).
	Next string `json:"next,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates item).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// ArtItem is one article row in the /art/show list. It re-declares the render
// half of the v11 art_box.twig row shape: name (Title), the pre-resolved
// url_art link (URL), the optional cover (Pic), the summary (Blurb), the serial
// status (Remarks), the author, the read count (Hits) and the pre-formatted
// update time (UpdatedAt).
type ArtItem struct {
	// Title is the article name (v11 item.name).
	Title string `json:"title"`
	// URL is the resolved detail link (v11 url_art(item.id)).
	URL string `json:"url"`
	// Pic is the cover image URL (v11 item.pic|img_url). Empty means the row
	// renders without a cover (v11 art_box no_artpic).
	Pic string `json:"pic,omitempty"`
	// Blurb is the article summary (v11 item.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Remarks is the serial status text (v11 item.remarks, e.g. 完结/连载中).
	Remarks string `json:"remarks,omitempty"`
	// Author is the article author (v11 item.author).
	Author string `json:"author,omitempty"`
	// Hits is the read count (v11 item.hits).
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted update time (v11 friendly_date_i18n).
	UpdatedAt string `json:"updated_at,omitempty"`
}

// HasPic reports whether the row renders a cover image (v11 art_box
// `_pic` non-empty).
func (a ArtItem) HasPic() bool { return a.Pic != "" }

// Ended reports whether the serial status marks the article as finished
// (v11 art_box `_ended = _remarks and ('完结' in _remarks)`).
func (a ArtItem) Ended() bool {
	return a.Remarks != "" && strings.Contains(a.Remarks, "完结")
}

// CurrentPage returns the resolved 1-based page number, treating any value
// less than 1 (unset/zero) as page 1, matching v11's `pagination.page ?? 1`.
func (p ShowPage) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// Heading returns the visible page heading: the resolved article channel SEO
// name (TypeName), falling back to 小说 (v11 maccms.seo.art.name default).
func (p ShowPage) Heading() string {
	if p.TypeName != "" {
		return p.TypeName
	}
	return "小说"
}

// TitleOr returns the document <title>: the pre-resolved Title when set, else
// the v11 title block rebuilt from the channel name + optional 第N页 suffix +
// site name, so a missing component never leaves a dangling separator.
func (p ShowPage) TitleOr() string {
	if p.Title != "" {
		return p.Title
	}
	parts := make([]string, 0, 3)
	parts = append(parts, p.Heading())
	if p.CurrentPage() > 1 {
		parts = append(parts, "第"+strconv.Itoa(p.CurrentPage())+"页")
	}
	if p.SiteName != "" {
		parts = append(parts, p.SiteName)
	}
	return strings.Join(parts, " - ")
}

// Render executes the default theme /art/show template into w.
func Render(w io.Writer, p ShowPage) error {
	return showTmpl.Execute(w, p)
}
