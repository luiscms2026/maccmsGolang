// Package vodsearch renders the lulu (噜噜视频) theme search page as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed search
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html), so the internal page API must either
// render through this package directly or the shared renderer must learn to
// dispatch by theme — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/lulu/html/vod/search.twig +
// widget/browse_pager.twig): the first screen — the compact search bar (back
// link, 搜索 title, GET form), the rate-limit fallback with hot words, the
// grouped result cards, the module tabs, the pager and the empty search /
// empty result states — is fully server-rendered. The theme's localStorage
// search-history, form wiring, clear button, theme toggle and pager-jump are
// progressive enhancement and are intentionally absent (or rendered inert)
// here so the first screen stays readable and navigable without JavaScript.
// Every model field that reaches the browser is escaped contextually by
// html/template.
//
// Deliberate, documented differences from v11 (all JavaScript-related; no-JS
// first screen still performs the core action — submit search, follow result
// links, page through results):
//
//   - The submit button is never disabled. v11 emits `disabled` when wd==""
//     and re-enables it from an inline script on input; without that script a
//     disabled button would make the landing search impossible. We keep it
//     enabled so the GET form works with a plain submit/Enter.
//   - The clear button, theme toggle and search-history are localStorage UI
//     and are omitted; the history section still renders its empty-state
//     placeholder server-side.
//   - The pager-jump button and the rate-limit "重试" button are rendered
//     (data-lulu-pager-jump / data-k-search-retry) but are inert without the
//     theme's lulu-pager.js / search.js; prev/next and numbered page links are
//     plain <a> and work without JavaScript.
//
// Error state: the template slice renders no error page of its own, matching
// v11 where the controller maps search_disabled/search_verification to 403
// and the cooldown to the 429 rate-limit fallback (the only error state this
// slice renders, via Page.RateLimited). Render propagates any writer error to
// the caller so the SSR handler can produce its controlled 502 page — see
// TestRenderErrorPropagation.
//
// Card links: the internal page API provides id/module/type_id (and the
// page-level lulu_series_type_ids) but not a resolved URL — matching v11
// SearchService::formatItem(), which returns id/module/type_id/pic/pic_thumb
// and no `url`. CardHref therefore reproduces search.twig's fallback using the
// default url_rule shapes (/art/{id}.html, /manga/{id}.html, /topic/{id}.html,
// /actor/{id}.html, /role/{id}.html, /website/{id}.html, /vod/{id}.html and
// /series/{id} for series types), and only "#" when the item has no id.
// Normalization that needs server-side config (the img_url prefix) is left to
// the internal page API and is out of scope for this renderer.
package vodsearch

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

//go:embed search.html
var searchFS embed.FS

var searchTmpl = template.Must(template.ParseFS(searchFS, "search.html"))

// Render executes the lulu search page template into w.
func Render(w io.Writer, p Page) error {
	return searchTmpl.Execute(w, p)
}

