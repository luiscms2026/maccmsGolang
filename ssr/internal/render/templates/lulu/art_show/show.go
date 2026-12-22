// Package art_show renders the lulu (噜噜视频) theme novel channel list page
// (v11 theme/lulu/html/art/show.twig + art/_show_body.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed show-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme/page — that wiring is pending integration (待联调).
//
// Faithful to v11 art/show.twig (+ art/_show_body.twig, art/_novel_card.twig
// and widget/browse_pager.twig): the document title/SEO metadata, the
// "NOVEL CATEGORY" intro, the single server-rendered novel card grid, the
// mac_paging(half:5) pager and the bottom tabbar are all produced without
// JavaScript. The page-level lulu-novels.css stylesheet is emitted both as a
// <head> <link rel="stylesheet"> (v11 show.twig page_css block) and as the
// page wrapper's data-k-novel-css attribute (v11 _show_body.twig). Two v11
// components are intentionally absent:
//
//   - art/_popup_ad.twig → intentionally absent: it renders an ad slot driven
//     by ads_visible()/ad_slot_rows('弹窗广告') plus a JS-only close button,
//     so it is neither no-JS-readable nor owned by this slice's data flow.
//   - art/_novel_softnav.twig → intentionally absent: it is a pure <script>
//     (htmx/soft-nav progressive enhancement), so it cannot appear in a
//     JavaScript-free first screen.
//
// The first 8 cards load eagerly and the rest lazily (v11 _show_body.twig
// `loading: loop.index <= 8 ? 'eager' : 'lazy'`).
//
// Card links follow v11 _novel_card.twig: a resolved URL wins; otherwise an id
// links to url_art(id) (the default url_rule /art/{id}.html); a card with
// neither URL nor id falls back to "#". Because this slice cannot reach the
// server-side url_rule engine, the fallback uses the v11 factory-default art
// rule; when a site overrides url_rule the internal page API must pre-resolve
// Card.URL (the fallback only applies when URL is empty).
//
// The sort order is a single page-level value (v11 `param.by|default(param.order)`,
// see V10PageContext::requestMacParam): it drives the hot heading/tabbar
// suppression and the pager's `order=` href prefix from the same source, so no
// v11-impossible heading/pager combination can be produced. The pager always
// emits `order=` (never `by=`) in its links, matching v11 _show_body.twig.
package art_show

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

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// novelCSS is the v11 built-in lulu novels stylesheet URL (art/show.twig
// page_css block and art/_show_body.twig data-k-novel-css attribute:
// asset('css/lulu-novels.css')?v=1794764500).
const novelCSS = defaultAssetBase + "/css/lulu-novels.css?v=1794764500"

// placeholderArt is the novel-card no-pic placeholder asset (v11 _ph for the
// art module: images/placeholder/novel-cover.svg).
const placeholderArt = defaultAssetBase + "/images/placeholder/novel-cover.svg"

// Zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "文章"    // v11 i18n pt_art (zh-Hans)
	defaultEmptyName = "未命名小说" // v11 _novel_card.twig unnamed fallback
	hotNovelHeading  = "热门小说"  // v11 art/show.twig _is_hot h1
)

