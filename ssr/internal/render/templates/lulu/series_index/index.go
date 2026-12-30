// Package series_index renders the lulu (噜噜视频) theme series list page
// (`/series`, v11 `Series::index` → `theme/lulu/html/series/index.twig`) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed list-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route or shared model.
//
// Faithful to v11 theme/lulu/html/series/index.twig and its components
// (widget/cover_ratio.twig, widget/icon.twig, widget/browse_pager.twig and the
// layout/base.twig document-shell essentials): the compact section header
// (back / 剧集 title / search / theme toggle), the keyword search form, the
// "全部剧集 · N 部" summary, the vv-video-card grid and the server-rendered
// pager are all produced without JavaScript. The theme's htmx fragment
// swapping, the pager jump control and the theme-toggle icon swap are
// progressive enhancement and are intentionally absent here so the first
// screen stays readable and navigable (prev/next are real links, the search
// form is a real GET) without JS.
//
// Card data shape follows v11 Series::mapSeriesCard: each item carries an
// already-resolved href (`/series/{id}` or "#"), the display title, the
// already-resolved poster image (the `img_url` filter is applied by the
// provider), the corner badge and the update tag. The renderer never invents a
// URL scheme and never re-resolves image URLs.
//
// The series page is not one of v11's `social_meta` kinds (vod/art/topic/
// actor), so no Open Graph / Twitter / JSON-LD is emitted — only the document
// title, the description/keywords/canonical/robots meta and the hreflang
// alternates, exactly as the sibling lulu slices do.
package series_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageNum is the v11 pagination page floor.
	defaultPageNum = 1
	// pageTitle is the v11 title block prefix and page heading (剧集).
	pageTitle = "剧集"
	// pageSp is v11 PageBuilderMacPaging::DEFAULT_PAGE_SP, rendered as the
	// browse_pager data-page-sp attribute and used by mac_url_page.
	pageSp = "-"
	// pagePlaceholder is v11 PageBuilderMacPaging::PAGE_PLACEHOLDER.
	pagePlaceholder = "PAGELINK"
)

