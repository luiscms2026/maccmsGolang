// Package vodlast renders the lulu (噜噜视频) theme 最新视频 page
// (/vod/last, v11 Vod::last() at app/web/controller/Vod.php:407, theme
// lulu/html/vod/last.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/lulu/html/vod/last.twig + widget/latest_video_card.twig
// + widget/latest_inserted_ad.twig + widget/browse_pager.twig): the first
// screen (back bar, page title, top ad carousel, the server-rendered flat card
// grid, inserted ads at positions 12/24 and the pager) is fully
// server-rendered. The v11 inline scripts (theme toggle, carousel rotation,
// pager jump input, htmx) are progressive enhancement (Alpine.js in the Go
// rewrite, D1b) and are intentionally absent here so the first screen stays
// readable and navigable without any <script>. The `data-k-*` attributes are
// inert markup hooks, not executable JavaScript.
//
// v11 差异说明（B02 要求单列，不静默改写）：
//  1. 顶部轮播兜底图：v11 last.twig 硬编码三张第三方 CDN 横幅 GIF
//     （51直播/17直播/九五娱乐，cloudfront 域）。本切片按「仅合成数据、不接
//     真实第三方」的约束改为三张本地占位横幅与中性标题，结构（三张兜底、
//     首页 eager 其余 lazy）保持不变；页面 API 下发的 TopAds 优先于兜底。
//  2. 主题切换按钮（data-k-theme-toggle）与轮播指示点/跳页输入在 v11 依赖
//     JS，本切片只输出无 JS 首屏，故主题切换省略、轮播指示点渲染为无交互
//     圆点、跳页输入省略（上一页/页码/下一页为真实链接，无 JS 可导航）。
//  3. url_play / img_url / asset() 均由内部页面 API 预解析；本包仅使用
//     url_play 的工厂默认规则 /play/{id}/1/1.html 作为兜底，并只输出
//     img_url 解析前的原始字段（image/pic/pic_thumb）作为 img src。
//
// Card links follow latest_video_card.twig: a resolved URL wins; otherwise a
// vod whose type_id is in lulu_series_type_ids links to /series/:id, any other
// vod links to url_play(id,1,1) (the default url_rule /play/{id}/1/1.html),
// and only a card with neither URL nor id falls back to "#".
package vodlast

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed last.html
var lastFS embed.FS

// lastTmpl mirrors the future render.Render lookup: ParseFS names the template
// by the file's base name, so "last.html" is the name the internal page API
// must put in page.Model.Template once the render embed glob includes
// templates/lulu/vod_last/*.html.
var lastTmpl = template.Must(template.ParseFS(lastFS, "last.html"))

// Defaults mirroring v11 (zh-Hans) constants and the last.twig literals.
const (
	// DefaultTitle is the v11 lulu page title for /vod/last
	// (theme/lulu/html/vod/last.twig: {% set _page_title = '最新视频' %}).
	DefaultTitle = "最新视频"
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultEmptyText is the v11 empty-list placeholder (暂无内容).
	DefaultEmptyText = "暂无内容"
	// DefaultErrorText is the controlled page error placeholder used when the
	// internal page API surfaces a content load failure.
	DefaultErrorText = "加载失败，请稍后重试"
	// DefaultPerPage is the v11 last.twig fixed page size (_per = 24).
	DefaultPerPage = 24
	// DefaultAdLabel is the v11 inserted-ad fallback label (广告).
	DefaultAdLabel = "广告"
	// maxTags mirrors v11 latest_video_card.twig's tags|slice(0, 3) cap.
	maxTags = 3
)

// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset() for
// the built-in pack resolves to /theme/{pack}/asset). The page API should emit
// the same server-resolved path; this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// PlaceholderPoster is the server-rendered no-pic poster placeholder
// (v11 asset('images/placeholder/poster-1.svg')).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// demoSlide is one of the three v11 carousel demo fallback slides. v11 hardcodes
// three external CDN banner GIFs with real brand titles; this slice renders
// synthetic local placeholder banners with neutral titles instead (B02
// discrepancy documented in the package comment — no third-party asset).
type demoSlide struct {
	Title string
	Image string
}

var carouselDemo = []demoSlide{
	{Title: "示例广告 1", Image: defaultAssetBase + "/images/placeholder/banner-1.svg"},
	{Title: "示例广告 2", Image: defaultAssetBase + "/images/placeholder/banner-2.svg"},
	{Title: "示例广告 3", Image: defaultAssetBase + "/images/placeholder/banner-3.svg"},
}

