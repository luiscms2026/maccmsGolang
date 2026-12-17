// Package liveindex renders the lulu (噜噜视频) theme 直播列表 (live list)
// page (v11 theme/lulu/html/live/index.twig:201) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed list-page
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must render
// through this package directly or the shared renderer must learn to dispatch
// by theme/page — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route or shared model.
//
// Faithful to v11 live/index.twig (+ widget/i18n.twig + widget/theme_ads.twig +
// widget/browse_pager.twig + widget/icon.twig + layout/base.twig document-shell
// essentials): the first screen (title, SEO metadata, the "直播_宫格" promo
// grid, the "热门直播" listing header, the 直播类型 category filter, the live
// card grid with 在线/热度 counters, the empty state and the server-rendered
// pager) is fully server-rendered. The pager jump controls, the lulu-live.js
// script and the base.twig nav/sidebar/tabbar shell are progressive
// enhancement / site chrome and are intentionally absent here so the first
// screen stays readable and navigable without any <script> (组件不等于整站).
//
// Behaviour follows v11 Live::index() (the same contract the default theme
// live list page honours): the internal page API resolves the enabled
// categories (sort ASC, id ASC, ≤100), picks the first enabled category id as
// CateID when no cate_id was requested, and lists the channels with sort DESC,
// id ASC at 48 per page. The page itself only renders what it is handed — the
// ordering/pagination/visibility rules belong to the server live read slice
// (server/service/live/public) and the page API, not here.
//
// URLs are pre-resolved by the internal page API (url_live(id) / the
// canonical live base), because this slice cannot reach the server-side
// url_rule engine. A channel whose URL is empty falls back to the v11 factory
// default url_rule.live shape /live/{id}.html (ConfigService.php:2627,
// ThemeExtension::urlLive) — the lang-prefixed base is never applied to the
// channel detail link, exactly like v11's url_live(id). The category filter
// and pager links are built from the pre-resolved live base (default "/live",
// or "/{lang}/live" on a lang-prefixed route). The document shell fields
// (SiteName/Title/Description/Keywords/Canonical/Robots/Lang/Alternates)
// mirror the shared page.Model shell (internal/page).
package liveindex

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed index.html
var indexFS embed.FS

var indexTmpl = template.Must(template.ParseFS(indexFS, "index.html"))

// Fixed page constants mirroring v11 app/web/controller/Live.php.
const (
	// PerPage is the fixed live-list page size (Live::LIST_SIZE = 48, the v10
	// live/show.html data-page-size).
	PerPage = 48

	// pagingHalf is the v11 browse_pager.twig page window half
	// (mac_paging({half: 5}) → PageBuilderMacPaging::pageParam(..., 5)).
	pagingHalf = 5
)

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig).
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "直播"    // v11 i18n pt_live
	defaultBase      = "/live" // v11 _live_base (default lang)

	// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset()
	// for the built-in pack resolves to /theme/{pack}/asset. The channel
	// placeholder cover lives under this prefix; the page API should emit the
	// same server-resolved path, this constant is the built-in fallback.
	defaultAssetBase = "/theme/lulu/asset"

	// defaultLiveName is the channel display-name fallback (v11
	// item.name|default('直播')).
	defaultLiveName = "直播"

	// defaultAdsSlot is the v11 i18n ads_slot label (zh-Hans 推广位), used as
	// the promo/floating ad label fallback.
	defaultAdsSlot = "推广位"

	// defaultBannerNote is the v11 banner1 ad caption fallback (v11
	// theme_ads.twig `_note != '' ? _note : '广告'`).
	defaultBannerNote = "广告"
)

