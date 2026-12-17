// Package type_index renders the lulu (噜噜视频) type/category browse page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed browse-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/lulu/html/type/index.twig and its components
// latest_video_card.twig, browse_pager.twig, art/_show_body.twig and
// art/_novel_card.twig): the first screen (title, SEO metadata, header channel
// navigation, the card grid and the pagination) is fully server-rendered. The
// theme toggle, htmx fragment swapping, carousel and page-jump controls are
// progressive enhancement and are intentionally absent here so the first
// screen stays readable and navigable without JavaScript.
//
// v11's type/index.twig serves one route (/type/:id) in two shapes selected by
// the type's module id (mid): video types (mid 1) render the compact channel
// header plus the video card grid, while book types (mid 2 art, mid 12 manga)
// render the novel/manga card grid (art/_show_body.twig). Both shapes are
// covered by this package; the resolved data (names, hrefs, badges, tags,
// active states and pagination) arrives via the internal page API.
//
// Card links follow v11: a resolved URL wins; otherwise the href is derived
// from id (+ type_id for the /series/:id branch). Because this slice cannot
// reach the server-side url_rule engine, the fallback uses the v11
// factory-default rules (/play/{id}/1/1.html, /art/{id}.html, /manga/{id}.html);
// when a site overrides url_rule the internal page API must pre-resolve the
// card URL (the fallback only applies when URL is empty).
package type_index

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed type_index.html
var tmplFS embed.FS

