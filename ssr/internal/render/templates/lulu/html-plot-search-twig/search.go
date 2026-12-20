// Package plotsearch renders the lulu (噜噜视频) theme 分集剧情搜索页
// (GET /plot/search and GET /:lang/plot/search, v11 Plot::search() →
// theme/lulu/html/plot/search.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/lulu/html/plot/search.twig): the lulu plot search
// template is a three-line stub that extends lulu/html/_generic/list.twig and
// only sets page_title = T.t('pt_plot', lang) = "剧情". It defines no
// seo_module (unlike plot/index.twig), so the generic list shell resolves
// _seos_name to "" and the document title is "{page_title} - {site}", and the
// SEO keywords/description fall back to the site config (site.keywords /
// site.description) via widget/seo_meta.twig — the maccms.seo.plot values are
// NOT consulted on the search page. It also renders no keyword echo and no
// search form: the lulu generic list shell has no search box, and the wd the
// controller passes is only used server-side to filter the item list, never
// echoed to the browser (a deliberate divergence from the default theme, whose
// plot/search.twig renders "搜索：{wd} - 分集剧情 - site" and a keyword form).
//
// The rendered first screen is the generic list shell: the k-page back bar
// (back to "/"), the k-page__bar-title and <h1> ("剧情"), the k-grid of
// k-lcard cards (widget/content_card.twig) and the server-side browse pager
// (widget/browse_pager.twig) when more than one page; an empty result renders
// the k-rail-empty placeholder (暂无内容). The card links follow content_card
// .twig: a resolved URL wins; otherwise a vod with an id links to /series/:id
// when its type is a lulu series type, else to url_play(id,1,1) — the default
// url_rule /play/{id}/1/1.html; a card with neither URL nor id links to "#".
// The cover fallback is the lulu built-in poster-1.svg placeholder.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-plot-search-twig/*), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// The browse_pager jump field (data-lulu-pager-jump, needs JS), the cover
// ratio style attribute (cover_ratio.twig, resolved server-side via
// mac_type_cover and supplied by the page API as Item.CoverStyle) and the
// htmx/theme-toggle enhancement are progressive enhancement: the jump box is
// intentionally absent and the first screen stays readable and navigable
// without JavaScript via the real prev/next/page-number <a> links.
package plotsearch

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

// Defaults mirroring the v11 zh-Hans factory values.
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultPageTitle is T.t('pt_plot', 'zh-Hans') = "剧情", the page_title the
	// lulu plot search stub sets.
	defaultPageTitle = "剧情"
	// defaultEmptyText is the v11 _generic/list.twig empty_text default.
	defaultEmptyText = "暂无内容"

	// defaultAssetBase is the built-in lulu theme asset prefix (v11 asset() for
	// the built-in pack resolves to /theme/{pack}/asset).
	defaultAssetBase = "/theme/lulu/asset"
	// placeholderPoster is the vod card cover fallback (v11 content_card.twig
	// asset('images/placeholder/poster-1.svg') for a non-art/manga card).
	placeholderPoster = defaultAssetBase + "/images/placeholder/poster-1.svg"

	// playURLFmt is the v11 default url_rule.play template
	// (/play/{id}/{sid}/{nid}.html); url_play(id, 1, 1) is the card-link
	// fallback when a plot item carries no explicit URL.
	playURLFmt = "/play/%d/1/1.html"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one plot-video card entry (v11 content_card.twig it). It carries the
// display fields the v11 widget needs for a server-side k-lcard row.
type Item struct {
	// URL is the resolved card link; empty falls back to the /series/:id or
	// /play/{id}/1/1.html derivation from ID/TypeID.
	URL string `json:"url,omitempty"`
	// ID is the vod id (v11 it.id), used for the link derivation.
	ID int64 `json:"id,omitempty"`
	// TypeID is the item's type id (v11 it.type_id), used by the /series/:id
	// branch.
	TypeID int64 `json:"type_id,omitempty"`
	// Name is the card display name (v11 it.name).
	Name string `json:"name,omitempty"`
	// NameFallback is the display-name fallback (v11 it.name_fallback).
	NameFallback string `json:"name_fallback,omitempty"`
	// Pic is the poster image URL (v11 it.pic).
	Pic string `json:"pic,omitempty"`
	// PicThumb is the thumbnail fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Sub is the card meta line (v11 it.sub).
	Sub string `json:"sub,omitempty"`
	// Blurb is the meta-line fallback (v11 it.blurb).
	Blurb string `json:"blurb,omitempty"`
	// Year is the release year (v11 it.year), used in the meta fallback.
	Year string `json:"year,omitempty"`
	// Area is the region (v11 it.area), used in the meta fallback.
	Area string `json:"area,omitempty"`
	// Remarks is the status badge text (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// CoverStyle is the pre-resolved k-lcard poster style attribute (v11
	// cover_ratio.twig style_attr). Empty renders no style attribute.
	CoverStyle string `json:"cover_style,omitempty"`
}