// Page is the typed model for the lulu novel channel list ("/art/show") first
// screen. Every field that reaches the browser is escaped contextually by
// html/template.
//
// Order/TypeName/PageTitle/Items/Pagination are resolved by the internal page
// API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// ArtName is the SEO article name (v11 theme('seos').arti_name). When
	// non-empty it becomes the whole <title> with no site suffix (v11
	// art/show.twig title block); otherwise the title falls back to
	// "{Heading} - {SiteName}".
	ArtName string `json:"art_name,omitempty"`
	// TypeName is the resolved category name (v11 type.name), the first
	// non-hot <h1> fallback. v11 ModuleShow::channelTypeRow always yields an
	// empty name for the module-level /art/show, so in practice Heading falls
	// through to PageTitle / pt_art.
	TypeName string `json:"type_name,omitempty"`
	// PageTitle is the <h1>/title fallback (v11 page_title), empty defaults to
	// "文章" (v11 pt_art zh-Hans).
	PageTitle string `json:"page_title,omitempty"`
	// Order is the resolved sort (v11 param.by|default(param.order)), one of
	// "", "time", "hits" or "hits_week"; "hits"/"hits_week" mark a hot sort.
	// It is the single source for both the hot heading/tabbar suppression and
	// the pager's order= href prefix.
	Order string `json:"order,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Items are the novel cards in the grid (v11 items, order applied).
	Items []Card `json:"items,omitempty"`
	// Pagination drives the server-rendered pager (v11 pagination.page /
	// pagination.total_pages).
	Pagination Pagination `json:"pagination,omitempty"`

	// LiveEnabled controls the 直播 entry in the bottom tabbar (issue #2322).
	// A nil pointer means "not configured" and, matching the Twig guard
	// "lulu_live_enabled is not defined or lulu_live_enabled", the entry is
	// shown.
	LiveEnabled *bool `json:"live_enabled,omitempty"`
}

// Card is one novel card (v11 art/_novel_card.twig). It reuses the v11 art
// list-item shape one-for-one (id/name/pic/pic_thumb/remarks/latest_chapter)
// plus the pre-resolved URL and the first-class meta label. The show page
// always renders the meta line when present (v11 show_meta: true).
type Card struct {
	// ID is the content id used to derive the link when URL is empty.
	ID int64 `json:"id,omitempty"`
	// Name is the novel name (v11 item.name).
	Name string `json:"name,omitempty"`
	// URL is the pre-resolved detail link (v11 url_art(id)); it always wins
	// over the id derivation.
	URL string `json:"url,omitempty"`
	// Pic is the cover image (v11 item.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback, preferred over Pic (v11
	// pic_thumb|pic).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the status badge (v11 item.remarks).
	Remarks string `json:"remarks,omitempty"`
	// LatestChapter is the latest-chapter line (v11 item.latest_chapter).
	LatestChapter string `json:"latest_chapter,omitempty"`
	// Meta is the first class/category label (v11 classes[0] fallback
	// item.class), pre-resolved by the page API and rendered when present.
	Meta string `json:"meta,omitempty"`
}

// Pagination is the raw pager state supplied by the page API (v11
// pagination.page / pagination.total_pages). Page/TotalPages are clamped by
// Page.Pager; the sort order is held on Page.Order (single source).
type Pagination struct {
	Page       int `json:"page,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
}

// Pager is the resolved pager view model (v11 browse_pager.twig): the clamped
// current/total page plus the page-level sort order used to build every page
// href. It is derived from Page via Page.Pager so the pager can never drift
// from the hot-heading sort.
type Pager struct {
	Cur   int
	Total int
	Order string
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// IsHotOrder reports whether the list is a popularity sort (v11 _is_hot =
// order == 'hits_week' or order == 'hits').
func (p Page) IsHotOrder() bool {
	return p.Order == "hits" || p.Order == "hits_week"
}

// Heading returns the intro/heading text (v11 _h1): a hot sort fixes it to
// 热门小说; otherwise the resolved type name, falling back to PageTitle and
// finally the module label 文章 (v11 pt_art).
func (p Page) Heading() string {
	if p.IsHotOrder() {
		return hotNovelHeading
	}
	if p.TypeName != "" {
		return p.TypeName
	}
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocTitle builds the document <title> (v11 art/show.twig title block): the
// SEO article name (ArtName) wins and is emitted with no site suffix;
// otherwise "{Heading} - {SiteName}". v11 always emits the " - " separator,
// even when the site name is empty.
func (p Page) DocTitle() string {
	if p.ArtName != "" {
		return p.ArtName
	}
	return p.Heading() + " - " + p.SiteName
}

// ShowTabbar reports whether the bottom tabbar must be rendered. v11 hides it
// only on a hot sort (hide_tabbar = _order_q is hits_week or hits).
func (p Page) ShowTabbar() bool {
	return !p.IsHotOrder()
}

// NovelCSS returns the lulu-novels.css asset URL (v11 show.twig page_css block
// and _show_body.twig data-k-novel-css attribute).
func (Page) NovelCSS() string { return novelCSS }

// CardLoading returns the <img> loading attribute (v11 _show_body.twig
// `loop.index <= 8 ? 'eager' : 'lazy'`): the first 8 cards load eagerly, the
// rest lazily.
func (Page) CardLoading(i int) string {
	if i < 8 {
		return "eager"
	}
	return "lazy"
}

// Pager returns the resolved pager state: the clamped current/total page and
// the page-level sort order (v11 browse_pager.twig + _show_body.twig _order).
func (p Page) Pager() Pager {
	total := p.Pagination.TotalPages
	if total < 1 {
		total = 1
	}
	cur := p.Pagination.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return Pager{Cur: cur, Total: total, Order: p.Order}
}

// DisplayName returns the card display name (v11: the name, or 未命名小说
// when empty).
func (c Card) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return defaultEmptyName
}

// CoverSrc returns the <img> src: the trimmed pic_thumb|pic, or the novel
// placeholder on a "no pic" sentinel (v11 _src/_is_nopic). v11 always renders
// an <img> for a card, so this never returns an empty string.
func (c Card) CoverSrc() string {
	pic := strings.TrimSpace(c.PicThumb)
	if pic == "" {
		pic = strings.TrimSpace(c.Pic)
	}
	if isNoPic(pic) {
		return placeholderArt
	}
	return pic
}

// Href returns the card link (v11 _novel_card.twig _href): a resolved URL
// wins; otherwise an id links to url_art(id) (the default url_rule
// /art/{id}.html); a card with neither URL nor id falls back to "#".
func (c Card) Href() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return "/art/" + strconv.FormatInt(c.ID, 10) + ".html"
	}
	return "#"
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

