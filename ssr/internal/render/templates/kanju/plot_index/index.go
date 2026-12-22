// Package plot_index renders the kanju (看剧) theme 分集剧情频道列表页
// (`/plot` and `/:lang/plot`, v11 Plot::index() →
// theme/kanju/html/plot/index.twig) as a server-side, JavaScript-free first
// screen.
//
// Faithful to v11 (theme/kanju/html/plot/index.twig + _generic/list.twig +
// widget/content_card.twig + widget/seo_meta.twig + widget/i18n.twig):
// plot/index.twig is a three-line stub that extends _generic/list.twig and only
// sets `seo_module = 'plot'` and `page_title = T.t('pt_plot', lang)` ("剧情" for
// zh-Hans). Because the plot module is not `vod`, the generic list's vod-only
// branches (year chips, infinite scroll) and the content-type/category tree all
// stay off; the first screen is exactly:
//
//   - the k-page shell with a back link to "/",
//   - the h1 / bar title "剧情",
//   - the server-rendered k-lcard grid (content_card.twig with card_module
//     resolved to "plot", i.e. the vod card shape), and
//   - the simple prev/now/next pager (total_pages > 1) or the empty state
//     (暂无内容).
//
// Unlike the sibling plot/search.twig, plot/index.twig sets `seo_module =
// 'plot'`, so seo_meta.twig resolves the SEO keywords/description from
// `maccms.seo.plot.key`/`maccms.seo.plot.des` (factory values
// "剧情连载,剧情更新,剧情前瞻,剧情完结" / "提供最新的剧情信息"), NOT the site
// keywords/description. The document <title> is `{{ page_title }} - {{ site.name
// }}` = "剧情 - {site.name}" (pt_plot, not the default theme's plot_name
// "剧情首页").
//
// The base layout's theme/i18n inline scripts and the content_card cover-ratio
// style (cover_ratio.twig, resolved server-side from theme type-cover config the
// standalone SSR module cannot read) are progressive enhancement and are
// intentionally absent here, so the first screen stays readable and navigable
// without JavaScript. The generic list's unconditional `data-k-inf-target`
// attribute and the pager's `data-k-page` attributes are preserved as inert
// progressive-enhancement hooks (not executable code).
//
// Card link: the literal kanju content_card.twig fallback for a plot item (which
// has no `url` field in the VodPublicService::formatListItem() list shape) is
// url_play(id, 1, 1) — the factory url_rule.play address /play/{id}/1/1.html. A
// custom url_rule must be supplied by the internal page API through the optional
// URL field (it.url) if it ever diverges from the factory default.
//
// This package is a self-contained feature slice: it owns the typed page model
// (mirroring the wire contract documented in docs/contracts/theme-data.md and
// the VodPublicService::list()/formatListItem() item shape), the embedded
// html/template and the same-package Render entrypoint. It is not wired into the
// shared render package (render.Render drives the minimal page.Model against
// templates/*.html and its embed glob does not recurse into
// templates/kanju/html-plot-index-twig/*), so the internal page API must render
// through this package directly — that wiring is pending integration (待联调).
// It does not touch any public template, registry, route, menu or shared model.
//
// Deliberate, documented divergence from v11: the vod list-item shape returned
// by VodPublicService::formatListItem() (id/name/sub/pic/pic_thumb/remarks/year/
// area/…) carries no type_is_vip_exclusive/vod_points_play/vod_points and no
// `url`, so in practice every card links via url_play(id,1,1), shows no vip/
// coins lock and falls back to the placeholder poster when pic/pic_thumb is
// empty. The lock fields and the URL override are still modelled (content_card
// .twig renders them when present) so the internal page API can populate them
// if the list contract ever grows.
package plot_index

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
)