// LastPage is the typed model for the lulu 最新视频 page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type LastPage struct {
	// SiteName is site.name — the <title> suffix (v11 _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document/page title; empty defaults to "最新视频" (v11
	// _page_title). The rendered <title> is "{Title} - {SiteName}".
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
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates for every enabled language.
	Alternates []Alternate `json:"alternates,omitempty"`
	// Error, when non-empty, renders the error state instead of the content
	// (the internal page API surfaces a content load failure as a controlled
	// page error rather than a bare 5xx).
	Error string `json:"error,omitempty"`

	// Groups are the type-grouped latest sections (v11 last_groups). They are
	// flattened into a single item list (v11 last.twig flattens and dedupes by
	// id, keeping id=0 entries) and their group type is not rendered.
	Groups []Group `json:"groups,omitempty"`
	// Items, when non-empty, is used directly instead of flattening Groups
	// (v11 last.twig: items|default([]) takes precedence over last_groups).
	Items []Item `json:"items,omitempty"`
	// CategoryNames maps a vod type id to its display name (v11
	// last_category_names, built from child type names); it is the primary
	// source of the card category badge, falling back to Item.TypeName.
	CategoryNames map[int64]string `json:"category_names,omitempty"`
	// SeriesTypeIDs mirrors v11 lulu_series_type_ids: the set of vod type ids
	// whose cards link to /series/:id instead of /play/:id/1/1.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// TopAds are the banner1 ad slot rows (v11 ad_slot_rows('banner1')) shown
	// in the top carousel; empty falls back to the three synthetic demo slides.
	TopAds []Ad `json:"top_ads,omitempty"`
	// InsertAds are the icon1 ad slot rows (v11 ad_slot_rows('icon1')),
	// inserted after the 12th and 24th grid items when the ad has an image.
	InsertAds []Ad `json:"insert_ads,omitempty"`

	// Page is the current page number (default 1); PerPage defaults to 24.
	Page    int `json:"page,omitempty"`
	PerPage int `json:"per_page,omitempty"`

	// EmptyText overrides the empty-list placeholder.
	EmptyText string `json:"empty_text,omitempty"`
}

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Group is one type-grouped latest section (v11 last_groups[] entry):
// {type: {id, name, en}, items: [...]}. The lulu page only consumes items;
// Type is retained for wire-shape fidelity.
type Group struct {
	Type  TypeLink `json:"type"`
	Items []Item   `json:"items,omitempty"`
}

// TypeLink is one movie category link (v11 group.type {id, name, en}).
type TypeLink struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	En   string `json:"en,omitempty"`
}

// Item is one latest-video card (v11 latest_video_card.twig fed by the
// flattened list-item shape). name/pic resolve through name_fallback/pic_thumb;
// the category badge resolves through last_category_names then type_name; the
// tag row is split from the v11 it.class field.
type Item struct {
	ID           int64  `json:"id,omitempty"`
	URL          string `json:"url,omitempty"`
	Name         string `json:"name,omitempty"`
	NameFallback string `json:"name_fallback,omitempty"`
	Pic          string `json:"pic,omitempty"`
	PicThumb     string `json:"pic_thumb,omitempty"`
	TypeID       int64  `json:"type_id,omitempty"`
	TypeName     string `json:"type_name,omitempty"`
	Class        string `json:"class,omitempty"`
}

// Ad is one ad slot row (v11 ad_slot_rows('banner1'|'icon1') entry). The
// banner card and the inserted-ad card consume the same shape: url/link as the
// target, image as the visual, text/note as the label.
type Ad struct {
	URL   string `json:"url,omitempty"`
	Link  string `json:"link,omitempty"`
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
	Note  string `json:"note,omitempty"`
}

// Slide is one resolved top-carousel slide (a top ad or a demo fallback).
type Slide struct {
	Href     string
	Label    string
	Image    string
	External bool // true for a real ad target (renders target=_blank + rel).
}

// Cell is one ordered grid cell: either a latest-video card or an inserted ad.
type Cell struct {
	IsAd bool
	Item Item
	Ad   Ad
}

// Render executes the lulu 最新视频 page template into w. Defaults are applied
// to a local copy (language, title, empty text and page size) so the embedded
// template can read fields directly without mutating the caller's LastPage.
func Render(w io.Writer, p LastPage) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
	}
	if p.Title == "" {
		p.Title = DefaultTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = DefaultEmptyText
	}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PerPage <= 0 {
		p.PerPage = DefaultPerPage
	}
	return lastTmpl.Execute(w, p)
}

