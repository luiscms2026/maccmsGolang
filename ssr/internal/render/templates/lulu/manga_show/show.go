// Package manga_show renders the lulu (噜噜视频) theme "全部漫画" (manga show)
// module filter list page (v11 theme/lulu/html/manga/show.twig and its
// art/_show_body.twig + art/_novel_card.twig + widget/browse_pager.twig
// components) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed show page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme/page — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// v11 route: GET /manga/show and /:lang/manga/show -> ModuleShow/manga
// (app/web/route/route.php:127-128); channel_base is therefore "/manga/show".
// The controller passes the module type row with an empty name, so the page
// heading resolves to "漫画" (i18n pt_manga) unless the list is a popularity
// sort (order hits / hits_week), in which case it becomes "热门漫画" — exactly
// the _h1 computation in show.twig/_show_body.twig.
//
// Faithful to v11: the document title/SEO metadata, the MANGA CATEGORY intro
// header (eyebrow + <h1> + description), the single section with the manga
// card grid (status badge, name, meta and latest-chapter lines), the empty
// state and the server-rendered pager are all produced without JavaScript. The
// theme's card grid data-layout-index and the first-8-cards eager loading are
// preserved; the pager jump input (data-lulu-pager-jump) and the htmx
// data-k-novel-css injection are progressive enhancement and are intentionally
// absent here so the first screen stays readable and navigable (prev/next and
// the numbered page links are real links) without JS.
//
// Card links follow v11 art/_novel_card.twig: a resolved URL wins; otherwise an
// id links to url_manga(id) (the default url_rule /manga/{id}.html); a card
// with neither URL nor id falls back to "#". Because this slice cannot reach
// the server-side url_rule engine, the fallback uses the v11 factory-default
// manga rule; when a site overrides url_rule the internal page API must
// pre-resolve Card.URL (the fallback only applies when URL is empty).
//
// One deliberate note: the manga list items served by MangaPublicService::list
// do not carry `classes`/`class` or `latest_chapter` (those are detail-only
// fields), so in practice the card renders only its name and status badge. The
// Card model still mirrors the full _novel_card.twig shape (meta + chapter
// lines) so the integrator can map an enriched item straight in.
package manga_show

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
// the built-in pack resolves to /theme/{pack}/asset. The manga card no-pic
// placeholder lives under this prefix; the page API should emit the same
// server-resolved path, this constant is the built-in fallback.
const defaultAssetBase = "/theme/lulu/asset"

// placeholderManga is the manga card no-pic placeholder asset (v11 _ph for the
// manga module: images/placeholder/manga-cover.svg).
const placeholderManga = defaultAssetBase + "/images/placeholder/manga-cover.svg"

// Zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "漫画" // v11 i18n pt_manga
	defaultEmptyName = "未命名漫画"
	hotHeading       = "热门漫画" // hardcoded in show.twig/_show_body.twig
)

// ShowPage is the typed model for the lulu manga show list first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type ShowPage struct {
	// SiteName is the brand/site name used as the document-title suffix
	// (v11: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// TypeName is the resolved category name (v11 _type.name). For the
	// ModuleShow/manga route this is empty and the heading falls back to
	// PageTitle ("漫画").
	TypeName string `json:"type_name,omitempty"`
	// PageTitle is the heading fallback (v11 page_title default pt_manga,
	// zh-Hans "漫画"); empty defaults to "漫画".
	PageTitle string `json:"page_title,omitempty"`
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
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). A
	// single-language site renders none.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Items are the manga cards in the grid (v11 items).
	Items []Card `json:"items,omitempty"`
	// Pagination drives the server-rendered pager (v11 pagination). Order is
	// the resolved v11 `param.by|param.order` value (e.g. "hits",
	// "hits_week", "time"); a non-empty Order makes the page a popularity
	// sort (热门漫画 heading + hidden tabbar) and prefixes pager hrefs with
	// "?order=<order>&page=N".
	Pagination Pagination `json:"pagination,omitempty"`

	// LiveEnabled controls the 直播 entry in the bottom tabbar (issue #2322).
	// A nil pointer means "not configured" and, matching the Twig guard
	// "lulu_live_enabled is not defined or lulu_live_enabled", the entry is
	// shown.
	LiveEnabled *bool `json:"live_enabled,omitempty"`
}