// Page is the typed model for the lulu theme search page first screen. The
// internal page API supplies search state and raw result rows; this package
// performs no storage or business lookup of its own and only resolves card
// links (CardHref) and placeholder images (Src) from the supplied fields.
// Category and tag labels are cleaned for display exactly as search.twig does
// (see CleanCategory/CleanTags).
type Page struct {
	// SiteName is the site name (site.name) used as the document-site fallback.
	SiteName string `json:"site_name,omitempty"`
	// Brand is the lulu brand name (lulu_brand.name) shown in the footer and
	// preferred over SiteName for the document site.
	Brand string `json:"brand,omitempty"`
	// Keywords is the SEO meta keywords (v11 seo_meta).
	Keywords string `json:"keywords,omitempty"`
	// Description is the SEO meta description.
	Description string `json:"description,omitempty"`
	// Canonical is the canonical URL.
	Canonical string `json:"canonical,omitempty"`
	// Robots is the robots meta directive.
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Alternates are the hreflang alternate links (v11 page.alternates).
	Alternates []Alternate `json:"alternates,omitempty"`

	// WD is the search keyword. Empty means the landing (no-query) state.
	WD string `json:"wd,omitempty"`
	// Module is the search module: "all" (mixed, the default), or one of
	// vod/art/manga/topic/actor/role/website.
	Module string `json:"module,omitempty"`
	// RateLimited renders the "搜索过于频繁" fallback instead of results.
	RateLimited bool `json:"rate_limited,omitempty"`
	// RetryAfter is the rate-limit cooldown in seconds; 0 renders the v11
	// default of 3.
	RetryAfter int `json:"retry_after,omitempty"`
	// HotWords are the hot search keywords shown in the rate-limit fallback;
	// at most the first 10 are rendered (v11 |slice(0, 10)).
	HotWords []string `json:"hot_words,omitempty"`

	// SeriesTypeIDs are the type ids whose vod cards link to /series/:id
	// instead of /vod/{id}.html (v11 lulu_series_type_ids from
	// LuluThemeConfig.seriesPlayTypeIds()).
	SeriesTypeIDs []int `json:"series_type_ids,omitempty"`

	// Page is the current page (1-based); the pager clamps values below 1 or
	// above TotalPages (CurrentPage), while the result-count header shows the
	// raw page (HeaderPage), mirroring search.twig + browse_pager.twig.
	Page int `json:"page,omitempty"`
	// TotalPages is the last page number; <1 renders 1.
	TotalPages int `json:"total_pages,omitempty"`
	// Total is the total result count; <=0 falls back to len(Items).
	Total int `json:"total,omitempty"`
	// Items are the search results in display order.
	Items []Item `json:"items,omitempty"`
}

// Alternate is one hreflang alternate link.
type Alternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Item is one search result card. Its fields mirror the v11 `it` context
// consumed by search.twig (id/module/type_id/name/pic/pic_thumb/url and the
// category/tag display labels).
type Item struct {
	// ID is the content id (v11 it.id), used for the card link fallback.
	ID int `json:"id,omitempty"`
	// TypeID is the content type id (v11 it.type_id), used to detect series.
	TypeID int `json:"type_id,omitempty"`
	// Name is the result title (v11 name/title).
	Name string `json:"name,omitempty"`
	// URL is the explicit card href; empty triggers the CardHref fallback.
	URL string `json:"url,omitempty"`
	// Pic is the cover image src (v11 it.pic), falling back to PicThumb.
	Pic string `json:"pic,omitempty"`
	// PicThumb is the cover thumbnail fallback (v11 it.pic_thumb).
	PicThumb string `json:"pic_thumb,omitempty"`
	// Module is the result module (vod/art/manga/topic/actor/role/website);
	// empty or unknown renders as vod, matching v11.
	Module string `json:"module,omitempty"`
	// Category is the category label (v11 type_name/category), cleaned for
	// display by CleanCategory.
	Category string `json:"category,omitempty"`
	// Tags are the tag labels, cleaned and truncated to the first two by
	// CleanTags.
	Tags []string `json:"tags,omitempty"`
}

// Group is one module's non-empty result set, rendered with a section header
// when the page mixes modules.
type Group struct {
	Module   string
	Section  string // section label: 视频/小说/漫画/专题/演员/角色/网址
	Label    string // card badge label: 影片/小说/漫画/专题/演员/角色/网址
	Layout   string // landscape / portrait
	MoreHref string // "只看X →" link
	Items    []Item
}

// Tab is one module tab in the results header.
type Tab struct {
	Key   string
	Label string
	Count int
	Href  string
	On    bool
}

// modMeta describes the fixed per-module rendering attributes, mirroring the
// v11 _mod_meta map in search.twig.
type modMeta struct {
	label   string
	section string
	layout  string
	ar      string
}

var modOrder = []string{"vod", "art", "manga", "topic", "actor", "role", "website"}

