// Package lasttwig renders the lulu (噜噜视频) theme 最新视频 page
// (/vod/last, v11 Vod::last() at app/web/controller/Vod.php:407, theme
// lulu/html/vod/last.twig) as a server-side, JavaScript-free first screen,
// reproducing v11's actual twig markup one-for-one (tags/attributes/escaping).
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-vod-last-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 theme/lulu/html/vod/last.twig (+ widget/latest_video_card.twig
// + widget/latest_inserted_ad.twig + widget/browse_pager.twig +
// widget/i18n.twig, with the base.twig document-shell essentials): the compact
// header bar (back / title / search / theme-toggle), the top ad carousel with
// its server-rendered indicator buttons, the flat card grid with inserted ads
// after positions 12 and 24, the server-rendered pager, the empty state and
// the trailing popup ad slot are all produced without any <script>. The page
// has `hide_tabbar = true` and `show_topnav = false`, so the document shell
// carries data-k-hide-tabbar="1" data-k-hide-topnav="1" and no sidebar/topnav/
// tabbar. The v11 inline scripts (theme-toggle icon sync, carousel rotation,
// pager jump, htmx soft-nav) are progressive enhancement and are intentionally
// absent here; the theme-toggle button, carousel indicators and the pager jump
// input are still emitted as server-side markup (real, inert until JS) so the
// markup stays faithful, while the first screen remains readable and navigable
// without JavaScript (prev/next and the numbered page links are real links).
//
// Escaping contract (v11 last.twig + its card widgets): every card field
// (name, category badge, tag chips) and every ad field (label, image, href)
// reaches the browser through html/template contextual escaping; there is no
// `|raw` field on this page (the only |raw uses are the four static inline
// SVG icons, which are trusted literal markup). Unsafe URL schemes in a card
// or ad link are neutralised by html/template (rendered as "#ZgotmplZ"),
// matching the no-open-redirect behaviour v11 gets from url_play()/url_art().
//
// v11 差异说明（B02 要求单列，不静默改写）：
//  1. 顶部轮播兜底图：v11 last.twig 硬编码三张第三方 CDN 横幅 GIF
//     （51直播/17直播/九五娱乐，cloudfront 域）。本切片按「仅合成数据、不接
//     真实第三方」的约束改为三张本地占位横幅与中性标题，结构（三张兜底、
//     首张 eager 其余 lazy、指示点数量）保持不变；页面 API 下发的 TopAds
//     优先于兜底。
//  2. img_url / asset() / url_play() 均由内部页面 API 预解析；本包只输出
//     已解析的 image 字段与卡片链接的工厂默认规则（/play/{id}/1/1.html、
//     /series/{id}）作为兜底。ad.image 与卡片 pic 不再二次应用 img_url。
//  3. v11 卡片占位仅按「_pic 非空」判定（latest_video_card.twig），无
//     "[db:" / nopic 哨兵处理；本包忠实跟随该判定（空则占位，不额外哨兵）。
//
// Card links follow latest_video_card.twig: a resolved URL wins; otherwise a
// vod whose type_id is in lulu_series_type_ids links to /series/:id, any other
// vod links to url_play(id,1,1) (the default url_rule /play/{id}/1/1.html),
// and only a card with neither URL nor id falls back to "#".
package lasttwig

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
// templates/lulu/html-vod-last-twig/*.html.
var lastTmpl = template.Must(template.ParseFS(lastFS, "last.html"))

// Defaults mirroring v11 (zh-Hans) constants and the last.twig literals.
const (
	// DefaultLang is the v11 lang.default factory value.
	DefaultLang = "zh-Hans"
	// DefaultPageTitle is the v11 lulu page title for /vod/last
	// (theme/lulu/html/vod/last.twig: {% set _page_title = '最新视频' %}).
	DefaultPageTitle = "最新视频"
	// DefaultEmptyText is the v11 empty-list placeholder (暂无内容).
	DefaultEmptyText = "暂无内容"
	// DefaultAdLabel is the v11 inserted-ad fallback label (广告).
	DefaultAdLabel = "广告"
	// DefaultPerPage is the v11 last.twig fixed page size (_per = 24).
	DefaultPerPage = 24
	// maxTags mirrors v11 latest_video_card.twig's tags|slice(0, 3) cap.
	maxTags = 3
)

// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset() for
// the built-in pack resolves to /theme/{pack}/asset). The page API should emit
// the same server-resolved path; this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// latestCSS is the v11 last.twig page_css block stylesheet
// (asset('css/lulu-latest.css')?v=1794754000).
const latestCSS = defaultAssetBase + "/css/lulu-latest.css?v=1794754000"

// PlaceholderPoster is the card no-pic poster placeholder (v11
// asset('images/placeholder/poster-1.svg')).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// demoSlide is one of the three v11 carousel demo fallback slides. v11
// hardcodes three external CDN banner GIFs with real brand titles; this slice
// renders synthetic local placeholder banners with neutral titles instead
// (B02 discrepancy documented in the package comment — no third-party asset).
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
	// SiteName is site.name (v11 _doc_site) — the <title> suffix.
	SiteName string `json:"site_name,omitempty"`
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

// Ad is one ad slot row (v11 ad_slot_rows('banner1'|'icon1') entry). last.twig
// reads only ad.url for the banner carousel; latest_inserted_ad.twig reads
// ad.url then ad.link. The image is pre-resolved by the page API (v11 img_url).
type Ad struct {
	URL   string `json:"url,omitempty"`
	Link  string `json:"link,omitempty"`
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
	Note  string `json:"note,omitempty"`
}

// Slide is one resolved top-carousel slide: a top ad or a demo fallback.
type Slide struct {
	Href     string // link target ("" -> "#")
	Label    string // aria-label text
	Image    string // img src
	Alt      string // img alt ("" for real ad images, demo title for fallbacks)
	External bool   // true for a real ad target (target=_blank + rel)
	Loading  string // "eager" (first) or "lazy"
}

// Cell is one ordered grid cell: either a latest-video card or an inserted ad.
type Cell struct {
	IsAd bool
	Item Item
	Ad   Ad
}

// Render executes the lulu 最新视频 page template into w. Defaults are applied
// to a local copy (language, empty text and page size) so the embedded
// template can read fields directly without mutating the caller's LastPage.
func Render(w io.Writer, p LastPage) error {
	if p.Lang == "" {
		p.Lang = DefaultLang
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

// DocTitle returns the <title> text: "{最新视频} - {site.name}" (v11 block
// title with _page_title = 最新视频; v11 always emits the " - " separator,
// even when SiteName is empty).
func (p LastPage) DocTitle() string { return DefaultPageTitle + " - " + p.SiteName }

// LatestCSS returns the lulu-latest.css asset URL (v11 last.twig page_css block).
func (LastPage) LatestCSS() string { return latestCSS }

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

// PagerUID returns the unique id for the pager jump input (v11
// 'lulu-pg-' ~ _cur ~ '-' ~ _total).
func (p LastPage) PagerUID() string {
	return "lulu-pg-" + strconv.Itoa(p.CurrentPage()) + "-" + strconv.Itoa(p.TotalPages())
}

// CarouselSlides returns the top carousel slides: TopAds when present, else the
// three synthetic demo fallback slides (v11 carousel_demo). For a banner ad the
// target is ad.url only (last.twig); a banner ad without an image falls back to
// the demo slide image at that index (loading always lazy), a banner ad with an
// image loads eager on the first slide and lazy after.
func (p LastPage) CarouselSlides() []Slide {
	if len(p.TopAds) > 0 {
		out := make([]Slide, 0, len(p.TopAds))
		for i, a := range p.TopAds {
			href := a.URL
			label := firstNonEmpty3(a.Text, a.Note, DefaultAdLabel)
			if a.Image != "" {
				out = append(out, Slide{
					Href:     href,
					Label:    label,
					Image:    a.Image,
					Alt:      "",
					External: href != "",
					Loading:  eagerIf(i == 0),
				})
			} else {
				d := carouselDemo[i%len(carouselDemo)]
				out = append(out, Slide{
					Href:     href,
					Label:    label,
					Image:    d.Image,
					Alt:      d.Title,
					External: href != "",
					Loading:  "lazy",
				})
			}
		}
		return out
	}
	out := make([]Slide, 0, len(carouselDemo))
	for i, d := range carouselDemo {
		out = append(out, Slide{
			Href:     "",
			Label:    d.Title,
			Image:    d.Image,
			Alt:      d.Title,
			External: false,
			Loading:  eagerIf(i == 0),
		})
	}
	return out
}

// IndicatorNums returns the 1-based carousel indicator numbers (v11
// `for i in 1.._slide_n`: _slide_n = top_ads|length or demo|length).
func (p LastPage) IndicatorNums() []int {
	n := len(p.TopAds)
	if n == 0 {
		n = len(carouselDemo)
	}
	nums := make([]int, n)
	for i := range nums {
		nums[i] = i + 1
	}
	return nums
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
// when the poster is empty (v11 latest_video_card.twig checks only that the resolved pic is non-empty
// and always renders an <img>; there is no nopic sentinel on this page).
func (p LastPage) CardPicSrc(it Item) string {
	if pic := p.CardPic(it); pic != "" {
		return pic
	}
	return PlaceholderPoster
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

// Href returns the inserted-ad target (v11 latest_inserted_ad.twig _href =
// url|link).
func (a Ad) Href() string { return firstNonEmpty(a.URL, a.Link) }

// Label returns the ad label (v11 _label = text|note, default 广告).
func (a Ad) Label() string {
	if l := firstNonEmpty(a.Text, a.Note); l != "" {
		return l
	}
	return DefaultAdLabel
}

func eagerIf(first bool) string {
	if first {
		return "eager"
	}
	return "lazy"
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

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func firstNonEmpty3(a, b, c string) string {
	if a != "" {
		return a
	}
	if b != "" {
		return b
	}
	return c
}
