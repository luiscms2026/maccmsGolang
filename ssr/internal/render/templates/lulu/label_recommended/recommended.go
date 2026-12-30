// Package label_recommended renders the lulu (噜噜视频) theme 高分推荐 page
// (v11 theme/lulu/html/label/recommended.twig, page-matrix row
// `lulu GET /recommended → Recommended/index` at plugin/lulutheme/
// LuluThemePlugin.php:118 → controller/Recommended.php:19) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-label-recommended-twig/*), so the internal page API must
// render this page through this package directly — that wiring is pending
// integration (待联调).
//
// Faithful to v11 label/recommended.twig (+ layout/base.twig document-shell
// essentials + widget/browse_pager.twig + widget/i18n.twig + widget/icon.twig):
// the document shell (lang/viewport/referrer/theme-color/title/keywords/
// description/canonical/robots/hreflang alternates), the compact header
// (back/title/search/theme-toggle), the top ad carousel (banner1 slot falling
// back to icon1), the video-card grid (with an ad slot inserted after every
// 4th card), the pager (browse_pager mac_paging branch, since recommended
// passes page_url=/recommended?page=PAGELINK) and the popup ad section are all
// server-rendered. The carousel auto-rotation and the theme toggle are handled
// by the theme's global JS pipeline (app.js / lulu-home-ads.js), which this
// slice does not embed — the first screen stays readable and navigable without
// JavaScript.
//
// The lulu recommended page is v11 Recommended::index
// (plugin/lulutheme/controller/Recommended.php:19): the internal page API
// supplies items ordered by score (desc, per_page=20) plus
// pagination/page_base, so this package only renders a single page slice (it
// does not re-implement the score query or the sec_movie_type_id type filter).
//
// Card links follow v11 recommended.twig: a resolved href wins, then url, then
// /series/{id} when the item's type is a series type, else url_play(id,1,1)
// (default url_rule /play/{id}/1/1.html), else "#". Because this slice cannot
// reach the server-side url_rule engine, the fallback uses the v11
// factory-default play rule; when a site overrides url_rule the internal page
// API must pre-resolve Card.Href/URL.
package label_recommended

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed recommended.html
var recFS embed.FS