var modMetaMap = map[string]modMeta{
	"vod":     {label: "影片", section: "视频", layout: "landscape", ar: "16 / 9"},
	"art":     {label: "小说", section: "小说", layout: "portrait", ar: "3 / 4"},
	"manga":   {label: "漫画", section: "漫画", layout: "portrait", ar: "3 / 4"},
	"topic":   {label: "专题", section: "专题", layout: "landscape", ar: "16 / 9"},
	"actor":   {label: "演员", section: "演员", layout: "portrait", ar: "3 / 4"},
	"role":    {label: "角色", section: "角色", layout: "portrait", ar: "3 / 4"},
	"website": {label: "网址", section: "网址", layout: "landscape", ar: "16 / 9"},
}

// modBlock is the v11 _mod_block list: category/tag labels equal to any of
// these words (case-insensitively) are filtered out.
var modBlock = map[string]bool{
	"vod": true, "topic": true, "plot": true, "art": true, "manga": true,
	"novel": true, "live": true, "short": true, "series": true, "user": true,
	"ai": true,
}

// dateLikeRe matches v11's date filter (`/^\d{4}-\d{2}-\d{2}/`).
var dateLikeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

// Placeholder images shown when an item has no resolved cover (v11 asset
// names poster-1 / novel-cover / manga-cover).
const (
	placeholderPoster = "/theme/lulu/asset/images/placeholder/poster-1.svg"
	placeholderNovel  = "/theme/lulu/asset/images/placeholder/novel-cover.svg"
	placeholderManga  = "/theme/lulu/asset/images/placeholder/manga-cover.svg"
)

const (
	maxHotWords = 10
	pagerHalf   = 5
)

// encodeQuery percent-encodes a keyword for a GET query value using RFC 3986
// (space -> %20), matching Twig's url_encode filter (PHP rawurlencode) rather
// than url.QueryEscape's application/x-www-form-urlencoded '+' for spaces.
func encodeQuery(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// cardStyle builds the trusted card style attribute for a fixed aspect ratio.
// The ratio is a constant from modMetaMap (never user input), so it is safe to
// emit verbatim; html/template would otherwise filter the CSS value as an
// unsafe URL and emit ZgotmplZ.
func cardStyle(ar string) template.CSS {
	return template.CSS("--vv-video-card-aspect-ratio: " + ar + "; --vv-video-card-title-lines: 2;")
}

// normalizeModule folds an item module onto the v11 canonical set, lowercasing
// first (`_imod = it.module|default('vod')|lower`) and defaulting unknown or
// empty values to "vod" exactly as search.twig does.
func normalizeModule(m string) string {
	switch strings.ToLower(m) {
	case "art", "manga", "topic", "actor", "role", "website":
		return strings.ToLower(m)
	default:
		return "vod"
	}
}

// cleanLabel applies the v11 category/tag filter: trim, drop empty, drop
// module words (vod/topic/plot/art/manga/novel/live/short/series/user/ai) and
// drop date-like "YYYY-MM-DD" labels.
func cleanLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if modBlock[strings.ToLower(s)] {
		return ""
	}
	if dateLikeRe.MatchString(s) {
		return ""
	}
	return s
}

// isNoPic mirrors v11 search.twig `_is_nopic`: an empty picture, a "[db:..."
// marker, or a file named nopic/no_pic (optionally suffixed) is treated as
// "no picture" and renders the placeholder.
func isNoPic(pic string) bool {
	if pic == "" {
		return true
	}
	lower := strings.ToLower(pic)
	if strings.Contains(lower, "[db:") {
		return true
	}
	name := strings.ReplaceAll(lower, "\\", "/")
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base == "nopic" || base == "no_pic" ||
		strings.HasPrefix(base, "nopic.") || strings.HasPrefix(base, "no_pic.")
}

// DocSite returns the document site name: the lulu brand when set, else the
// site name (v11 _doc_site).
func (p Page) DocSite() string {
	if p.Brand != "" {
		return p.Brand
	}
	return p.SiteName
}

// DocTitle returns the document <title>: "{wd} - 搜索 - {site}" when a keyword
// is present, otherwise "搜索 - {site}" (v11 title block).
func (p Page) DocTitle() string {
	if p.WD != "" {
		return p.WD + " - 搜索 - " + p.DocSite()
	}
	return "搜索 - " + p.DocSite()
}