// Page is the typed model for the lulu live list first screen. Every field
// that reaches the browser is escaped contextually by html/template.
//
// Categories/CateID/Items/Pagination reuse the delivered live list/category
// shapes (server/service/live/public.PublicLiveListItem's
// id/cate_id/name/sub/en/pic/blurb/hits/hits_day/hits_week/hits_month/
// updated_at and publiccategory.PublicCategory's id/name/en/pic), so the
// integrator can map a built model straight into this Page. The fixed page
// contract — first enabled category, 48 per page, sort DESC/id ASC, no
// multilingual data — lives in the server live read slice, not here.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// _doc_site: lulu_brand.name fallback site.name).
	SiteName string `json:"site_name,omitempty"`
	// Title is the document <title>. When empty, DocTitle falls back to
	// "{PageTitle} - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig).
	Description string `json:"description,omitempty"`
	// Keywords is the SEO meta keywords (v11 widget/seo_meta.twig).
	Keywords string `json:"keywords,omitempty"`
	// Canonical is the canonical URL (pre-resolved by the page API).
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Favicon is the optional <link rel="icon"> href (v11 base.twig _ficon).
	Favicon string `json:"favicon,omitempty"`
	// Alternates are the hreflang alternates (v11 page.alternates). live does
	// not support multiple languages, so this carries at most one entry — the
	// default language — exactly like v11 Live::index(); the render layer
	// passes the supplied list through verbatim, the single-entry contract is
	// the internal page API's responsibility.
	Alternates []Alternate `json:"alternates,omitempty"`

	// Base is the pre-resolved live base path (v11 _live_base =
	// (lang == default_lang ? empty : '/' ~ lang) ~ '/live'). It is the prefix of
	// every category-filter and pager link; empty defaults to "/live". It is
	// NOT applied to the channel detail link (which always uses the
	// url_rule.live factory shape /live/{id}.html), matching v11 url_live(id).
	Base string `json:"base,omitempty"`

	// CateID is the active category id (v11 cate_id). When the request had no
	// cate_id, the page API sets it to the first enabled category id; 0 means
	// "no category selected" (renders the 全部 fallback filter).
	CateID uint32 `json:"cate_id,omitempty"`

	// Categories are the enabled live categories (v11 live_categories, sort
	// ASC, id ASC, ≤100), reusing the delivered public category shape.
	Categories []Category `json:"categories,omitempty"`

	// Items are the live channel cards (v11 items, sort DESC, id ASC).
	Items []Item `json:"items,omitempty"`

	// Pagination is the page metadata (v11 pagination: page/per_page/total/
	// total_pages).
	Pagination Pagination `json:"pagination"`

	// TopAdsHTML is the pre-resolved trusted HTML for the v11 theme_ads.twig
	// "all" slot (ad_code_html('all')), reproduced verbatim exactly like v11's
	// |raw. Empty means the slot is not rendered (the ads_visible()/_all_html
	// guards are already resolved by the page API).
	TopAdsHTML string `json:"top_ads_html,omitempty"`

	// IconAds are the v11 icon1 ad-slot rows (ad_slot_rows('icon1')). They
	// feed the 直播_宫格 promo grid and the floating ad pair (first two only).
	IconAds []AdRow `json:"icon_ads,omitempty"`

	// BannerAds are the v11 banner1 ad-slot rows (ad_slot_rows('banner1')),
	// rendered as the footer banner strip with a responsive <picture>.
	BannerAds []AdRow `json:"banner_ads,omitempty"`
}

// Category is one enabled live category filter chip (v11 live_categories item:
// id, name, en, pic — the public category shape). The filter link is built
// from Base + CateID; En/Pic are carried for shape parity but not rendered.
type Category struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	En   string `json:"en"`
	Pic  string `json:"pic"`
}

// Item is one live channel card (v11 items item). It mirrors the delivered
// PublicLiveListItem shape (id/cate_id/name/sub/en/pic/blurb/hits/hits_day/
// hits_week/hits_month/updated_at) plus URL, the pre-resolved channel detail
// link (url_live(id)). Only ID/Name/Pic/Hits/HitsDay/URL drive the rendered
// card; the remaining fields are carried for shape parity with the public
// list-item contract.
type Item struct {
	ID        uint32 `json:"id,omitempty"`
	CateID    uint32 `json:"cate_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Sub       string `json:"sub,omitempty"`
	En        string `json:"en,omitempty"`
	Pic       string `json:"pic,omitempty"`
	Blurb     string `json:"blurb,omitempty"`
	Hits      uint32 `json:"hits,omitempty"`
	HitsDay   uint32 `json:"hits_day,omitempty"`
	HitsWeek  uint32 `json:"hits_week,omitempty"`
	HitsMonth uint32 `json:"hits_month,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// URL is the pre-resolved channel detail link (url_live(id)). Empty falls
	// back to the v11 factory-default url_rule.live shape /live/{id}.html.
	URL string `json:"url,omitempty"`
}