// Page is the typed model for the lulu series list first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// The resolved SEO fields (description/keywords/canonical/robots/alternates),
// the search keyword, the total count, the type cover ratio and the item/ad
// rows are produced by the internal page API before rendering (the SSR process
// never talks to business storage).
type Page struct {
	// SiteName is the site name (site.name) used as the document-site
	// fallback (v11 _doc_site = lulu_brand.name, else site.name).
	SiteName string `json:"site_name,omitempty"`
	// Brand is the lulu brand name (lulu_brand.name) preferred over SiteName
	// for the document site (v11 _doc_site).
	Brand string `json:"brand,omitempty"`
	// Description is the SEO meta description (v11 seo_meta, falling back to
	// the site description).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta, falling back to the
	// site keywords).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to DefaultLang.
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Keyword is the raw search keyword echoed into the search input (v11
	// series_keyword). The pager URL encodes it with the same RFC 3986
	// encoding Twig's url_encode filter uses.
	Keyword string `json:"keyword,omitempty"`
	// Total is the matching series count shown in the summary (v11
	// series_total).
	Total int `json:"total,omitempty"`
	// TypeID is the series type id (v11 series_type_id). When >0 and a cover
	// ratio is resolved, it drives the page-level --k-cover-ratio.
	TypeID int64 `json:"type_id,omitempty"`
	// CoverRatio is mac_type_cover(TypeID) -> {w,h}. A non-positive w or h
	// means "no configured ratio".
	CoverRatio CoverRatio `json:"cover_ratio,omitempty"`

	// Items are the series cards rendered in the grid (v11 series_items).
	Items []Card `json:"items,omitempty"`

	// Pagination drives the server-rendered pager (v11 series_page /
	// series_pages).
	Pagination Pagination `json:"pagination,omitempty"`

	// Ads are the series list ads (v11 lulu_series_ads.list, already gated by
	// ads_visible()). Each ad is only rendered when both Image and URL are
	// non-empty, matching the template's per-ad guard.
	Ads []Ad `json:"ads,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// CoverRatio is one mac_type_cover result (v11 widget/cover_ratio.twig).
type CoverRatio struct {
	W int `json:"w,omitempty"`
	H int `json:"h,omitempty"`
}

// Card is one series card (v11 Series::mapSeriesCard output consumed by
// series/index.twig). The provider pre-resolves Href (img_url for Pic and
// url_rule for Href), so the renderer only emits them.
type Card struct {
	// Title is the card display name (v11 it.title, equal to it.name).
	Title string `json:"title,omitempty"`
	// Pic is the already-resolved poster image URL (v11 it.pic|img_url).
	// Empty renders the vv-image--empty state (no <img>).
	Pic string `json:"pic,omitempty"`
	// Badge is the corner category badge (v11 it.badge).
	Badge string `json:"badge,omitempty"`
	// Tag is the update tag chip (v11 it.tag).
	Tag string `json:"tag,omitempty"`
	// Href is the resolved card link (v11 it.href: /series/{id} or "#").
	Href string `json:"href,omitempty"`
}

// Link returns the card link (v11 it.href). An empty href falls back to "#",
// mirroring mapSeriesCard's id-less branch.
func (c Card) Link() string {
	if c.Href != "" {
		return c.Href
	}
	return "#"
}

// HasPic reports whether the card renders an <img> (v11 `it.pic` guard).
func (c Card) HasPic() bool { return c.Pic != "" }

// Ad is one series list ad row (v11 lulu_series_ads.list entry, resolved from
// url|link, image, text|note by the provider).
type Ad struct {
	// URL is the ad target (v11 ad.url|ad.link).
	URL string `json:"url,omitempty"`
	// Image is the ad image (v11 ad.image|img_url).
	Image string `json:"image,omitempty"`
	// Label is the ad text (v11 ad.text|ad.note).
	Label string `json:"label,omitempty"`
}

// Pagination is the pager state (v11 series_page / series_pages).
type Pagination struct {
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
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
	return Pagination{Page: cur, TotalPages: total}
}

// DocSite returns the document site name: the lulu brand when set, else the
// site name (v11 _doc_site).
func (p Page) DocSite() string {
	if p.Brand != "" {
		return p.Brand
	}
	return p.SiteName
}

// DocTitle returns the document <title> (v11 title block `剧集 - {{ _doc_site }}`):
// "{pageTitle} - {site}" when a site name is present, otherwise just "{pageTitle}".
func (p Page) DocTitle() string {
	if s := p.DocSite(); s != "" {
		return pageTitle + " - " + s
	}
	return pageTitle
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// RowStyleAttr returns the page-level cover-ratio style value for the
// series-page wrapper (v11 series/index.twig): when TypeID > 0 and a cover
// ratio is resolved, "--k-cover-ratio: w / h;"; when TypeID > 0 but no ratio
// is resolved, empty (no style attribute); when TypeID <= 0, the literal
// default "--k-cover-ratio: 16 / 9; --vv-video-card-aspect-ratio: 16 / 9;".
//
// The value is composed solely from the integer cover dimensions (never from
// user or template input), so it is returned as template.CSS to emit the
// style attribute verbatim rather than run it through html/template's CSS
// context filter (which rejects CSS custom properties like --k-cover-ratio).
func (p Page) RowStyleAttr() template.CSS {
	if p.TypeID > 0 {
		if p.CoverRatio.W > 0 && p.CoverRatio.H > 0 {
			return template.CSS(fmt.Sprintf("--k-cover-ratio: %d / %d;", p.CoverRatio.W, p.CoverRatio.H))
		}
		return ""
	}
	return template.CSS("--k-cover-ratio: 16 / 9; --vv-video-card-aspect-ratio: 16 / 9;")
}

// pageURLTemplate builds the v11 `_series_pg_url`: "/series?keyword={encoded}&
// page=PAGELINK" (the keyword only when non-empty, URL-encoded with Twig's
// url_encode = PHP rawurlencode semantics).
func (p Page) pageURLTemplate() string {
	if p.Keyword != "" {
		return "/series?keyword=" + encodeQuery(p.Keyword) + "&page=" + pagePlaceholder
	}
	return "/series?page=" + pagePlaceholder
}

// PageURLTemplate returns the pager url template (v11 browse_pager page_url),
// rendered as the data-page-url attribute. The keyword is URL-encoded.
func (p Page) PageURLTemplate() string {
	return p.pageURLTemplate()
}

// PageURL resolves one pager link (v11 mac_url_page(page_url, n)).
func (p Page) PageURL(n int) string {
	return urlPage(p.pageURLTemplate(), n)
}

// HasPager reports whether the pager renders (v11 browse_pager renders only
// when total_pages > 1).
func (p Page) HasPager() bool { return p.Pagination.normalize().TotalPages > 1 }

// CurPage returns the clamped current page (v11 browse_pager _cur).
func (p Page) CurPage() int { return p.Pagination.normalize().Page }

// TotalPage returns the clamped total page count (v11 browse_pager _total).
func (p Page) TotalPage() int { return p.Pagination.normalize().TotalPages }

// HasPrev reports whether a previous page link must be rendered.
func (p Page) HasPrev() bool { return p.Pagination.normalize().Page > 1 }

// HasNext reports whether a next page link must be rendered.
func (p Page) HasNext() bool { n := p.Pagination.normalize(); return n.Page < n.TotalPages }

// PrevPage returns the previous page number (v11 _prev, floored at 1).
func (p Page) PrevPage() int {
	n := p.Pagination.normalize()
	if n.Page > 1 {
		return n.Page - 1
	}
	return 1
}

// NextPage returns the next page number (v11 _next, capped at the last page).
func (p Page) NextPage() int {
	n := p.Pagination.normalize()
	if n.Page < n.TotalPages {
		return n.Page + 1
	}
	return n.TotalPages
}

// PageLink is one numbered pager entry (current page has Active set) or an
// ellipsis separator (v11 browse_pager page_url branch: mac_paging half=5
// window plus leading/trailing first/last page links and "…" gaps).
type PageLink struct {
	Num      int  // page number; 0 for an ellipsis separator
	Active   bool // current page marker
	Ellipsis bool // rendered as a "…" separator, not a link
}

// PageLinks returns the numbered page entries for the pager.
func (p Page) PageLinks() []PageLink {
	n := p.Pagination.normalize()
	total := n.TotalPages
	if total <= 1 {
		return nil
	}
	nums, min, max := macPagingWindow(total, n.Page, 5)
	out := make([]PageLink, 0, len(nums)+4)
	if min > 1 {
		out = append(out, PageLink{Num: 1, Active: n.Page == 1})
		if min > 2 {
			out = append(out, PageLink{Ellipsis: true})
		}
	}
	for _, num := range nums {
		out = append(out, PageLink{Num: num, Active: num == n.Page})
	}
	if max < total {
		if max < total-1 {
			out = append(out, PageLink{Ellipsis: true})
		}
		out = append(out, PageLink{Num: total, Active: n.Page == total})
	}
	return out
}

// urlPage replicates v11 PageBuilderMacPaging::urlPage: replace "-PAGELINK"
// with "-num" (or "" for page 1) and then "PAGELINK" with the page number.
func urlPage(tpl string, num int) string {
	replacement := ""
	if num > 1 {
		replacement = pageSp + strconv.Itoa(num)
	}
	tpl = strings.ReplaceAll(tpl, pageSp+pagePlaceholder, replacement)
	return strings.ReplaceAll(tpl, pagePlaceholder, strconv.Itoa(num))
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

// encodeQuery percent-encodes a keyword for a GET query value using RFC 3986
// (space -> %20), matching Twig's url_encode filter (PHP rawurlencode) rather
// than url.QueryEscape's application/x-www-form-urlencoded '+' for spaces.
func encodeQuery(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Render executes the lulu series list template into w. Defaults are applied
// to a local copy (language and page number) so the embedded template can read
// fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.Pagination.Page < 1 {
		p.Pagination.Page = defaultPageNum
	}
	return indexTmpl.Execute(w, p)
}