// Mixed reports whether results span modules (module "all", the default).
func (p Page) Mixed() bool {
	m := strings.ToLower(p.Module)
	return m == "" || m == "all"
}

// ModuleValue returns the module for the hidden form input, defaulting empty
// to "all" exactly as v11's `module|default('all')`.
func (p Page) ModuleValue() string {
	if p.Module == "" {
		return "all"
	}
	return p.Module
}

// Placeholder returns the search input placeholder for the current module.
func (p Page) Placeholder() string {
	switch strings.ToLower(p.Module) {
	case "manga":
		return "输入漫画名、作者或关键词"
	case "art":
		return "输入书名、作者或关键词"
	default:
		return "输入片名、演员或内容关键词"
	}
}

// IntroTitle returns the landing (no-query) <h1> for the current module.
func (p Page) IntroTitle() string {
	switch strings.ToLower(p.Module) {
	case "manga":
		return "搜索漫画"
	case "art":
		return "搜索小说"
	default:
		return "搜索视频"
	}
}

// ModuleLayout returns the grid layout for the page's module
// (landscape/portrait), defaulting unknown or empty modules to vod.
func (p Page) ModuleLayout() string {
	return modMetaMap[normalizeModule(p.Module)].layout
}

// SectionLabel returns the section label for the page's module, used in the
// flat (single-module) result list aria-label (v11 "视频搜索结果列表").
func (p Page) SectionLabel() string {
	return modMetaMap[normalizeModule(p.Module)].section
}

// RetryAfterN returns the rate-limit cooldown, defaulting to the v11 value 3.
func (p Page) RetryAfterN() int {
	if p.RetryAfter <= 0 {
		return 3
	}
	return p.RetryAfter
}

// CurrentPage returns the 1-based current page, clamping values below 1 to 1
// and values above the last page to the last page (browse_pager.twig).
func (p Page) CurrentPage() int {
	total := p.TotalPagesN()
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return cur
}

// HeaderPage returns the page number shown in the result-count header: the
// raw pagination.page with only the low bound clamped (search.twig
// `_pg.page|default(1)` — no upper clamp; the pager clamps separately).
func (p Page) HeaderPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// TotalPagesN returns the last page number, clamping values below 1 to 1.
func (p Page) TotalPagesN() int {
	if p.TotalPages < 1 {
		return 1
	}
	return p.TotalPages
}

// TotalN returns the total result count, falling back to len(Items) when the
// caller did not provide it (v11 pagination.total default items|length).
func (p Page) TotalN() int {
	if p.Total > 0 {
		return p.Total
	}
	return len(p.Items)
}

// HotWordsN returns the hot keywords to render, capped at 10 (v11
// |slice(0, 10)).
func (p Page) HotWordsN() []string {
	if len(p.HotWords) <= maxHotWords {
		return p.HotWords
	}
	return p.HotWords[:maxHotWords]
}

// Groups returns the non-empty module groups in the canonical module order,
// defaulting unknown item modules to vod.
func (p Page) Groups() []Group {
	byMod := make(map[string][]Item)
	for _, it := range p.Items {
		m := it.ModuleN()
		byMod[m] = append(byMod[m], it)
	}
	var groups []Group
	for _, key := range modOrder {
		items := byMod[key]
		if len(items) == 0 {
			continue
		}
		meta := modMetaMap[key]
		groups = append(groups, Group{
			Module:   key,
			Section:  meta.section,
			Label:    meta.label,
			Layout:   meta.layout,
			MoreHref: p.groupMoreHref(key),
			Items:    items,
		})
	}
	return groups
}

// GroupCount returns how many items belong to the given module key.
func (p Page) GroupCount(key string) int {
	n := 0
	for _, it := range p.Items {
		if it.ModuleN() == key {
			n++
		}
	}
	return n
}

// TabAllCount returns the 全部 tab count: the total item count when mixing,
// else 0 (v11 sets 全部 count only for module "all").
func (p Page) TabAllCount() int {
	if p.Mixed() {
		return len(p.Items)
	}
	return 0
}