// DocTitle returns the <title> text: "{title} - {site.name}" (v11 block title
// with _page_title = 最新视频). When SiteName is empty only the title is
// returned.
func (p LastPage) DocTitle() string {
	t := p.Title
	if t == "" {
		t = DefaultTitle
	}
	if p.SiteName != "" {
		return t + " - " + p.SiteName
	}
	return t
}

// HasError reports whether the page must render the error state.
func (p LastPage) HasError() bool { return p.Error != "" }

// ErrorOr returns Error, falling back to DefaultErrorText.
func (p LastPage) ErrorOr() string {
	if p.Error != "" {
		return p.Error
	}
	return DefaultErrorText
}

// EmptyTextOr returns EmptyText, falling back to DefaultEmptyText.
func (p LastPage) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return DefaultEmptyText
}

// FlatItems returns the flattened, deduped item list: Items when non-empty,
// else every group's items in order, keeping the first occurrence of each
// non-zero id (id=0 entries are never deduped, mirroring v11 last.twig).
func (p LastPage) FlatItems() []Item {
	if len(p.Items) > 0 {
		return p.Items
	}
	seen := make(map[int64]bool)
	var out []Item
	for _, g := range p.Groups {
		for _, it := range g.Items {
			if it.ID > 0 {
				if seen[it.ID] {
					continue
				}
				seen[it.ID] = true
			}
			out = append(out, it)
		}
	}
	return out
}

// HasItems reports whether the flattened list is non-empty.
func (p LastPage) HasItems() bool { return len(p.FlatItems()) > 0 }

// TotalPages returns the pager total (v11 _total_pages = ceil(flat_total/24),
// at least 1).
func (p LastPage) TotalPages() int {
	flat := p.FlatItems()
	per := p.PerPage
	if per <= 0 {
		per = DefaultPerPage
	}
	if len(flat) == 0 {
		return 1
	}
	n := (len(flat) + per - 1) / per
	if n < 1 {
		n = 1
	}
	return n
}

// CurrentPage returns the clamped page number (v11 _page: min 1, max total).
func (p LastPage) CurrentPage() int {
	page := p.Page
	if page < 1 {
		page = 1
	}
	if total := p.TotalPages(); page > total {
		page = total
	}
	return page
}

// PagedItems returns the current page slice (v11 _items|slice(_offset, _per)).
func (p LastPage) PagedItems() []Item {
	flat := p.FlatItems()
	per := p.PerPage
	if per <= 0 {
		per = DefaultPerPage
	}
	offset := (p.CurrentPage() - 1) * per
	if offset >= len(flat) {
		return nil
	}
	end := offset + per
	if end > len(flat) {
		end = len(flat)
	}
	return flat[offset:end]
}

// HasPager reports whether the pager renders (total_pages > 1).
func (p LastPage) HasPager() bool { return p.TotalPages() > 1 }

// HasPrev reports whether a previous-page link renders.
func (p LastPage) HasPrev() bool { return p.CurrentPage() > 1 }

// HasNext reports whether a next-page link renders.
func (p LastPage) HasNext() bool { return p.CurrentPage() < p.TotalPages() }

// PrevPage returns the previous page number (clamped to >= 1).
func (p LastPage) PrevPage() int {
	if c := p.CurrentPage(); c > 1 {
		return c - 1
	}
	return 1
}

// NextPage returns the next page number (clamped to <= total).
func (p LastPage) NextPage() int {
	c := p.CurrentPage()
	if total := p.TotalPages(); c < total {
		return c + 1
	}
	return c
}

// PageURL returns the pager link for a page (v11 browse_pager.twig default
// ?page=N when no page_url/page_url_prefix is supplied).
func (p LastPage) PageURL(n int) string { return "?page=" + strconv.Itoa(n) }

// PagerWindow returns the page-number window (v11 browse_pager.twig: cur±2,
// at most 5 numbers, clamped to [1,total]).
func (p LastPage) PagerWindow() []int {
	cur := p.CurrentPage()
	total := p.TotalPages()
	from := cur - 2
	if from < 1 {
		from = 1
	}
	to := from + 4
	if to > total {
		to = total
	}
	from = to - 4
	if from < 1 {
		from = 1
	}
	var out []int
	for n := from; n <= to; n++ {
		out = append(out, n)
	}
	return out
}