// AdRow is one server-resolved structured ad row (v11 ad_slot_rows() row). The
// page API pre-resolves the image URLs (img_url) and the display label; the
// render slice only reproduces the markup. Text is the icon1 slot display
// text; Note is the banner1 caption (and the icon label fallback); Image /
// ImageMobile / Height drive the banner <picture>.
type AdRow struct {
	// URL is the click-through target (v11 row.url).
	URL string `json:"url,omitempty"`
	// Text is the icon1 promo/floating display text (v11 row.text).
	Text string `json:"text,omitempty"`
	// Note is the banner caption / icon label fallback (v11 row.note).
	Note string `json:"note,omitempty"`
	// Image is the desktop creative URL (v11 row.image, pre-resolved img_url).
	Image string `json:"image,omitempty"`
	// ImageMobile is the mobile creative URL (v11 row.image_mobile). When it
	// differs from Image the banner renders a <picture> with a mobile source.
	ImageMobile string `json:"image_mobile,omitempty"`
	// Height is the banner container height (v11 row.height), applied as an
	// inline style when it matches the 1-4 digit px/% shape.
	Height string `json:"height,omitempty"`
}

// Alternate is one hreflang alternate (v11 page.alternates entry).
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Pagination is the live-list page metadata, reusing the delivered pagination
// shape (page/per_page/total/total_pages).
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// DocTitle builds the document <title> (v11 "{pt_live} - {_doc_site}").
// An explicit Title wins; otherwise the page title ("直播") is joined with
// SiteName. v11 always emits the " - " separator, so the empty-site-name case
// yields "直播 - " verbatim.
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return defaultPageTitle + " - " + p.SiteName
}

// LiveBase returns the pre-resolved live base path, defaulting to "/live".
func (p Page) LiveBase() string {
	if p.Base != "" {
		return p.Base
	}
	return defaultBase
}

// CategoryHref returns the category filter link (v11 _live_base ~ "?cate_id=" ~
// cate.id).
func (p Page) CategoryHref(c Category) string {
	return p.LiveBase() + "?cate_id=" + strconv.FormatUint(uint64(c.ID), 10)
}

// CategoryActive reports whether c is the selected category (v11
// cate.id == _cate_id).
func (p Page) CategoryActive(c Category) bool {
	return c.ID == p.CateID
}

// ItemName returns the channel display name (v11 item.name|default('直播')).
func (p Page) ItemName(it Item) string {
	if it.Name != "" {
		return it.Name
	}
	return defaultLiveName
}

// ItemHref returns the channel detail link: the pre-resolved URL wins;
// otherwise a channel with an id links to the v11 factory-default
// url_rule.live shape /live/{id}.html (never the lang-prefixed base, matching
// v11 url_live(id)); a channel with neither falls back to "#".
func (p Page) ItemHref(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	if it.ID > 0 {
		return DefaultLiveURL(it.ID)
	}
	return "#"
}

// DefaultLiveURL returns the factory-default url_rule.live address:
// /live/{id}.html (v11 ConfigService.php:2627, ThemeExtension::urlLive).
func DefaultLiveURL(id uint32) string {
	return "/live/" + strconv.FormatUint(uint64(id), 10) + ".html"
}

// ItemPicSrc returns the channel <img> src: the resolved picture, or the
// poster placeholder when the picture is empty or a "no pic" sentinel. v11
// always renders an <img>, so this never returns an empty string.
func (p Page) ItemPicSrc(it Item) string {
	if isNoPic(it.Pic) {
		return defaultAssetBase + "/images/placeholder/poster-1.svg"
	}
	return it.Pic
}

// ItemHasPic reports whether the channel has a real picture (v11 _pic !=
// empty, for the vv-image--loaded class and data-state). A no-pic sentinel is
// treated as no picture, keeping the class/state consistent with ItemPicSrc.
func (p Page) ItemHasPic(it Item) bool {
	return !isNoPic(it.Pic)
}

// CloseIcon returns the v11 widget/icon.twig 'close' icon (size 13) used by
// the floating ad close buttons.
func (p Page) CloseIcon() template.HTML {
	return template.HTML(`<svg xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`)
}

// Audience returns the 在线 counter (v11 _day = item.hits_day|default(_hits)).
// The wire always carries hits_day, so it is rendered verbatim (0 → "0").
func (p Page) Audience(it Item) string {
	return strconv.FormatUint(uint64(it.HitsDay), 10)
}

// HeatText returns the 热度 label (v11 _heat_txt): hits ≥ 10000 renders as
// "{hits/10000 保留1位小数}万" (rounded half-up, like PHP number_format),
// otherwise the raw hit count.
func (p Page) HeatText(it Item) string {
	return heatText(it.Hits)
}