// Tabs returns the fixed module tabs (全部/视频/小说/漫画) with their counts,
// hrefs and active state.
func (p Page) Tabs() []Tab {
	cur := strings.ToLower(p.Module)
	if cur == "" {
		cur = "all"
	}
	tabs := []Tab{
		{Key: "all", Label: "全部", Count: p.TabAllCount()},
		{Key: "vod", Label: "视频", Count: p.GroupCount("vod")},
		{Key: "art", Label: "小说", Count: p.GroupCount("art")},
		{Key: "manga", Label: "漫画", Count: p.GroupCount("manga")},
	}
	for i := range tabs {
		tabs[i].Href = p.tabHref(tabs[i].Key)
		tabs[i].On = cur == tabs[i].Key
	}
	return tabs
}

// PagerNums returns the page number window produced by v11 mac_paging with
// half=5 and limit=1 (PageBuilderMacPaging::pageParam): totals <=5 show every
// page; otherwise a 5-number window (or the right-most 6 numbers when the
// current page is in the trailing tail), centered around the current page.
func (p Page) PagerNums() []int {
	total := p.TotalPagesN()
	cur := p.CurrentPage()
	if total <= pagerHalf {
		nums := make([]int, 0, total)
		for i := 1; i <= total; i++ {
			nums = append(nums, i)
		}
		return nums
	}
	left := pagerHalf / 2      // floor(5/2) = 2
	right := total - pagerHalf // total - 5
	var from, to int
	switch {
	case cur <= left:
		from, to = 1, pagerHalf
	case cur > right:
		from, to = right, total
	default:
		from, to = cur-left, cur+left
	}
	nums := make([]int, 0, to-from+1)
	for i := from; i <= to; i++ {
		nums = append(nums, i)
	}
	return nums
}

// PagerNumMin returns the smallest page number in the window (or 1 when
// empty), mirroring browse_pager.twig's page_num_min.
func (p Page) PagerNumMin() int {
	nums := p.PagerNums()
	if len(nums) == 0 {
		return 1
	}
	return nums[0]
}

// PagerNumMax returns the largest page number in the window (or TotalPagesN
// when empty), mirroring browse_pager.twig's page_num_max.
func (p Page) PagerNumMax() int {
	nums := p.PagerNums()
	if len(nums) == 0 {
		return p.TotalPagesN()
	}
	return nums[len(nums)-1]
}

// PagerShowFirst reports whether the leading "1" page link is rendered.
func (p Page) PagerShowFirst() bool { return p.PagerNumMin() > 1 }

// PagerShowLeftDots reports whether a leading ellipsis is rendered.
func (p Page) PagerShowLeftDots() bool { return p.PagerNumMin() > 2 }

// PagerShowLast reports whether the trailing last-page link is rendered.
func (p Page) PagerShowLast() bool { return p.PagerNumMax() < p.TotalPagesN() }

// PagerShowRightDots reports whether a trailing ellipsis is rendered.
func (p Page) PagerShowRightDots() bool { return p.PagerNumMax() < p.TotalPagesN()-1 }

// PrevHref returns the previous page URL, or "" on the first page.
func (p Page) PrevHref() string {
	cur := p.CurrentPage()
	if cur <= 1 {
		return ""
	}
	return p.pageURL(cur - 1)
}

// NextHref returns the next page URL, or "" on the last page.
func (p Page) NextHref() string {
	cur := p.CurrentPage()
	if cur >= p.TotalPagesN() {
		return ""
	}
	return p.pageURL(cur + 1)
}

// PageHref returns the search URL for the given 1-based page number.
func (p Page) PageHref(n int) string {
	return p.pageURL(n)
}

// PageURLTemplate returns the pager URL with the v11 PAGELINK placeholder, used
// for the data-page-url progressive-enhancement hook.
func (p Page) PageURLTemplate() string {
	return "/search?wd=" + encodeQuery(p.WD) +
		"&module=" + encodeQuery(p.ModuleValue()) +
		"&page=PAGELINK"
}

// HotWordHref returns the search URL for a hot keyword.
func (p Page) HotWordHref(w string) string {
	return "/search?wd=" + encodeQuery(w)
}