// Card is one manga card (v11 art/_novel_card.twig). It mirrors the
// item.id/name/pic/pic_thumb/remarks/classes/class/latest_chapter shape plus
// the pre-resolved URL.
type Card struct {
	// ID is the content id used to derive the link when URL is empty.
	ID int64 `json:"id,omitempty"`
	// Name is the manga name (v11 item.name).
	Name string `json:"name,omitempty"`
	// URL is the pre-resolved detail link (v11 url_manga(id)); it always wins
	// over the id derivation.
	URL string `json:"url,omitempty"`
	// Pic is the cover image (v11 item.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback, preferred over Pic (v11
	// pic_thumb|pic).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Remarks is the status badge (v11 item.remarks).
	Remarks string `json:"remarks,omitempty"`
	// Meta is the first class/category label (v11 item.classes[0] fallback
	// item.class), pre-resolved by the page API.
	Meta string `json:"meta,omitempty"`
	// LatestChapter is the latest-chapter line (v11 item.latest_chapter).
	LatestChapter string `json:"latest_chapter,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Pagination is the pager state. Page/TotalPages are clamped on use, matching
// v11 browse_pager.twig; Order, when non-empty, is prepended to every page
// href as "?order=<order>&page=N" (v11 _show_body.twig _order).
type Pagination struct {
	Page       int    `json:"page,omitempty"`
	TotalPages int    `json:"total_pages,omitempty"`
	Order      string `json:"order,omitempty"`
}

// LangOr returns the html lang attribute, defaulting to DefaultLang.
func (p ShowPage) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// IsHotOrder reports whether the list is a popularity sort (v11 _is_hot =
// order == 'hits_week' or order == 'hits').
func (p ShowPage) IsHotOrder() bool {
	o := p.Pagination.Order
	return o == "hits" || o == "hits_week"
}

// Heading returns the page <h1>/<h2> and intro heading (v11 _h1): a hot sort
// fixes it to 热门漫画; otherwise TypeName, falling back to PageTitle (default
// "漫画").
func (p ShowPage) Heading() string {
	if p.IsHotOrder() {
		return hotHeading
	}
	if p.TypeName != "" {
		return p.TypeName
	}
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocTitle returns the document <title> (v11 block title `{{ _h1 }} - {{
// _doc_site }}`). v11 always emits the " - " separator, even when the site
// name is empty.
func (p ShowPage) DocTitle() string {
	return p.Heading() + " - " + p.SiteName
}

// HideTabbar reports whether the bottom tabbar must be hidden (v11 show.twig
// `hide_tabbar = true` for the hits/hits_week popularity sorts).
func (p ShowPage) HideTabbar() bool { return p.IsHotOrder() }

// LiveShown reports whether the 直播 tabbar entry must be rendered. A nil
// LiveEnabled means "not configured" and defaults to shown, matching the v11
// live_enabled default of true.
func (p ShowPage) LiveShown() bool {
	return p.LiveEnabled == nil || *p.LiveEnabled
}

// LiveOn returns a non-nil pointer to true (直播 entry shown).
func LiveOn() *bool { b := true; return &b }

// LiveOff returns a non-nil pointer to false (直播 entry hidden).
func LiveOff() *bool { b := false; return &b }

// DisplayName returns the card display name (v11: the name, or 未命名漫画
// when empty).
func (c Card) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return defaultEmptyName
}

// CoverSrc returns the <img> src: the trimmed pic_thumb|pic, or the manga
// placeholder on a "no pic" sentinel (v11 _src/_is_nopic). v11 always renders
// an <img> for a card, so this never returns an empty string.
func (c Card) CoverSrc() string {
	pic := strings.TrimSpace(c.PicThumb)
	if pic == "" {
		pic = strings.TrimSpace(c.Pic)
	}
	if isNoPic(pic) {
		return placeholderManga
	}
	return pic
}

// Href returns the card link (v11 _novel_card.twig _href): a resolved URL
// wins; otherwise an id links to url_manga(id) (the default url_rule
// /manga/{id}.html); a card with neither URL nor id falls back to "#".
func (c Card) Href() string {
	if c.URL != "" {
		return c.URL
	}
	if c.ID > 0 {
		return "/manga/" + strconv.FormatInt(c.ID, 10) + ".html"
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

// PageEntry is one numbered page link or an ellipsis separator, faithful to
// v11 mac_paging(half:5) plus the browse_pager.twig page_url branch (first /
// last page links and "…" gaps).
type PageEntry struct {
	Num      int    // page number; 0 for an ellipsis separator
	Href     string // link href; empty for ellipsis and the current page
	Active   bool   // current page marker
	Ellipsis bool   // rendered as a "…" separator, not a link
}

// PageEntries returns the numbered page entries for the pager: the
// mac_paging(half:5) window plus leading/trailing first/last page links and
// ellipsis gaps (v11 browse_pager.twig page_url branch).
func (p Pagination) PageEntries() []PageEntry {
	n := p.normalize()
	total := n.TotalPages
	if total <= 1 {
		return nil
	}
	nums, min, max := macPagingWindow(total, n.Page, 5)
	out := make([]PageEntry, 0, len(nums)+4)
	if min > 1 {
		out = append(out, PageEntry{Num: 1, Href: p.href(1), Active: n.Page == 1})
		if min > 2 {
			out = append(out, PageEntry{Ellipsis: true})
		}
	}
	for _, num := range nums {
		out = append(out, PageEntry{Num: num, Href: p.href(num), Active: num == n.Page})
	}
	if max < total {
		if max < total-1 {
			out = append(out, PageEntry{Ellipsis: true})
		}
		out = append(out, PageEntry{Num: total, Href: p.href(total), Active: n.Page == total})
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

// Render executes the lulu manga show template into w. Defaults (language and
// page title) are applied to a local copy so the embedded template can read
// fields directly without mutating the caller's ShowPage.
func Render(w io.Writer, p ShowPage) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.PageTitle == "" {
		p.PageTitle = defaultPageTitle
	}
	return showTmpl.Execute(w, p)
}