func (p Pager) orderPrefix() string {
	if p.Order != "" {
		return "order=" + p.Order + "&"
	}
	return ""
}

// href builds a resolved page link (v11 mac_url_page of _novel_pg_url).
func (p Pager) href(n int) string {
	return "?" + p.orderPrefix() + "page=" + strconv.Itoa(n)
}

// PageURLTemplate returns the pager's page-url template with the PAGELINK
// placeholder (v11 _novel_pg_url), carried on data-page-url.
func (p Pager) PageURLTemplate() string {
	return "?" + p.orderPrefix() + "page=PAGELINK"
}

// PageSp returns the data-page-sp separator marker (v11 page_sp default "-").
func (Pager) PageSp() string { return "-" }

// HasPrev reports whether a previous page link must be rendered.
func (p Pager) HasPrev() bool { return p.Cur > 1 }

// HasNext reports whether a next page link must be rendered.
func (p Pager) HasNext() bool { return p.Cur < p.Total }

// PrevHref returns the previous page href, or "" when on the first page.
func (p Pager) PrevHref() string {
	if p.Cur <= 1 {
		return ""
	}
	return p.href(p.Cur - 1)
}

// NextHref returns the next page href, or "" when on the last page.
func (p Pager) NextHref() string {
	if p.Cur >= p.Total {
		return ""
	}
	return p.href(p.Cur + 1)
}

// CurPage returns the clamped current page.
func (p Pager) CurPage() int { return p.Cur }

// PagerUID returns the pager jump-input id (v11 _uid = 'lulu-pg-' ~ cur ~ '-'
// ~ total).
func (p Pager) PagerUID() string {
	return "lulu-pg-" + strconv.Itoa(p.Cur) + "-" + strconv.Itoa(p.Total)
}

// BookPageEntry is one numbered page link or an ellipsis separator for the
// pager, faithful to v11 mac_paging(half:5) plus the browse_pager.twig
// page_url branch (first/last page links and "…" gaps).
type BookPageEntry struct {
	Num      int    // page number; 0 for an ellipsis separator
	Href     string // link href; empty for ellipsis and the current page
	Active   bool   // current page marker
	Ellipsis bool   // rendered as a "…" separator, not a link
}

// BookPageEntries returns the numbered page entries: the mac_paging(half:5)
// window plus leading/trailing first/last page links and ellipsis gaps (v11
// browse_pager.twig page_url branch).
func (p Pager) BookPageEntries() []BookPageEntry {
	total := p.Total
	if total <= 1 {
		return nil
	}
	nums, min, max := macPagingWindow(total, p.Cur, 5)
	out := make([]BookPageEntry, 0, len(nums)+4)
	if min > 1 {
		out = append(out, BookPageEntry{Num: 1, Href: p.href(1), Active: p.Cur == 1})
		if min > 2 {
			out = append(out, BookPageEntry{Ellipsis: true})
		}
	}
	for _, num := range nums {
		out = append(out, BookPageEntry{Num: num, Href: p.href(num), Active: num == p.Cur})
	}
	if max < total {
		if max < total-1 {
			out = append(out, BookPageEntry{Ellipsis: true})
		}
		out = append(out, BookPageEntry{Num: total, Href: p.href(total), Active: p.Cur == total})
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

// LiveShown reports whether the 直播 tabbar entry must be rendered. A nil
// LiveEnabled means "not configured" and defaults to shown, matching the v11
// live_enabled default of true.
func (p Page) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

// Render executes the lulu novel channel list template into w. Defaults are
// applied to a local copy (language and page title) so the embedded template
// can read fields directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return showTmpl.Execute(w, p)
}