var recTmpl = template.Must(template.ParseFS(recFS, "recommended.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n sec_score / LuluThemeText
	// ui_recommended_title (zh-Hans) "高分推荐", used when PageTitle is empty.
	defaultPageTitle = "高分推荐"
	// defaultEmptyText is the v11 i18n trend_empty (zh-Hans) "暂无排行内容".
	defaultEmptyText = "暂无排行内容"
	// defaultAdLabel is the v11 i18n ad_badge (zh-Hans) "广告".
	defaultAdLabel = "广告"
	// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset()).
	defaultAssetBase = "/theme/lulu/asset"
	// defaultPageBase is the v11 Recommended::index page_base "/recommended".
	defaultPageBase = "/recommended"
	// backLabel is v11 i18n page_back (zh-Hans) "返回".
	backLabel = "返回"
	// searchLabel is v11 i18n search_btn (zh-Hans) "搜索".
	searchLabel = "搜索"
	// themeToggleLabel is the hardcoded v11 theme-toggle button label.
	themeToggleLabel = "切换暗色主题"
	// pager labels mirror v11 widget/i18n.twig (zh-Hans).
	pagerPrevLabel   = "上一页"
	pagerNextLabel   = "下一页"
	pagerNavAria     = "分页导航"
	pagerPageAria    = "页码"
	pagerJumpToLabel = "跳至"
	pagerJumpLabel   = "跳转"
	// pagerPageSp is v11 MAC_PAGE_SP factory default ("-").
	pagerPageSp = "-"
	// pagerPlaceholder is the v11 mac_url_page PAGELINK placeholder.
	pagerPlaceholder = "PAGELINK"
)

// PlaceholderPoster is the placeholder poster asset rendered when a card has
// no usable poster image (v11 asset('images/placeholder/poster-1.svg')
// resolved against the built-in lulu pack).
const PlaceholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

// RecommendedPage is the typed model for the lulu recommended page first screen. Every
// field that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (title/description/keywords/canonical/robots/
// alternates), the page title, the cards (with resolved type_name/tags
// attached), the pagination and the ad slots are produced by the internal page
// API before rendering (the SSR process never talks to business storage).
type RecommendedPage struct {
	// SiteName is the brand/site name used when composing the <title>
	// (v11 lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocumentTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 recommended.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the page header title and <title> fallback
	// (v11 page_title, sec_score fallback "高分推荐").
	PageTitle string `json:"page_title,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of vod
	// type ids whose cards link to /series/:id instead of /play/:id/1/1.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Items are the recommended cards (v11 items, ordered by score desc and
	// sliced to the current page by the internal page API). An empty slice
	// renders the empty state.
	Items []Card `json:"items,omitempty"`

	// Pagination drives the server-rendered pager (v11 page/per_page/total/
	// total_pages, browse_pager.twig mac_paging branch → "{PageBase}?page=N").
	Pagination Pagination `json:"pagination,omitempty"`

	// PageBase is the pager link prefix (v11 page_base); empty defaults to
	// "/recommended". Page links render as "{PageBase}?page=N".
	PageBase string `json:"page_base,omitempty"`

	// TopSlides are the top carousel ad slides (v11 banner1 ad slot, falling
	// back to icon1). When non-empty the carousel renders; otherwise the
	// lulu-rec__slideshow-ph placeholder renders (v11 recommended.twig has no
	// demo carousel).
	TopSlides []Ad `json:"top_slides,omitempty"`

	// InsertAds are the grid ads inserted after every 4th card, cycled (v11
	// icon1 ad slot falling back to the top slot). When empty the grid still
	// renders a placeholder ad slot every 4th card (v11 lulu-rec__ad-ph).
	InsertAds []Ad `json:"insert_ads,omitempty"`

	// EmptyText overrides the empty-state text; empty defaults to 暂无排行内容.
	EmptyText string `json:"empty_text,omitempty"`

	// Error, when non-empty, switches the page to the server-rendered error
	// state (role=alert) and suppresses all normal content. It is set by the
	// page API for controlled upstream failures.
	Error string `json:"error,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Card is one recommended video card (v11 recommended.twig consuming a vod
// list item). Fields carry the raw item; the display values are computed by
// the methods so the template stays faithful to the twig fallback chains
// without mutating the caller's data.
type Card struct {
	// Href is the explicit card link (v11 it.href), highest link priority.
	Href string `json:"href,omitempty"`
	// URL is the secondary card link (v11 it.url).
	URL string `json:"url,omitempty"`
	// ID is the content id (v11 it.id), used for the link fallback.
	ID int64 `json:"id,omitempty"`
	// VodID is the legacy id alias (v11 it.vod_id).
	VodID int64 `json:"vod_id,omitempty"`
	// TypeID is the item's type id (v11 it.type_id), used by the
	// /series/:id link branch.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the primary display name (v11 it.name).
	Name string `json:"name,omitempty"`
	// VodName is the second display-name fallback (v11 it.vod_name).
	VodName string `json:"vod_name,omitempty"`
	// AltTitle is the third display-name fallback (v11 it.title).
	AltTitle string `json:"title,omitempty"`
	// Pic is the poster (v11 it.pic).
	Pic string `json:"pic,omitempty"`
	// VodPic is the second poster fallback (v11 it.vod_pic).
	VodPic string `json:"vod_pic,omitempty"`
	// PicThumb is the third poster fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// TypeName is the resolved type name attached by the page API
	// (v11 it.type_name), the category badge's primary source.
	TypeName string `json:"type_name,omitempty"`
	// Type is the raw type fallback (v11 it.type).
	Type string `json:"type,omitempty"`
	// Class is the raw class string (v11 it.class), category/tag fallback.
	Class string `json:"class,omitempty"`
	// Area is the region (v11 it.area), category/tag fallback.
	Area string `json:"area,omitempty"`
	// Year is the release year (v11 it.year), tag fallback.
	Year int64 `json:"year,omitempty"`
	// Tags is the pre-resolved tag name list (v11 it.tags, [area, year]).
	Tags []string `json:"tags,omitempty"`
}

// Ad is one ad row (v11 ad_slot_rows('banner1'/'icon1')). The page API
// normalizes url/link → URL and note/text → Text before rendering.
type Ad struct {
	URL   string `json:"url,omitempty"`
	Image string `json:"image,omitempty"`
	Text  string `json:"text,omitempty"`
}

// Href returns the ad href: URL when set, otherwise "#" (v11 recommended.twig
// _href != "" ? _href : '#'").
func (a Ad) Href() string {
	if a.URL != "" {
		return a.URL
	}
	return "#"
}

// ImageURL returns the ad image URL, falling back to the placeholder poster
// (v11 _img != "" ? _img : _ph for grid ads; top slides render --empty instead).
func (a Ad) ImageURL() string {
	if a.Image != "" {
		return a.Image
	}
	return PlaceholderPoster
}

// Note returns the ad label/note: Text when set, otherwise "广告" (v11
// note|text|ad_badge).
func (a Ad) Note() string {
	if a.Text != "" {
		return a.Text
	}
	return defaultAdLabel
}

// ResolvedID returns the card id (v11 it.id|it.vod_id|0).
func (c Card) ResolvedID() int64 {
	if c.ID != 0 {
		return c.ID
	}
	return c.VodID
}

// DisplayName returns the card name (v11 _name = name|vod_name|title).
func (c Card) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	if c.VodName != "" {
		return c.VodName
	}
	return c.AltTitle
}

// Poster returns the resolved poster image URL (v11 _pic = pic|vod_pic|
// pic_thumb); an empty result renders the placeholder poster.
func (c Card) Poster() string {
	if c.Pic != "" {
		return c.Pic
	}
	if c.VodPic != "" {
		return c.VodPic
	}
	return c.PicThumb
}

// Category returns the card category badge (v11 _cat): type_name, then type,
// then the first comma token of class (no trim), then area, else "".
func (c Card) Category() string {
	if c.TypeName != "" {
		return c.TypeName
	}
	if c.Type != "" {
		return c.Type
	}
	if c.Class != "" {
		if first := strings.SplitN(c.Class, ",", 2)[0]; first != "" {
			return first
		}
	}
	return c.Area
}

// TagChips returns the resolved tag chips (v11 _tags): pre-resolved Tags
// sliced to 2, else class tokens (trimmed, non-empty) sliced to 2, else
// [area, year] filtered to non-empty/non-zero, sliced to 2. Unlike the rank
// card there is no deny filtering and no default fallback.
func (c Card) TagChips() []string {
	if len(c.Tags) > 0 {
		return slice2(c.Tags)
	}
	if raw := strings.TrimSpace(c.Class); raw != "" {
		return slice2(splitCommaTrimmed(raw))
	}
	var out []string
	if c.Area != "" {
		out = append(out, c.Area)
	}
	if c.Year != 0 {
		out = append(out, strconv.FormatInt(c.Year, 10))
	}
	return slice2(out)
}

// slice2 truncates a string slice to at most 2 elements.
func slice2(in []string) []string {
	if len(in) > 2 {
		return in[:2]
	}
	return in
}

// splitCommaTrimmed splits a raw class string on commas, trims and drops empty
// tokens (v11 it.class|split(',')|map(v => v|trim)|filter(v => v != "")).
func splitCommaTrimmed(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DocumentTitle returns the document <title> (v11 recommended.twig title
// block): Title when set, otherwise PageTitle + " - " + SiteName, otherwise
// SiteName alone (PageTitle defaults to "高分推荐" when empty).
func (p RecommendedPage) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitle
	if pt == "" {
		pt = defaultPageTitle
	}
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// HasError reports whether the page must render the error state.
func (p RecommendedPage) HasError() bool { return p.Error != "" }

// CardHref resolves the card link following v11 recommended.twig: Href, then
// URL, then /series/{id} when the item's type is a series type, otherwise
// /play/{id}/1/1.html (url_play(id,1,1) under the default url_rule), otherwise
// "#".
func (p RecommendedPage) CardHref(c Card) string {
	if c.Href != "" {
		return c.Href
	}
	if c.URL != "" {
		return c.URL
	}
	id := c.ResolvedID()
	if id != 0 {
		if p.isSeriesType(c.TypeID) {
			return "/series/" + strconv.FormatInt(id, 10)
		}
		return "/play/" + strconv.FormatInt(id, 10) + "/1/1.html"
	}
	return "#"
}

func (p RecommendedPage) isSeriesType(typeID int64) bool {
	if typeID == 0 {
		return false
	}
	for _, id := range p.SeriesTypeIDs {
		if id == typeID {
			return true
		}
	}
	return false
}

// PosterPlaceholder returns the placeholder poster asset URL rendered when a
// card or ad has no usable image (v11 _ph).
func (RecommendedPage) PosterPlaceholder() string {
	return PlaceholderPoster
}

// LayoutIndex mirrors v11 _layout_video = _i + (_i // 4): the grid layout
// index of the video item at 0-based position i, accounting for the ad slots
// inserted after every 4th card.
func (RecommendedPage) LayoutIndex(i int) int { return i + i/4 }

// LayoutAdIndex mirrors v11 _layout_ad = _layout_video + 1.
func (p RecommendedPage) LayoutAdIndex(i int) int { return p.LayoutIndex(i) + 1 }

// IsAdSlot reports whether an ad slot renders after the item at 0-based index
// i (v11 loop.index % 4 == 0, i.e. after items 4/8/12/...).
func (RecommendedPage) IsAdSlot(i int) bool { return (i+1)%4 == 0 }

// HasInsertAd reports whether a real grid ad renders in ad slots (v11
// _ad = _ad_pick >= 0 ? _ads_grid[_ad_pick] : null — non-null only when the
// grid slot list is non-empty). When false the slot renders lulu-rec__ad-ph.
func (p RecommendedPage) HasInsertAd() bool { return len(p.InsertAds) > 0 }

// AdPick returns the grid ad for the slot after item i, cycling through
// InsertAds (v11 (_i // 4) % _ad_n).
func (p RecommendedPage) AdPick(i int) Ad {
	if len(p.InsertAds) == 0 {
		return Ad{}
	}
	return p.InsertAds[(i/4)%len(p.InsertAds)]
}

// Pagination is the server-rendered pager state (v11 page/per_page/total/
// total_pages). Page and TotalPages drive the pager; PerPage/Total are carried
// through for the wire contract (v11 Recommended::index per_page=20).
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// normPager returns the pagination state clamped to a valid range.
func (p RecommendedPage) normPager() Pagination {
	pg := p.Pagination
	total := pg.TotalPages
	if total < 1 {
		total = 1
	}
	cur := pg.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return Pagination{Page: cur, PerPage: pg.PerPage, Total: pg.Total, TotalPages: total}
}

// resolvedPageBase returns the pager link prefix (v11 page_base), defaulting to
// "/recommended".
func (p RecommendedPage) resolvedPageBase() string {
	if p.PageBase != "" {
		return p.PageBase
	}
	return defaultPageBase
}

// PageLink returns the resolved page href for page number n (v11 mac_url_page
// of "{PageBase}?page=PAGELINK" → "{PageBase}?page={n}").
func (p RecommendedPage) PageLink(n int) string {
	return p.resolvedPageBase() + "?page=" + strconv.Itoa(n)
}

// PageURLTemplate returns the pager url template carrying the literal PAGELINK
// placeholder (v11 page_url, consumed by the theme pager JS).
func (p RecommendedPage) PageURLTemplate() string {
	return p.resolvedPageBase() + "?page=" + pagerPlaceholder
}

// HasPager reports whether the pager should render (browse_pager renders only
// when total_pages > 1).
func (p RecommendedPage) HasPager() bool { return p.normPager().TotalPages > 1 }

// HasPrev reports whether a previous page link must be rendered.
func (p RecommendedPage) HasPrev() bool { return p.normPager().Page > 1 }

// HasNext reports whether a next page link must be rendered.
func (p RecommendedPage) HasNext() bool { n := p.normPager(); return n.Page < n.TotalPages }

// PrevHref returns the previous page href, or "" when on the first page.
func (p RecommendedPage) PrevHref() string {
	n := p.normPager()
	if n.Page <= 1 {
		return ""
	}
	return p.PageLink(n.Page - 1)
}

// NextHref returns the next page href, or "" when on the last page.
func (p RecommendedPage) NextHref() string {
	n := p.normPager()
	if n.Page >= n.TotalPages {
		return ""
	}
	return p.PageLink(n.Page + 1)
}

// CurPage returns the clamped current page.
func (p RecommendedPage) CurPage() int { return p.normPager().Page }

// TotalPage returns the clamped total page count.
func (p RecommendedPage) TotalPage() int { return p.normPager().TotalPages }

// PagerUID returns the unique id for the pager jump input (v11
// 'lulu-pg-' ~ _cur ~ '-' ~ _total).
func (p RecommendedPage) PagerUID() string {
	n := p.normPager()
	return "lulu-pg-" + strconv.Itoa(n.Page) + "-" + strconv.Itoa(n.TotalPages)
}

// PagerNums returns the page-number window produced by the v11 browse_pager
// mac_paging branch (PageBuilderMacPaging::pageParam with pageSize=1, half=5):
// all pages when total ≤ 5; otherwise the first 5 when on page ≤ 2, the last
// 6 (v11 quirk: pageTotal-5 .. pageTotal) when past page total-5, else the 5
// pages centered on the current page. Empty when there is no pager.
func (p RecommendedPage) PagerNums() []int {
	n := p.normPager()
	total := n.TotalPages
	if total <= 1 {
		return nil
	}
	cur := n.Page
	if total <= 5 {
		return intRange(1, total)
	}
	left := 2 // floor(5/2)
	right := total - 5
	switch {
	case cur <= left:
		return intRange(1, 5)
	case cur > right:
		return intRange(right, total) // v11 quirk: 6 numbers at the tail
	default:
		return intRange(cur-left, cur+left)
	}
}

func intRange(from, to int) []int {
	out := make([]int, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// PagerMin returns the smallest page number in the window.
func (p RecommendedPage) PagerMin() int {
	nums := p.PagerNums()
	if len(nums) == 0 {
		return 1
	}
	return nums[0]
}

// PagerMax returns the largest page number in the window.
func (p RecommendedPage) PagerMax() int {
	nums := p.PagerNums()
	if len(nums) == 0 {
		return 1
	}
	return nums[len(nums)-1]
}

// PagerShowFirst reports whether the leading "1" link renders before the window
// (v11 page_num_min > 1).
func (p RecommendedPage) PagerShowFirst() bool { return p.PagerMin() > 1 }

// PagerFirstEllipsis reports whether an ellipsis renders between "1" and the
// window (v11 page_num_min > 2).
func (p RecommendedPage) PagerFirstEllipsis() bool { return p.PagerMin() > 2 }

// PagerShowLast reports whether the trailing total link renders after the
// window (v11 page_num_max < total).
func (p RecommendedPage) PagerShowLast() bool { return p.PagerMax() < p.TotalPage() }

// PagerLastEllipsis reports whether an ellipsis renders before the trailing
// total link (v11 page_num_max < total - 1).
func (p RecommendedPage) PagerLastEllipsis() bool { return p.PagerMax() < p.TotalPage()-1 }

// RenderRecommended executes the lulu recommended page template into w. Defaults are
// applied to a local copy (language, page title, empty text, page base and
// page number) so the embedded template can read fields directly without
// mutating the caller's RecommendedPage.
func RenderRecommended(w io.Writer, p RecommendedPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	if p.EmptyText == "" {
		p.EmptyText = defaultEmptyText
	}
	if p.PageBase == "" {
		p.PageBase = defaultPageBase
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = 1
	}
	return recTmpl.Execute(w, p)
}
