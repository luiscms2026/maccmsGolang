// Package plot_index renders the lulu (噜噜视频) theme 分集剧情频道列表页
// (GET /plot and GET /:lang/plot — v11 Plot::index →
// theme/lulu/html/plot/index.twig) as a server-side, JavaScript-free first
// screen.
//
// It is a self-contained feature slice: it owns the typed list-page model, the
// embedded html/template and the render entrypoint. It is not yet wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-plot-index-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 (theme/lulu/html/plot/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/browse_pager.twig + layout/base.twig
// document-shell essentials): the document title and SEO metadata, the
// k-page back bar, the page title bar, the vod content-card grid and the
// server-rendered pager are fully server-rendered. The theme's htmx boosting,
// infinite-scroll and pager-jump hooks are progressive enhancement and are
// intentionally absent here so the first screen stays readable and navigable
// without JavaScript.
//
// The lulu plot/index.twig is a three-line template that only sets
// `seo_module = 'plot'` and `page_title = T.t('pt_plot', lang)` (= "剧情" in
// zh-Hans) before extending the generic list shell. It therefore renders NO
// filter chips (the generic list only renders vod type/year chips when
// `module == 'vod'`; plot sets module = 'plot'), NO page-local search form
// (the lulu plot page has no keyword box — keyword search is a separate
// /plot/search page served by the shared top-nav search), and NO
// infinite-scroll hint (`_inf_on` requires module == 'vod'), so it falls
// through to widget/browse_pager.twig with plain "?page=N" links. This is
// reproduced verbatim per B02 按 v11 现状复现.
//
// SEO rule: the list.twig title block renders "{page_title} - {site_name}"
// (the `seo_seos`/theme('seos') name override is never set by plot/index.twig,
// so the v11 `seos.plot_name` config value "剧情首页" is NOT used by the lulu
// theme — only the default theme consumes maccms.seo.plot.name). Because
// seo_module == 'plot', widget/seo_meta.twig resolves the meta description and
// keywords from maccms.seo.plot.des / maccms.seo.plot.key (出厂值
// "提供最新的剧情信息" / "剧情连载,剧情更新,剧情前瞻,剧情完结"); these are
// therefore always emitted (DescriptionOr/KeywordsOr fall back to the 出厂值
// when the internal page API does not override them). This is the one
// substantive difference from the sibling lulu plot/search page, which sets no
// seo_module and thus resolves meta from the site config (emitted only when
// non-empty).
//
// Card links follow v11 content_card.twig: a resolved URL wins; otherwise an
// id with a series type links to /series/:id, any other id links to
// url_play(id,1,1) (the default url_rule /play/{id}/1/1.html), and only a card
// with neither URL nor id falls back to "#". The card sub line is sub (or
// blurb) when present and distinct from the name, otherwise "year · area"
// (plot items are vod list items and carry year/area). Because this slice
// cannot reach the server-side url_rule engine, the fallback uses the v11
// factory-default play rule; when a site overrides url_rule the internal page
// API must pre-resolve Item.URL (the fallback only applies when URL is empty).
//
// The cover-ratio style (widget/cover_ratio.twig → mac_type_cover(type_id)) is
// resolved inside this slice from TypeCovers + TypeID/TypeID1, exactly like
// the sibling lulu vod_index/search_hub slices: the style attribute value is
// composed solely from the integer cover dimensions (never from user or
// template input), so it is emitted as a template.CSS value to avoid
// html/template's CSS-context filter neutralizing the CSS custom property
// `--k-cover-ratio` (which would otherwise render `style="ZgotmplZ"`).
package plot_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

const (
	// defaultLang is the v11 lang.default factory value (zh-Hans first).
	defaultLang = "zh-Hans"
	// defaultPageTitle is v11 i18n pt_plot (zh-Hans) "剧情", the page_title
	// plot/index.twig sets.
	defaultPageTitle = "剧情"
	// defaultEmptyText is v11 _generic/list.twig empty_text default.
	defaultEmptyText = "暂无内容"

	// DefaultDescription is maccms.seo.plot.des 出厂值 (ConfigService.php
	// :2330), emitted for the lulu plot list page because seo_module == 'plot'.
	DefaultDescription = "提供最新的剧情信息"
	// DefaultKeywords is maccms.seo.plot.key 出厂值 (ConfigService.php:2329),
	// emitted for the lulu plot list page because seo_module == 'plot'.
	DefaultKeywords = "剧情连载,剧情更新,剧情前瞻,剧情完结"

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
	// branch and the cover-ratio resolution.
	TypeID int64 `json:"type_id,omitempty"`
	// TypeID1 is the item's secondary type id (v11 it.type_id_1), consulted
	// after TypeID by cover_ratio.twig's _type_id macro.
	TypeID1 int64 `json:"type_id_1,omitempty"`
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
}

// TypeCover is one cover ratio row (v11 mac_type_cover(type_id) result).
type TypeCover struct {
	TypeID int64 `json:"type_id"`
	W      int   `json:"w"`
	H      int   `json:"h"`
}

// Page is the typed model for the lulu theme plot list first screen. Every
// field that reaches the browser is escaped contextually by html/template
// except PosterStyle, which is composed solely from integer cover dimensions
// and returned as template.CSS (see the package comment).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11:
	// lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle derives
	// "{PageTitle} - {SiteName}" (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo.plot.des,
	// falling back to the site description); empty falls back to the 出厂值.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo.plot.key, falling back
	// to the site keywords); empty falls back to the 出厂值.
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical, /plot or
	// /{lang}/plot + optional query string).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive (v11, normally empty for the lulu
	// plot list page).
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

	// TypeCovers mirrors v11 mac_type_cover(type_id) -> {w,h}, the cover ratio
	// used by widget/cover_ratio.twig to size the poster. Entries with w<=0 or
	// h<=0 are ignored.
	TypeCovers []TypeCover `json:"type_covers,omitempty"`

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

// DescriptionOr returns the SEO meta description, falling back to the v11
// maccms.seo.plot.des 出厂值 (seo_module == 'plot' always resolves a value).
func (p Page) DescriptionOr() string {
	if p.Description != "" {
		return p.Description
	}
	return DefaultDescription
}

// KeywordsOr returns the SEO meta keywords, falling back to the v11
// maccms.seo.plot.key 出厂值 (seo_module == 'plot' always resolves a value).
func (p Page) KeywordsOr() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return DefaultKeywords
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

// PosterStyle returns the cover_ratio.style_attr value for a card (v11
// widget/cover_ratio.twig): "aspect-ratio: w / h; --k-cover-ratio: w / h;
// height: auto;" when the card's type has a configured cover ratio, else "".
// TypeID is consulted first, then TypeID1 (v11 _type_id order).
//
// The value is composed solely from the integer cover dimensions (never from
// user or template input), so it is returned as template.CSS to emit the style
// attribute verbatim rather than run it through html/template's CSS context
// filter (which rejects CSS custom properties like --k-cover-ratio and would
// render ZgotmplZ).
func (p Page) PosterStyle(it Item) template.CSS {
	for _, tid := range []int64{it.TypeID, it.TypeID1} {
		if tid <= 0 {
			continue
		}
		for _, tc := range p.TypeCovers {
			if tc.TypeID == tid && tc.W > 0 && tc.H > 0 {
				return template.CSS(fmt.Sprintf("aspect-ratio: %d / %d; --k-cover-ratio: %d / %d; height: auto;", tc.W, tc.H, tc.W, tc.H))
			}
		}
	}
	return ""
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
// matching v11 browse_pager.twig; the plot list passes no page_url/prefix so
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
// plot list page.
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

// Render executes the lulu plot list page template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