// CarouselSlides returns the top carousel slides: TopAds when present, else the
// three synthetic demo fallback slides (v11 carousel_demo).
func (p LastPage) CarouselSlides() []Slide {
	if len(p.TopAds) > 0 {
		out := make([]Slide, 0, len(p.TopAds))
		for _, a := range p.TopAds {
			href := a.Href()
			out = append(out, Slide{
				Href:     href,
				Label:    a.Label(),
				Image:    a.Image,
				External: href != "",
			})
		}
		return out
	}
	out := make([]Slide, 0, len(carouselDemo))
	for _, d := range carouselDemo {
		out = append(out, Slide{Href: "", Label: d.Title, Image: d.Image})
	}
	return out
}

// GridCells returns the ordered grid cells for the current page: the page items
// with icon1 ads inserted after positions 12 and 24 (v11 loop.index in [12,24]
// mapping to InsertAds[0] and InsertAds[1]), each only when the ad has an image.
func (p LastPage) GridCells() []Cell {
	items := p.PagedItems()
	cells := make([]Cell, 0, len(items)+2)
	for i, it := range items {
		pos := i + 1
		cells = append(cells, Cell{Item: it})
		if pos == 12 || pos == 24 {
			idx := pos/12 - 1
			if idx >= 0 && idx < len(p.InsertAds) && p.InsertAds[idx].Image != "" {
				cells = append(cells, Cell{IsAd: true, Ad: p.InsertAds[idx]})
			}
		}
	}
	return cells
}

// CardName returns the card display name (v11 _name = name|name_fallback).
func (p LastPage) CardName(it Item) string { return firstNonEmpty(it.Name, it.NameFallback) }

// CardPic returns the poster image (v11 _pic = pic|pic_thumb).
func (p LastPage) CardPic(it Item) string { return firstNonEmpty(it.Pic, it.PicThumb) }

// CardPicSrc returns the <img> src: the resolved poster, or the placeholder
// when the poster is empty or a "no pic" sentinel (v11 latest_video_card.twig
// always renders an <img>).
func (p LastPage) CardPicSrc(it Item) string {
	pic := p.CardPic(it)
	if isNoPic(pic) {
		return PlaceholderPoster
	}
	return pic
}

// CardHref returns the card target per latest_video_card.twig: explicit URL →
// /series/:id when the type is a series type → url_play(id,1,1) → "#".
func (p LastPage) CardHref(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID > 0 {
		if p.hasSeriesType(it.TypeID) {
			return "/series/" + strconv.FormatInt(it.ID, 10)
		}
		return "/play/" + strconv.FormatInt(it.ID, 10) + "/1/1.html"
	}
	return "#"
}

// CardCategory returns the card category badge (v11 _cat = _names[type_id] |
// type_name): the API-resolved category name for the type id, else TypeName.
func (p LastPage) CardCategory(it Item) string {
	if name, ok := p.CategoryNames[it.TypeID]; ok && name != "" {
		return name
	}
	return it.TypeName
}

// CardTags returns up to maxTags distinct tags split from the v11 it.class
// field (separators: comma/中文逗号/slash/竖线/顿号/whitespace).
func (p LastPage) CardTags(it Item) []string { return splitTags(it.Class, maxTags) }

func (p LastPage) hasSeriesType(tid int64) bool {
	if tid <= 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == tid {
			return true
		}
	}
	return false
}

// Href returns the ad target (v11 _href = url|link).
func (a Ad) Href() string { return firstNonEmpty(a.URL, a.Link) }

// Label returns the ad label (v11 _label = text|note, default 广告).
func (a Ad) Label() string {
	if l := firstNonEmpty(a.Text, a.Note); l != "" {
		return l
	}
	return DefaultAdLabel
}

// splitTags splits a v11 it.class string into distinct trimmed tags, capped at
// max. Separators mirror the v11 _sep map plus whitespace.
func splitTags(class string, max int) []string {
	if class == "" {
		return nil
	}
	fields := strings.FieldsFunc(class, func(r rune) bool {
		switch r {
		case ',', '，', '/', '|', '、', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	seen := make(map[string]bool, len(fields))
	var tags []string
	for _, f := range fields {
		t := strings.TrimSpace(f)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		tags = append(tags, t)
		if max > 0 && len(tags) >= max {
			break
		}
	}
	return tags
}

// isNoPic reports whether pic is empty or a "no pic" sentinel (v11 _is_nopic):
// empty, containing "[db:", or a filename of nopic / no_pic (optionally with a
// dot extension).
func isNoPic(pic string) bool {
	trim := strings.TrimSpace(pic)
	lc := strings.ToLower(trim)
	if trim == "" || strings.Contains(lc, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lc, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name == "nopic" || name == "no_pic" ||
		strings.HasPrefix(name, "nopic.") || strings.HasPrefix(name, "no_pic.")
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
