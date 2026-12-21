// Package artindex renders the default theme 文章/小说频道首页（`/art`，
// v11 `Art::index()`，default/html/art/index.twig）as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 (theme/default/html/art/index.twig + widget/art_box.twig):
// the first screen — document shell, SEO metadata (arti_name/arti_key/arti_des
// resolved by the server into Title/Keywords/Description), the 小说快捷入口
// dock, the 分类 chip nav (type_items) or the 进入分类筛选 exit link
// (type_root), the 热门榜 rank list (hot_items) and the 最新小说 grid
// (latest_items with pic) + artlist rows (latest_items without pic) — is fully
// server-rendered. The v11 `novel_filter` progressive filter, `lazyload`/`data-original`
// deferred covers, `data-channel-type-exit` telemetry and the pager jump box are
// progressive enhancement driven by JavaScript and are intentionally absent
// here so the first screen stays readable and navigable without JavaScript.
//
// The channel home has no pager in v11: the twig template never renders
// pagination (`pagination` is not passed by Art::index), so this slice renders
// no pager. The item URL (url_art), cover URL (img_url), category URL
// (url_type) and SEO title/keywords/description are all resolved by the server;
// this package only renders the values it receives.
package artindex

import (
	"embed"
	"html/template"
	"io"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed art_index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "art_index.html"))

// Page is the typed model for the default theme 文章/小说频道首页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is site.name, the <title> suffix and header brand link text.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11:
	// arti_name - site.name, where arti_name = seos.arti_name ?: maccms.seo.art.name).
	Title string `json:"title,omitempty"`
	// Keywords is the SEO meta keywords (v11 `_ak,{site.name}`).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description (v11 `_ad,{site.name}`).
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, fixed literal /art).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// TypeRoot is the first top-level art category (v11 type_root, mid = 2). It
	// drives the 进入分类筛选 exit link and the 更多 links; nil means the
	// channel has no type to filter into.
	TypeRoot *TypeLink `json:"type_root,omitempty"`
	// TypeItems are the category chips (v11 type_items, at most 16).
	TypeItems []TypeLink `json:"type_items,omitempty"`
	// HotItems is the 热门榜 rank list (v11 hot_items, order hits_week, ≤10).
	HotItems []ArtItem `json:"hot_items,omitempty"`
	// LatestItems is the 最新小说 list (v11 latest_items, order time, ≤20).
	LatestItems []ArtItem `json:"latest_items,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// TypeLink is one category link in the channel nav (v11 type_items/type_root).
// URL is resolved server-side via url_type({en}).
type TypeLink struct {
	// ID is the category id.
	ID int64 `json:"id,omitempty"`
	// En is the category url alias (v11 type.en).
	En string `json:"en,omitempty"`
	// Name is the category display name (v11 type.name).
	Name string `json:"name,omitempty"`
	// URL is the resolved category page link (v11 url_type({en: type.en})).
	URL string `json:"url,omitempty"`
}

// ArtItem is one article/novel entry. It reuses the shared ssr/internal/page.Item
// model (Title = the article name, URL = the url_art link) and adds the fields
// the v11 art_box/rank/grid cards need.
type ArtItem struct {
	page.Item
	// Pic is the cover image URL (v11 item.pic|img_url). Empty means the entry
	// has no cover and renders as a text row (art_box) instead of a grid card.
	Pic string `json:"pic,omitempty"`
	// Author is the article author (v11 item.author).
	Author string `json:"author,omitempty"`
	// Remarks is the status text (v11 item.remarks, e.g. 完结/连载中).
	Remarks string `json:"remarks,omitempty"`
	// Blurb is the article summary (v11 item.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Hits is the read count (v11 item.hits).
	Hits int64 `json:"hits,omitempty"`
	// UpdatedAt is the pre-formatted update time (v11 friendly_date_i18n).
	UpdatedAt string `json:"updated_at,omitempty"`
}

// HasPic reports whether the entry has a cover (v11 item.pic is non-empty).
func (a ArtItem) HasPic() bool { return a.Pic != "" }

// Subtitle returns the rank/grid card subtitle (v11
// `item.author|default(item.remarks|default('小说'))`).
func (a ArtItem) Subtitle() string {
	if a.Author != "" {
		return a.Author
	}
	if a.Remarks != "" {
		return a.Remarks
	}
	return "小说"
}

// IsEnded reports whether the status marks the entry as finished (v11 art_box
// `_ended = _remarks and ('完结' in _remarks)`).
func (a ArtItem) IsEnded() bool { return strings.Contains(a.Remarks, "完结") }

// RankAt returns the 1-based rank for the hot item at slice index i (v11
// `loop.index` in the rank loop).
func (p Page) RankAt(i int) int { return i + 1 }

// HasFilterLink reports whether the type_root exit/更多 link renders.
func (p Page) HasFilterLink() bool { return p.TypeRoot != nil }

// Render executes the default theme 文章/小说频道首页 template into w.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