// heatText mirrors v11's heat formatting: (_heat_n / 10000)|number_format(1,
// '.', empty) ~ '万' for _heat_n ≥ 10000, else the raw integer as a string.
// The rounding is half-up (PHP number_format), not Go's banker's rounding, so
// 12500 → "1.3万" (not "1.2万"). It uses integer arithmetic to avoid float
// representation drift.
func heatText(hits uint32) string {
	if hits < 10000 {
		return strconv.FormatUint(uint64(hits), 10)
	}
	// round(hits/1000) half-up, then one decimal place.
	tenths := (uint64(hits) + 500) / 1000
	return strconv.FormatUint(tenths/10, 10) + "." + strconv.FormatUint(tenths%10, 10) + "万"
}

// PageURLTemplate returns the v11 browse_pager.twig page_url template:
// "{base}?{cate_id=X&}page=PAGELINK" (the "PAGELINK" placeholder is replaced
// per page by mac_url_page). It is also rendered as the data-page-url hint.
func (p Page) PageURLTemplate() string {
	return p.LiveBase() + "?" + p.cateQueryPrefix() + "page=PAGELINK"
}

// PagerURL returns the page link for the pager (v11 mac_url_page →
// "{base}?{cate_id=X&}page=N").
func (p Page) PagerURL(n int) string {
	return p.LiveBase() + "?" + p.cateQueryPrefix() + "page=" + strconv.Itoa(n)
}

// cateQueryPrefix returns "cate_id=X&" when a category is selected, else "".
func (p Page) cateQueryPrefix() string {
	if p.CateID > 0 {
		return "cate_id=" + strconv.FormatUint(uint64(p.CateID), 10) + "&"
	}
	return ""
}

// TopAds returns the trusted "all" ad-slot HTML (v11 ad_code_html('all')|raw),
// rendered verbatim only when non-empty.
func (p Page) TopAds() template.HTML {
	return template.HTML(p.TopAdsHTML)
}

// FloatAds returns up to the first two icon ads for the floating ad pair
// (v11 _float_ads|slice(0, 2)).
func (p Page) FloatAds() []AdRow {
	if len(p.IconAds) <= 2 {
		return p.IconAds
	}
	return p.IconAds[:2]
}

// PromoPlaceholders returns the six placeholder poster names for the promo
// grid when there are no icon ads (v11 `for i in 1..6` → poster-{i%8+1}.svg).
func (p Page) PromoPlaceholders() []string {
	return []string{
		"poster-2.svg", "poster-3.svg", "poster-4.svg",
		"poster-5.svg", "poster-6.svg", "poster-7.svg",
	}
}

// IconLabel returns the promo/floating ad display label (v11
// ad.text → ad.note → ads_slot i18n "推广位").
func (p Page) IconLabel(a AdRow) string {
	if a.Text != "" {
		return a.Text
	}
	if a.Note != "" {
		return a.Note
	}
	return defaultAdsSlot
}

// BannerNote returns the banner ad caption (v11 theme_ads.twig banner1:
// row.note → "广告"). Unlike the icon slot, the banner does not use row.text.
func (p Page) BannerNote(a AdRow) string {
	if a.Note != "" {
		return a.Note
	}
	return defaultBannerNote
}

// BannerImgSrc returns the banner <img> src (v11 rowHtml pcFinal =
// image ?: image_mobile).
func (p Page) BannerImgSrc(a AdRow) string {
	if a.Image != "" {
		return a.Image
	}
	return a.ImageMobile
}

// BannerMobileSrc returns the banner <picture> mobile source (v11 rowHtml
// mobileFinal = image_mobile ?: image).
func (p Page) BannerMobileSrc(a AdRow) string {
	if a.ImageMobile != "" {
		return a.ImageMobile
	}
	return a.Image
}

// BannerUsesPicture reports whether the banner renders a <picture> with a
// mobile source (v11 rowHtml mobileFinal != pcFinal).
func (p Page) BannerUsesPicture(a AdRow) bool {
	return a.Image != "" && a.ImageMobile != "" && a.Image != a.ImageMobile
}

// BannerStyle returns the banner <img> inline style (v11 rowHtml): a validated
// height wins, otherwise height:auto; always width:100% + object-fit:cover.
func (p Page) BannerStyle(a AdRow) template.CSS {
	h := strings.TrimSpace(a.Height)
	if validAdHeight(h) {
		return template.CSS("width:100%;height:" + h + ";object-fit:cover;display:block;")
	}
	return template.CSS("width:100%;height:auto;object-fit:cover;display:block;")
}