var tmpl = template.Must(template.ParseFS(tmplFS, "type_index.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset. The placeholder cover
// images live under this prefix; the page API should emit the same
// server-resolved path, this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// Module discriminates the browsed type by content module, matching v11's
// type.mid: 1 video, 2 art (novel), 12 manga. An empty Module is rendered as a
// video type (the default /type/:id case).
type Module string

const (
	// ModuleVideo is a video type browse (v11 mid == 1).
	ModuleVideo Module = "video"
	// ModuleArt is a novel/art type browse (v11 mid == 2).
	ModuleArt Module = "art"
	// ModuleManga is a manga type browse (v11 mid == 12).
	ModuleManga Module = "manga"
)

// IsBook reports whether the module is a book (art or manga) browse.
func (m Module) IsBook() bool { return m == ModuleArt || m == ModuleManga }

// IsManga reports whether the module is the manga browse.
func (m Module) IsManga() bool { return m == ModuleManga }

// Page is the typed model for the lulu type browse first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// Title/TypeName/NavTypes/Items/Pagination are resolved by the internal page
// API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> fallback.
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty it falls back to SiteName.
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Module selects the browse shape: "", "video", "art" or "manga".
	Module Module `json:"module,omitempty"`
	// TypeName is the resolved category name: the card badge and section label
	// for video, the fallback <h1>/<h2> heading for book types (a hot sort
	// overrides it, see BookHeading).
	TypeName string `json:"type_name,omitempty"`
	// TypeID is the resolved type id (rendered as the data-type-id attribute and
	// used as the video card type_id fallback for the /series/:id branch).
	TypeID int64 `json:"type_id,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of vod
	// type ids whose cards link to /series/:id instead of /play/:id/1/1. The
	// internal page API resolves this from LuluThemeConfig; empty means no type
	// is treated as a series type.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// NavTypes are the resolved header channel entries for the video browse.
	// v11 renders 首页/热门 statically and then the top-level types from
	// mac_top_types(1, 24), filtering out e2e test types and inserting the
	// current child type after its parent — that resolution happens in the
	// internal page API, which marks Active on the current entry.
	NavTypes []NavItem `json:"nav_types,omitempty"`

	// Items are the card entries (video or book cards depending on Module).
	Items []Item `json:"items,omitempty"`

	// Pagination drives the server-rendered pager.
	Pagination Pagination `json:"pagination,omitempty"`

	// EmptyText is the video empty-state message; empty defaults to 暂无内容.
	EmptyText string `json:"empty_text,omitempty"`

	// Placeholder is the cover fallback image URL (v11 asset('images/placeholder/...')).
	// When empty, Render falls back to the built-in module-specific asset
	// (poster-1.svg / novel-cover.svg / manga-cover.svg).
	Placeholder string `json:"placeholder,omitempty"`
}

// IsBook reports whether this page renders the book (art/manga) shape.
func (p Page) IsBook() bool { return p.Module.IsBook() }

// IsManga reports whether this page renders the manga shape.
func (p Page) IsManga() bool { return p.Module.IsManga() }

// IsArt reports whether this page renders the novel/art shape.
func (p Page) IsArt() bool { return p.Module == ModuleArt }

// IsHotOrder reports whether the book browse is a popularity sort (v11
// art/_show_body.twig _is_hot = order == 'hits_week' or order == 'hits').
func (p Page) IsHotOrder() bool {
	o := p.Pagination.Order
	return o == "hits" || o == "hits_week"
}

// BookHeading returns the book shape <h1>/<h2>/intro heading (v11
// art/_show_body.twig _h1): a hot sort fixes it to 热门小说/热门漫画; otherwise
// TypeName, falling back to the module label (小说/漫画) when empty.
func (p Page) BookHeading() string {
	if p.IsHotOrder() {
		if p.IsManga() {
			return "热门漫画"
		}
		return "热门小说"
	}
	if p.TypeName != "" {
		return p.TypeName
	}
	if p.IsManga() {
		return "漫画"
	}
	return "小说"
}

// Name returns the card display name (v11 latest_video_card.twig _name =
// name|name_fallback).
func (p Page) Name(it Item) string {
	if it.Title != "" {
		return it.Title
	}
	return it.NameFallback
}

// VideoHref returns the video card link (v11 latest_video_card.twig): a
// resolved URL wins; otherwise a vod with an id links to /series/:id when its
// type is a series type, else to url_play(id,1,1) (the default url_rule
// /play/{id}/1/1.html); a card with neither URL nor id falls back to "#".
func (p Page) VideoHref(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID <= 0 {
		return "#"
	}
	tid := it.TypeID
	if tid == 0 {
		tid = p.TypeID
	}
	if p.hasSeriesType(tid) {
		return "/series/" + strconv.FormatInt(it.ID, 10)
	}
	return "/play/" + strconv.FormatInt(it.ID, 10) + "/1/1.html"
}

// BookHref returns the book card link (v11 art/_novel_card.twig): a card with
// an id links to url_manga/url_art (default url_rule /manga/{id}.html and
// /art/{id}.html); otherwise "#".
func (p Page) BookHref(it Item) string {
	if it.ID <= 0 {
		return "#"
	}
	if p.IsManga() {
		return "/manga/" + strconv.FormatInt(it.ID, 10) + ".html"
	}
	return "/art/" + strconv.FormatInt(it.ID, 10) + ".html"
}

func (p Page) hasSeriesType(tid int64) bool {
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

// VideoPic returns the video card cover (v11 latest_video_card.twig _pic =
// pic|pic_thumb).
func (p Page) VideoPic(it Item) string {
	if it.Pic != "" {
		return it.Pic
	}
	return it.PicThumb
}

// BookPic returns the book card cover (v11 art/_novel_card.twig _pic =
// pic_thumb|pic, trimmed).
func (p Page) BookPic(it Item) string {
	pic := strings.TrimSpace(it.PicThumb)
	if pic == "" {
		pic = strings.TrimSpace(it.Pic)
	}
	return pic
}

// PlaceholderSrc returns the cover fallback image URL (v11 asset() for
// poster-1.svg / novel-cover.svg / manga-cover.svg by module). An explicit
// Placeholder wins; otherwise the built-in asset path is used.
func (p Page) PlaceholderSrc() string {
	if p.Placeholder != "" {
		return p.Placeholder
	}
	name := "images/placeholder/poster-1.svg"
	if p.IsManga() {
		name = "images/placeholder/manga-cover.svg"
	} else if p.IsArt() {
		name = "images/placeholder/novel-cover.svg"
	}
	return defaultAssetBase + "/" + name
}

// VideoCoverSrc returns the video card <img> src: the resolved poster, or the
// placeholder when the poster is empty or a "no pic" sentinel. v11 always
// renders an <img> for a card, so this never returns an empty string.
func (p Page) VideoCoverSrc(it Item) string {
	pic := p.VideoPic(it)
	if isNoPic(pic) {
		return p.PlaceholderSrc()
	}
	return pic
}

// BookCoverSrc returns the book card <img> src (v11 art/_novel_card.twig):
// pic_thumb|pic, else the module placeholder on a "no pic" sentinel.
func (p Page) BookCoverSrc(it Item) string {
	pic := p.BookPic(it)
	if isNoPic(pic) {
		return p.PlaceholderSrc()
	}
	return pic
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

// NavItem is one header channel link.
type NavItem struct {
	Name   string `json:"name"`
	Href   string `json:"href"`
	Active bool   `json:"active,omitempty"`
}

// Item is one card entry. It embeds page.Item (Title/URL) and adds the v11
// video/book card display fields. For video modules the Title/URL/Pic/Tags
// fields are used; for book modules the ID/Pic/Meta/Chapter/Remarks fields are
// used.
type Item struct {
	page.Item
	// NameFallback is the video card display-name fallback (v11 name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// ID is the content id used to derive the link when URL is empty (v11
	// it.id/item.id).
	ID int64 `json:"id,omitempty"`
	// TypeID is the item's type id (v11 it.type_id), used by the /series/:id
	// branch; falls back to Page.TypeID when zero.
	TypeID int64 `json:"type_id,omitempty"`
	// Pic is the poster / cover image (v11 pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Tags are the video card tag chips (v11 latest_video_card.twig _tags,
	// resolved from it.class by the page API); only the first 3 are rendered.
	Tags []string `json:"tags,omitempty"`
	// Meta is the book card's first class/category label (v11 item.classes[0]
	// fallback item.class).
	Meta string `json:"meta,omitempty"`
	// Chapter is the book card's latest chapter line.
	Chapter string `json:"chapter,omitempty"`
	// Remarks is the book card's status badge.
	Remarks string `json:"remarks,omitempty"`
}

// LimitedTags returns at most the first 3 tags (v11 latest_video_card.twig
// _tags|slice(0, 3)).
func (it Item) LimitedTags() []string {
	if len(it.Tags) <= 3 {
		return it.Tags
	}
	return it.Tags[:3]
}

// Pagination is the pager state. Page/TotalPages are clamped on use, matching
// v11 browse_pager.twig; Order, when non-empty, is prepended to every page
// href as "?order=<order>&page=N" (v11 _show_body.twig _order, e.g. "hits",
// "hits_week" or "time"). The video shape never sets Order and renders plain
// "?page=N" links.
type Pagination struct {
	Page       int    `json:"page,omitempty"`
	TotalPages int    `json:"total_pages,omitempty"`
	Order      string `json:"order,omitempty"`
}

func (p Pagination) normalize() Pagination {
	total := p.TotalPages
	if total < 1 {
		total = 1
	}
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return Pagination{Page: cur, TotalPages: total, Order: p.Order}
}

// HasPrev reports whether a previous page link must be rendered.
func (p Pagination) HasPrev() bool { return p.normalize().Page > 1 }

// HasNext reports whether a next page link must be rendered.
func (p Pagination) HasNext() bool { n := p.normalize(); return n.Page < n.TotalPages }

// PrevHref returns the previous page href, or "" when on the first page.
func (p Pagination) PrevHref() string {
	n := p.normalize()
	if n.Page <= 1 {
		return ""
	}
	return p.href(n.Page - 1)
}

// NextHref returns the next page href, or "" when on the last page.
func (p Pagination) NextHref() string {
	n := p.normalize()
	if n.Page >= n.TotalPages {
		return ""
	}
	return p.href(n.Page + 1)
}

// CurPage returns the clamped current page.
func (p Pagination) CurPage() int { return p.normalize().Page }

// Total returns the clamped total page count.
func (p Pagination) Total() int { return p.normalize().TotalPages }

func (p Pagination) href(n int) string {
	if p.Order != "" {
		return "?order=" + p.Order + "&page=" + strconv.Itoa(n)
	}
	return "?page=" + strconv.Itoa(n)
}

// PageLink is one numbered pager entry (current page has Active set).
type PageLink struct {
	Num    int
	Href   string
	Active bool
}

// PageLinks returns the windowed page-number links (up to 5), faithful to
// browse_pager.twig's non-template branch (no page_url/prefix) used by the
// video shape.
func (p Pagination) PageLinks() []PageLink {
	n := p.normalize()
	if n.TotalPages <= 1 {
		return nil
	}
	from := n.Page - 2
	if from < 1 {
		from = 1
	}
	to := from + 4
	if to > n.TotalPages {
		to = n.TotalPages
	}
	from = to - 4
	if from < 1 {
		from = 1
	}
	out := make([]PageLink, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, PageLink{Num: i, Href: p.href(i), Active: i == n.Page})
	}
	return out
}

// BookPageEntry is one numbered page link or an ellipsis separator for the
// book (novel/manga) pager, faithful to v11 mac_paging(half:5) plus the
// browse_pager.twig page_url branch (first/last page links and "…" gaps).
type BookPageEntry struct {
	Num      int    // page number; 0 for an ellipsis separator
	Href     string // link href; empty for ellipsis and the current page
	Active   bool   // current page marker
	Ellipsis bool   // rendered as a "…" separator, not a link
}

// BookPageEntries returns the numbered page entries for the book pager: the
// mac_paging(half:5) window plus leading/trailing first/last page links and
// ellipsis gaps (v11 browse_pager.twig page_url branch).
func (p Pagination) BookPageEntries() []BookPageEntry {
	n := p.normalize()
	total := n.TotalPages
	if total <= 1 {
		return nil
	}
	nums, min, max := macPagingWindow(total, n.Page, 5)
	out := make([]BookPageEntry, 0, len(nums)+4)
	if min > 1 {
		out = append(out, BookPageEntry{Num: 1, Href: p.href(1), Active: n.Page == 1})
		if min > 2 {
			out = append(out, BookPageEntry{Ellipsis: true})
		}
	}
	for _, num := range nums {
		out = append(out, BookPageEntry{Num: num, Href: p.href(num), Active: num == n.Page})
	}
	if max < total {
		if max < total-1 {
			out = append(out, BookPageEntry{Ellipsis: true})
		}
		out = append(out, BookPageEntry{Num: total, Href: p.href(total), Active: n.Page == total})
	}
	return out
}

// macPagingWindow replicates v11 PageBuilderMacPaging::pageParam's page_num
// window for the given total/current/half (half defaults to 5, matching
// browse_pager.twig's mac_paging call). It returns the window page numbers and
// their min/max.
func macPagingWindow(total, cur, half int) (nums []int, min, max int) {
	if total <= 0 {
		return nil, 1, 1
	}
	if half < 1 {
		half = 5
	}
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	if total <= half {
		nums = make([]int, 0, total)
		for i := 1; i <= total; i++ {
			nums = append(nums, i)
		}
		return nums, 1, total
	}
	left := half / 2
	right := total - half
	switch {
	case cur <= left:
		nums = make([]int, 0, half)
		for i := 1; i <= half; i++ {
			nums = append(nums, i)
		}
	case cur > right:
		nums = make([]int, 0, total-right+1)
		for i := right; i <= total; i++ {
			nums = append(nums, i)
		}
	default:
		nums = make([]int, 0, half+1)
		for i := cur - left; i <= cur+left; i++ {
			nums = append(nums, i)
		}
	}
	return nums, nums[0], nums[len(nums)-1]
}

// Render executes the lulu type browse template into w.
func Render(w io.Writer, p Page) error {
	return tmpl.Execute(w, p)
}