// Page is the typed model for the lulu theme plot search first screen. Every
// field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle derives
	// "{PageTitle} - {SiteName}" (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 seo_meta.twig site
	// description fallback).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta.twig site keywords
	// fallback).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /plot/search or
	// /plot/search?page=N, made absolute by the integrator).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (v11, normally empty for the lulu
	// plot search stub).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates is the hreflang alternate set (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// PageTitle is the k-page bar title and <h1> text (v11 page_title =
	// T.t('pt_plot', lang)); empty defaults to "剧情".
	PageTitle string `json:"page_title,omitempty"`
	// EmptyText overrides the empty-state placeholder; empty defaults to
	// "暂无内容" (v11 _generic/list.twig empty_text).
	EmptyText string `json:"empty_text,omitempty"`

	// SeriesTypeIDs mirrors the v11 lulu_series_type_ids global: the set of vod
	// type ids whose cards link to /series/:id instead of /play/:id/1/1. Empty
	// means no type is treated as a series type.
	SeriesTypeIDs []int64 `json:"series_type_ids,omitempty"`

	// Items are the server-rendered plot-video cards (v11 items).
	Items []Item `json:"items,omitempty"`

	// Pagination drives the server-rendered browse pager.
	Pagination Pagination `json:"pagination,omitempty"`
}

// LangOr returns the <html lang>, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// PageTitleOr returns the page title, defaulting to "剧情" (v11 pt_plot).
func (p Page) PageTitleOr() string {
	if p.PageTitle != "" {
		return p.PageTitle
	}
	return defaultPageTitle
}

// DocumentTitle returns the document <title> (v11 list.twig title block):
// Title when set, otherwise "{PageTitle} - {SiteName}", otherwise PageTitle
// alone (PageTitle defaults to "剧情" when empty).
func (p Page) DocumentTitle() string {
	if p.Title != "" {
		return p.Title
	}
	pt := p.PageTitleOr()
	if p.SiteName != "" {
		return pt + " - " + p.SiteName
	}
	return pt
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无内容".
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
}

// Name returns the card display name (v11 content_card.twig
// _name = it.name|default(it.name_fallback)).
func (p Page) Name(it Item) string {
	if it.Name != "" {
		return it.Name
	}
	return it.NameFallback
}

// Href resolves the card link (v11 content_card.twig): the explicit URL wins;
// otherwise a vod with an id links to /series/:id when its type is a series
// type, else to url_play(id,1,1) (/play/{id}/1/1.html); otherwise "#".
func (p Page) Href(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID <= 0 {
		return "#"
	}
	if p.hasSeriesType(it.TypeID) {
		return "/series/" + strconv.FormatInt(it.ID, 10)
	}
	return fmt.Sprintf(playURLFmt, it.ID)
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

// Pic returns the trimmed poster source (v11 content_card.twig
// _pic = it.pic|default(it.pic_thumb)).
func (p Page) Pic(it Item) string {
	pic := strings.TrimSpace(it.Pic)
	if pic == "" {
		pic = strings.TrimSpace(it.PicThumb)
	}
	return pic
}

// CoverSrc returns the card <img> src: the resolved poster, or the built-in
// placeholder when the poster is empty or a "no pic" sentinel. v11 always
// renders an <img> for a card, so this never returns an empty string.
func (p Page) CoverSrc(it Item) string {
	pic := p.Pic(it)
	if isNoPic(pic) {
		return placeholderPoster
	}
	return pic
}

// Meta returns the card meta line (v11 content_card.twig _sub): it.sub /
// it.blurb win unless empty or equal to the name; otherwise it falls back to
// "{year} · {area}" / "{year}" / "{area}" / "".
func (p Page) Meta(it Item) string {
	sub := strings.TrimSpace(it.Sub)
	if sub == "" {
		sub = strings.TrimSpace(it.Blurb)
	}
	if sub != "" && sub != p.Name(it) {
		return sub
	}
	y := strings.TrimSpace(it.Year)
	area := strings.TrimSpace(it.Area)
	switch {
	case y != "" && y != "0" && area != "":
		return y + " · " + area
	case y != "" && y != "0":
		return y
	case area != "":
		return area
	default:
		return ""
	}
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

// Pagination is the browse pager state. Page/TotalPages are clamped on use,
// matching v11 browse_pager.twig; the plot search passes no page_url/prefix so
// every link is the plain "?page=N" form.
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

// HasPrev reports whether a previous page link must be rendered.
func (p Pagination) HasPrev() bool { return p.normalize().Page > 1 }

// HasNext reports whether a next page link must be rendered.
func (p Pagination) HasNext() bool { n := p.normalize(); return n.Page < n.TotalPages }

// CurPage returns the clamped current page.
func (p Pagination) CurPage() int { return p.normalize().Page }

// Total returns the clamped total page count.
func (p Pagination) Total() int { return p.normalize().TotalPages }

// HasPager reports whether the pager must render (more than one page).
func (p Pagination) HasPager() bool { return p.Total() > 1 }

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

func (p Pagination) href(n int) string {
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
// plot search page.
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

// Render executes the lulu plot search template into w. Write errors propagate
// so the SSR handler can map a non-nil error to the controlled error page
// (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return searchTmpl.Execute(w, p)
}