// validAdHeight reports whether h matches the v11 rowHtml height shape
// `^\d{1,4}(px|%)?$`.
func validAdHeight(h string) bool {
	if h == "" {
		return false
	}
	core := h
	switch {
	case strings.HasSuffix(core, "px"):
		core = core[:len(core)-2]
	case strings.HasSuffix(core, "%"):
		core = core[:len(core)-1]
	}
	if core == "" || len(core) > 4 {
		return false
	}
	for _, r := range core {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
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

// --- pagination (v11 browse_pager.twig page_url branch) ---

// normalized returns the pagination with its bounds clamped, mirroring v11
// browse_pager.twig: total_pages < 1 → 1, page < 1 → 1, page > total_pages
// → total_pages. Every pager method derives from this clamped view so an
// out-of-range page (reachable via the ?page= query parameter) renders the
// same prev/summary/window as the v11 template.
func (p Pagination) normalized() Pagination {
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
	return Pagination{Page: cur, PerPage: p.PerPage, Total: p.Total, TotalPages: total}
}

// CurPage returns the clamped current page.
func (p Pagination) CurPage() int { return p.normalized().Page }

// TotalPage returns the clamped total page count (total_pages).
func (p Pagination) TotalPage() int { return p.normalized().TotalPages }

// HasPages reports whether the pager must render (more than one page).
func (p Pagination) HasPages() bool { return p.normalized().TotalPages > 1 }

// PrevPage returns the previous page number, clamped to 1 (v11 _prev).
func (p Pagination) PrevPage() int {
	n := p.normalized()
	if n.Page > 1 {
		return n.Page - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages (v11 _next).
func (p Pagination) NextPage() int {
	n := p.normalized()
	if n.Page < n.TotalPages {
		return n.Page + 1
	}
	return n.TotalPages
}

// Window returns the page-number window shown by the pager, mirroring v11
// PageBuilderMacPaging::pageParam(total, limit=1, page, pageurl, half=5) as
// called by browse_pager.twig mac_paging({half: 5}):
//
//	total <= 5        → 1..total
//	cur  <= 2         → 1..5
//	cur  >  total-5   → (total-5)..total
//	otherwise         → (cur-2)..(cur+2)
//
// browse_pager.twig then renders a "1"/"…" prefix and an "…"/"total" suffix
// around this window (see WindowMin/WindowMax and the Show* helpers below).
func (p Pagination) Window() []int {
	n := p.normalized()
	total := n.TotalPages
	cur := n.Page

	if total <= pagingHalf {
		out := make([]int, 0, total)
		for i := 1; i <= total; i++ {
			out = append(out, i)
		}
		return out
	}

	left := pagingHalf / 2
	right := total - pagingHalf
	var first, last int
	switch {
	case cur <= left:
		first, last = 1, pagingHalf
	case cur > right:
		first, last = right, total
	default:
		first, last = cur-left, cur+left
	}
	if last < first {
		last = first
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		out = append(out, i)
	}
	return out
}

// WindowMin returns the smallest page number in the window (v11
// page_num_min), or 1 when the window is empty.
func (p Pagination) WindowMin() int {
	w := p.Window()
	if len(w) == 0 {
		return 1
	}
	return w[0]
}

// WindowMax returns the largest page number in the window (v11
// page_num_max), or 1 when the window is empty.
func (p Pagination) WindowMax() int {
	w := p.Window()
	if len(w) == 0 {
		return 1
	}
	return w[len(w)-1]
}

// ShowFirstPage reports whether a "1" link precedes the window
// (v11 page_num_min > 1).
func (p Pagination) ShowFirstPage() bool { return p.WindowMin() > 1 }

// ShowFirstEllipsis reports whether a "…" separates the leading "1" link from
// the window (v11 page_num_min > 2).
func (p Pagination) ShowFirstEllipsis() bool { return p.WindowMin() > 2 }

// ShowLastPage reports whether a "total" link follows the window
// (v11 page_num_max < total).
func (p Pagination) ShowLastPage() bool { return p.WindowMax() < p.TotalPage() }

// ShowLastEllipsis reports whether a "…" separates the window from the
// trailing "total" link (v11 page_num_max < total-1).
func (p Pagination) ShowLastEllipsis() bool { return p.WindowMax() < p.TotalPage()-1 }

// Render executes the lulu live list template into w. Defaults are applied to
// a local copy (language, base and page bounds) so the embedded template can
// read fields directly without mutating the caller's Page. The pagination is
// clamped (page → [1, total_pages], total_pages ≥ 1) before rendering.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	if p.Base == "" {
		p.Base = defaultBase
	}
	p.Pagination = p.Pagination.normalized()
	if p.Pagination.PerPage <= 0 {
		p.Pagination.PerPage = PerPage
	}
	return indexTmpl.Execute(w, p)
}