func (p Page) tabHref(key string) string {
	wd := encodeQuery(p.WD)
	if key == "" || key == "all" {
		return "/search?wd=" + wd
	}
	return "/search?module=" + key + "&wd=" + wd
}

func (p Page) groupMoreHref(key string) string {
	return "/search?module=" + key + "&wd=" + encodeQuery(p.WD)
}

func (p Page) pageURL(page int) string {
	return "/search?wd=" + encodeQuery(p.WD) +
		"&module=" + encodeQuery(p.ModuleValue()) +
		"&page=" + strconv.Itoa(page)
}

// ModuleN returns the item's normalized module key (lowercased, default vod).
func (it Item) ModuleN() string { return normalizeModule(it.Module) }

// ModLabel returns the card badge label for the item's module (v11
// _item_meta.label, e.g. 影片/小说/漫画).
func (it Item) ModLabel() string { return modMetaMap[it.ModuleN()].label }

// Layout returns the card layout (landscape/portrait) for the item's module.
func (it Item) Layout() string { return modMetaMap[it.ModuleN()].layout }

// CardStyle returns the trusted card style attribute for the item's module.
func (it Item) CardStyle() template.CSS {
	return cardStyle(modMetaMap[it.ModuleN()].ar)
}

// CardHref resolves the card link following v11 search.twig: the explicit URL
// when set, otherwise the module-specific detail URL from the id
// (url_art/url_manga/url_topic/url_actor/url_role/url_website under the
// default url_rule), then /series/{id} when the item's type is a series type,
// then url_vod (/vod/{id}.html); "#" only when the item has no id.
func (p Page) CardHref(it Item) string {
	if it.URL != "" {
		return it.URL
	}
	switch it.ModuleN() {
	case "art":
		return detailURL("/art/", it.ID)
	case "manga":
		return detailURL("/manga/", it.ID)
	case "topic":
		return detailURL("/topic/", it.ID)
	case "actor":
		return detailURL("/actor/", it.ID)
	case "role":
		return detailURL("/role/", it.ID)
	case "website":
		return detailURL("/website/", it.ID)
	}
	if it.ID != 0 && it.TypeID != 0 && p.isSeriesType(it.TypeID) {
		return fmt.Sprintf("/series/%d", it.ID)
	}
	return detailURL("/vod/", it.ID)
}

// detailURL builds a default url_rule detail link for a non-zero id, or "#"
// when the id is zero (v11 `_id ? url_*(_id) : '#'`).
func detailURL(prefix string, id int) string {
	if id == 0 {
		return "#"
	}
	return prefix + strconv.Itoa(id) + ".html"
}

// isSeriesType reports whether typeID is one of the lulu series type ids
// (v11 `_item_tid in _series_ids`); a zero type id never matches.
func (p Page) isSeriesType(typeID int) bool {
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

// Src returns the cover image src: the resolved pic (falling back to
// pic_thumb) when it is not a "no picture" sentinel, else the module
// placeholder (v11 poster/novel/manga cover).
func (it Item) Src() string {
	pic := strings.TrimSpace(it.Pic)
	if pic == "" {
		pic = strings.TrimSpace(it.PicThumb)
	}
	if isNoPic(pic) {
		pic = ""
	}
	if pic != "" {
		return pic
	}
	switch it.ModuleN() {
	case "manga":
		return placeholderManga
	case "art":
		return placeholderNovel
	default:
		return placeholderPoster
	}
}

// CleanCategory returns the display category after the v11 filter (trim, drop
// empty/module-word/date-like labels); "" means "do not render a category".
func (it Item) CleanCategory() string {
	return cleanLabel(it.Category)
}

// CleanTags returns the display tags after the v11 filter (trim, drop
// empty/module-word/date-like labels), truncated to the first two.
func (it Item) CleanTags() []string {
	var out []string
	for _, t := range it.Tags {
		c := cleanLabel(t)
		if c == "" {
			continue
		}
		out = append(out, c)
		if len(out) == 2 {
			break
		}
	}
	return out
}