// Defaults mirroring the v11 zh-Hans factory configuration and the v11
// plot list-page strings.
const (
	// defaultLang is the v11 lang.default factory value.
	defaultLang = "zh-Hans"
	// defaultPageTitle is T.t('pt_plot', 'zh-Hans') = "剧情", the page_title the
	// kanju plot index stub sets.
	defaultPageTitle = "剧情"
	// defaultKeywords is maccms.seo.plot.key 出厂值 (ConfigService.php:2329).
	defaultKeywords = "剧情连载,剧情更新,剧情前瞻,剧情完结"
	// defaultDescription is maccms.seo.plot.des 出厂值 (ConfigService.php:2330).
	defaultDescription = "提供最新的剧情信息"
	// defaultEmptyText is the v11 kanju empty-list placeholder (_generic/list.twig
	// `empty_text|default('暂无内容')`).
	defaultEmptyText = "暂无内容"

	// placeholderPoster is the built-in kanju placeholder poster asset path
	// (v11 asset('images/placeholder/poster-1.svg') resolves to
	// /theme/{pack}/asset/... for the built-in pack). The real asset URL is
	// theme-pack dependent and is resolved by the internal page API (待联调).
	placeholderPoster = "/theme/kanju/asset/images/placeholder/poster-1.svg"

	// playURLFmt is the v11 factory url_rule.play template
	// (/play/{id}/{sid}/{nid}.html); url_play(id, 1, 1) is the card-link
	// fallback when a plot item carries no explicit URL.
	playURLFmt = "/play/%d/1/1.html"

	// cardVipOnly is T.t('card_vip_only', 'zh-Hans') ("会员专享"), the vip lock
	// title.
	cardVipOnly = "会员专享"
	// memberBadge is T.t('member_badge', 'zh-Hans') ("VIP"), the vip lock text.
	memberBadge = "VIP"
	// cardPointsPriceFmt is T.t('card_points_price', 'zh-Hans') ("需 {n} 金币")
	// with {n} replaced by the resolved coin price.
	cardPointsPriceFmt = "需 %d 金币"

	// pageBack is T.t('page_back', 'zh-Hans') ("返回"), the back-link aria-label.
	pageBack = "返回"
	// pagerPrev is T.t('pager_prev', 'zh-Hans') ("上一页").
	pagerPrev = "上一页"
	// pagerNext is T.t('pager_next', 'zh-Hans') ("下一页"), also the pager
	// aria-label (v11 _generic/list.twig `aria-label="{{ T.t('pager_next', lang) }}"`).
	pagerNext = "下一页"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Alternate is one hreflang alternate link (v11 page.alternates).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one plot-video card entry (v11 content_card.twig `it`). It carries
// the display fields the v11 widget needs for a server-side k-lcard row.
// URL/TypeIsVipExclusive/VodPointsPlay/VodPoints are not present in the current
// VodPublicService::formatListItem() list shape; they are modelled so the
// internal page API can populate them if the contract grows.
type Item struct {
	// URL is the resolved card link (v11 it.url); empty falls back to
	// url_play(id,1,1).
	URL string `json:"url,omitempty"`
	// ID is the vod id (v11 it.id), used for the url_play link derivation.
	ID int64 `json:"id,omitempty"`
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
	Year int `json:"year,omitempty"`
	// Area is the production region (v11 it.area), used in the meta fallback.
	Area string `json:"area,omitempty"`
	// Remarks is the status badge text (v11 it.remarks).
	Remarks string `json:"remarks,omitempty"`
	// TypeIsVipExclusive is the vip-exclusive flag (v11 it.type_is_vip_exclusive).
	TypeIsVipExclusive bool `json:"type_is_vip_exclusive,omitempty"`
	// VodPointsPlay is the per-play point price (v11 it.vod_points_play).
	VodPointsPlay int `json:"vod_points_play,omitempty"`
	// VodPoints is the point price fallback (v11 it.vod_points).
	VodPoints int `json:"vod_points,omitempty"`
}

// Page is the typed model for the kanju theme 分集剧情频道列表页 first screen.
// Every field that reaches the browser is escaped contextually by html/template.
type Page struct {
	// SiteName is the site name used as the <title> suffix (v11 site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocumentTitle derives
	// "{PageTitle} - {SiteName}" (v11 list.twig title block).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 maccms.seo.plot.des). Empty
	// falls back to DefaultDescription.
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 maccms.seo.plot.key). Empty falls
	// back to DefaultKeywords.
	Keywords string `json:"keywords,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Canonical is the canonical URL (v11 page.canonical; /plot, or
	// /plot?page=N from page 2, injected by the internal page API).
	Canonical string `json:"canonical,omitempty"`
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

	// Items are the server-rendered plot-video cards (v11 items).
	Items []Item `json:"items,omitempty"`

	// Pagination drives the server-rendered prev/now/next pager.
	Pagination Pagination `json:"pagination,omitempty"`
}

// Pagination mirrors v11 pagination[] {page, per_page, total, total_pages}
// (Plot::listPage → paginationOf). The kanju non-vod list branch only reads
// page and total_pages; per_page/total are kept for wire fidelity.
type Pagination struct {
	Page       int `json:"page,omitempty"`
	PerPage    int `json:"per_page,omitempty"`
	Total      int `json:"total,omitempty"`
	TotalPages int `json:"total_pages,omitempty"`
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

// KeywordsOr returns the SEO keywords, falling back to the v11 maccms.seo.plot.key
// 出厂值.
func (p Page) KeywordsOr() string {
	if p.Keywords != "" {
		return p.Keywords
	}
	return defaultKeywords
}

// DescriptionOr returns the SEO description, falling back to the v11
// maccms.seo.plot.des 出厂值.
func (p Page) DescriptionOr() string {
	if p.Description != "" {
		return p.Description
	}
	return defaultDescription
}

// EmptyTextOr returns the empty-state placeholder, defaulting to "暂无内容".
func (p Page) EmptyTextOr() string {
	if p.EmptyText != "" {
		return p.EmptyText
	}
	return defaultEmptyText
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

// HasPager reports whether the pager renders (v11 `pagination.total_pages > 1`).
func (p Page) HasPager() bool { return p.Pagination.TotalPages > 1 }

// PageValue returns the current page number, defaulting to 1 (v11
// `_pg.page|default(1)`). It is not clamped to TotalPages, matching v11 (an
// over-total page renders its raw number with no next link).
func (p Page) PageValue() int {
	if p.Pagination.Page < 1 {
		return 1
	}
	return p.Pagination.Page
}

// PrevPage returns the previous page number, clamped to >= 1.
func (p Page) PrevPage() int {
	if p.PageValue() <= 1 {
		return 1
	}
	return p.PageValue() - 1
}

// NextPage returns the next page number, clamped to <= TotalPages.
func (p Page) NextPage() int {
	pg := p.PageValue()
	if p.Pagination.TotalPages <= 0 || pg >= p.Pagination.TotalPages {
		return pg
	}
	return pg + 1
}

// PerPageOr returns PerPage, falling back to 30 (v11 Plot::PER_PAGE).
func (p Pagination) PerPageOr() int {
	if p.PerPage > 0 {
		return p.PerPage
	}
	return 30
}

// DisplayName returns the card display name (v11 content_card.twig
// _name = it.name|default(it.name_fallback)).
func (i Item) DisplayName() string {
	if i.Name != "" {
		return i.Name
	}
	return i.NameFallback
}

// CardHref resolves the card link (v11 content_card.twig): the explicit URL
// wins; otherwise a vod with an id links to url_play(id, 1, 1)
// (/play/{id}/1/1.html); otherwise "#".
func (i Item) CardHref() string {
	if i.URL != "" {
		return i.URL
	}
	if i.ID > 0 {
		return fmt.Sprintf(playURLFmt, i.ID)
	}
	return "#"
}

// Poster returns the trimmed poster source (v11 content_card.twig
// _pic = it.pic|default(it.pic_thumb)).
func (i Item) Poster() string {
	pic := strings.TrimSpace(i.Pic)
	if pic == "" {
		pic = strings.TrimSpace(i.PicThumb)
	}
	return pic
}

// CoverSrc returns the card <img> src: the resolved poster, or the built-in
// placeholder when the poster is empty. v11 always renders an <img> for a card,
// so this never returns an empty string.
func (i Item) CoverSrc() string {
	pic := i.Poster()
	if pic == "" {
		return placeholderPoster
	}
	return pic
}

// Meta returns the card meta line (v11 content_card.twig _sub): it.sub/it.blurb
// win unless empty or equal to the name; otherwise it falls back to
// "{year} · {area}" / "{year}" / "{area}" / "".
func (i Item) Meta() string {
	sub := strings.TrimSpace(i.Sub)
	if sub == "" {
		sub = strings.TrimSpace(i.Blurb)
	}
	if sub != "" && sub != i.DisplayName() {
		return sub
	}
	area := strings.TrimSpace(i.Area)
	switch {
	case i.Year != 0 && area != "":
		return strconv.Itoa(i.Year) + " · " + area
	case i.Year != 0:
		return strconv.Itoa(i.Year)
	case area != "":
		return area
	default:
		return ""
	}
}

// CoinPrice resolves the coin lock price (v11 content_card.twig `_coin_price`):
// vod_points_play wins, falling back to vod_points.
func (i Item) CoinPrice() int {
	if i.VodPointsPlay != 0 {
		return i.VodPointsPlay
	}
	return i.VodPoints
}

// HasLocks reports whether the vip/coins lock group renders (v11
// `_vip_exclusive or _coin_price > 0`).
func (i Item) HasLocks() bool {
	return i.TypeIsVipExclusive || i.CoinPrice() > 0
}

// VipTitle returns the vip lock title (v11 T.t('card_vip_only', lang)).
func (i Item) VipTitle() string { return cardVipOnly }

// MemberBadge returns the vip lock text (v11 T.t('member_badge', lang)).
func (i Item) MemberBadge() string { return memberBadge }

// CoinTitle returns the coin lock title (v11
// `T.t('card_points_price', lang)|replace({'{n}': _coin_price})`).
func (i Item) CoinTitle() string {
	return fmt.Sprintf(cardPointsPriceFmt, i.CoinPrice())
}

// DefaultPlayURL returns the factory-default url_rule.play address:
// /play/{id}/1/1.html.
func DefaultPlayURL(id int64) string {
	return fmt.Sprintf(playURLFmt, id)
}

// Render executes the kanju 分集剧情频道列表页 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page (错误态 contract) instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return indexTmpl.Execute(w, p)
}
