// Package user_orders renders the lulu (噜噜视频) theme member-center recharge
// order list page (GET /user/orders, v11 theme/lulu/html/user/orders.twig,
// driven by app/web/controller/UserTrade.php::orders → OrderService::listOwn)
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/html-user-orders-twig/*), so the internal page API must render
// this page through this package directly — that wiring is pending integration
// (待联调). It does not touch any public template, registry, route, menu or
// shared model.
//
// Faithful to v11 (theme/lulu/html/user/orders.twig extending lulu base.twig,
// reusing OrderService::listOwn's {items, total, page, per_page} envelope): the
// first screen — the document shell (<title> "充值记录 - {_doc_site}", the two
// page_css stylesheet links), the mine-shell compact bar (back-to-/user link,
// 充值记录 title, theme-toggle button), the orders-page header (h1 充值记录 /
// 已支付与待支付的订单都会列在这里 / 我的钱包 wallet link to /user/plog), the
// server-rendered order list (单号 / status badge / price·points / creation
// time / 详情 or 支付 action), the browse pager (widget/browse_pager.twig with
// page_url set) and the empty state — is fully server-rendered and
// readable/navigable without JavaScript. The theme toggle
// (data-k-theme-toggle), the refresh button (onclick="location.reload()") and
// the pager jump field (data-lulu-pager-jump) are progressive-enhancement hooks
// emitted as inert markup that JavaScript consumes later; none of them is
// required for the first screen to be readable.
//
// Escaping contract (v11 orders.twig):
//
//   - order.code and order.created_at are plain text and are escaped
//     contextually by html/template (text/attribute/URL). order.code is
//     additionally RFC 3986 percent-encoded when embedded in the 详情/支付
//     links (v11 `_code|url_encode`), matching Twig's url_encode (space →
//     %20, unlike Go's urlquery which produces '+').
//   - order.price is the cash amount in 元 already normalized by the internal
//     page API (v11 YuanAmount::normalize: whole yuan "10", fractional yuan
//     "10.5"). It is carried as a float64 (like the sibling default
//     html-user-orders-twig slice) and rendered directly; zero/missing renders
//     "¥0" (v11 `price|default(0)`).
//   - order.status is an integer (0=待支付 / 1=已支付 / 2=已取消(预留)); the
//     label and badge class are resolved server-side (v11 `_st == 1 ?
//     is-paid/已支付 : (_st == 0 ? is-pending/待支付 : 未支付)`), never as a
//     user-controlled string.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so no model here has a Canonical field and no template renders one
//     — a canonical URL is structurally impossible.
//  2. Member-center pages never enter the page cache. v11's
//     MemberPageController and its subclasses never call PageCacheGate
//     (opt-in), so the page is per-user and structurally uncacheable. This
//     package performs no cache read/write either; render is stateless.
//
// Out of scope / 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//
//  1. 页面守卫：未登录访问 /user/orders 302 到 /user/login（v11
//     UserTrade::orders 走 requireLogin()）——不在本切片（页壳渲染），由整合人
//     在 SSR 路由/守卫层接线。
//  2. 数据源：「本人订单」查询由 trade read model 的 listOwn 提供（items/total/
//     page/per_page），由整合人实现 GORM 查询并映射到本包 Page 模型；价格按
//     YuanAmount::normalize 归一为整元 "10" / 带小数 "10.5" 的展示形态后再
//     注入本包 OrderItem.Price。
//  3. render.Render 的 embed 通配目前不递归 templates/lulu/html-user-orders-twig/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部
//     页面 API 直接调用本包的 Render。
package user_orders

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
)

//go:embed orders.html
var ordersFS embed.FS

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// The two stylesheet URLs from v11 orders.twig `{% block page_css %}` with
// their hardcoded cache-busting version queries.
const (
	mineCSS   = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"
	ordersCSS = defaultAssetBase + "/css/lulu-user-orders.css?v=1794744000"
)

// Zh-Hans defaults mirroring v11.
const (
	defaultLang    = "zh-Hans"
	defaultTitle   = "充值记录" // v11 _title
	defaultPerPage = 20     // v11 orders.per_page default
	// pageURL is the v11 orders.twig browse_pager page_url template; PAGELINK
	// is the mac_url_page placeholder replaced with the page number.
	pageURL = "/user/orders?page=PAGELINK"
	// pageSP is the v11 browse_pager page_sp default ('-').
	pageSP = "-"
)

// iconBodies maps icon.twig names to their inner SVG path markup for the two
// icons orders.twig uses (widget/icon.twig). These are static, trusted strings
// (never user input); svgIcon embeds them into the fixed inline-SVG shell of
// icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the inline-SVG shell of v11 widget/icon.twig for the given
// icon name and size (size defaults to 20). Unknown names render an empty,
// aria-hidden SVG body, mirroring the v11 icon.twig fallback.
func svgIcon(name string, size int) template.HTML {
	if size <= 0 {
		size = 20
	}
	body := iconBodies[name]
	return template.HTML(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">%s</svg>`,
		size, size, body))
}

// urlencode mirrors v11's Twig `url_encode` filter (RFC 3986, space → %20).
// Go's url.QueryEscape encodes the space as '+' (application/x-www-form-urlencoded);
// replacing the '+' with %20 yields the same bytes as PHP rawurlencode / Twig
// url_encode. It is applied to the order code before it is embedded in the
// 详情/支付 links.
func urlencode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

var ordersTmpl = template.Must(template.New("orders.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(ordersFS, "orders.html"))

// Page is the typed model for the lulu theme 充值记录 first screen. Every field
// that reaches the browser is escaped contextually by html/template; the order
// code is additionally URL-encoded when embedded in the 详情/支付 links.
//
// The member-page envelope deliberately has no Canonical/Robots/alternates
// fields: member pages are outside url_rule and must never emit page.canonical
// (08-member.md E + G08). The resolved site name, the order list and the
// pagination are produced by the internal page API before rendering (the SSR
// process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "充值记录 - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Items are the current page recharge-order rows (v11 orders.items).
	Items []OrderItem `json:"items,omitempty"`
	// Total is the total number of the member's orders (v11 orders.total),
	// shown in the "共 N 条" meta line and used to derive the page count.
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page (v11 orders.page, default 1).
	Page int `json:"page,omitempty"`
	// PerPage is the page size (v11 orders.per_page, default 20; ≤0 → 20).
	PerPage int `json:"per_page,omitempty"`
}

// OrderItem is one "my recharge order" entry, mirroring the field shape of v11
// OrderService::listOwn() (app/common/service/trade/OrderService.php:556). The
// lulu orders.twig reads code/price/points/status/created_at; pay_type/paid_at
// are carried for the trade read-model contract (rendered by the sibling
// order_info slice, not here).
type OrderItem struct {
	// Code is the order number (v11 payment_order.code).
	Code string `json:"code,omitempty"`
	// Price is the order amount in 元, already normalized by the internal page
	// API (v11 YuanAmount::normalize: whole yuan "10", fractional yuan "10.5").
	Price float64 `json:"price,omitempty"`
	// Points is the credited 金币 (v11 payment_order.points).
	Points int64 `json:"points,omitempty"`
	// PayType is the payment channel code (v11 pay_type); not rendered by
	// orders.twig but part of the listOwn contract.
	PayType string `json:"pay_type,omitempty"`
	// Status is the order state: 0=待支付 / 1=已支付 / 2=已取消(预留).
	Status int `json:"status"`
	// PaidAt is the payment time (v11 paid_at); not rendered by orders.twig
	// but part of the listOwn contract.
	PaidAt string `json:"paid_at,omitempty"`
	// CreatedAt is the order creation time (v11 created_at), rendered verbatim
	// inside a <time> element.
	CreatedAt string `json:"created_at,omitempty"`
}

// IsPaid reports whether the order is paid (v11 `_st == 1`); it drives the
// is-paid badge, the 已支付·金币 branch and the 详情 action.
func (o OrderItem) IsPaid() bool { return o.Status == 1 }

// IsPending reports whether the order is still unpaid with the is-pending badge
// (v11 `_st == 0`). Any other status (2=已取消/预留, unknown) renders the
// classless 未支付 badge.
func (o OrderItem) IsPending() bool { return o.Status == 0 }

// OrderInfoURL is the 详情 link target for a paid order (v11
// `/user/order-info?code={{ _code|url_encode }}`). The code is RFC 3986
// percent-encoded before it is embedded, matching Twig's url_encode.
func (o OrderItem) OrderInfoURL() template.URL {
	return template.URL("/user/order-info?code=" + urlencode(o.Code))
}

// PayURL is the 支付 link target for an unpaid order (v11
// `/user/pay?order_code={{ _code|url_encode }}`). The code is RFC 3986
// percent-encoded before it is embedded, matching Twig's url_encode.
func (o OrderItem) PayURL() template.URL {
	return template.URL("/user/pay?order_code=" + urlencode(o.Code))
}

// DocTitle returns the document <title> (v11
// `{% block title %}{{ _title }} - {{ _doc_site }}{% endblock %}`). An
// explicit Title wins; otherwise "充值记录 - {SiteName}", then "充值记录".
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// LangOr returns the html lang attribute value, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return defaultLang
}

// MineCSS returns the lulu-mine stylesheet URL (v11 page_css).
func (Page) MineCSS() string { return mineCSS }

// OrdersCSS returns the lulu-user-orders stylesheet URL (v11 page_css).
func (Page) OrdersCSS() string { return ordersCSS }

// HasItems reports whether the order list has any rows (v11 `_items|length`).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// PerPageOr returns the effective page size, defaulting to 20 (v11
// `_per <= 0 ? 20 : _per`).
func (p Page) PerPageOr() int {
	if p.PerPage <= 0 {
		return defaultPerPage
	}
	return p.PerPage
}

// TotalPages returns the total page count = ceil(Total/PerPage), clamped to at
// least 1 (v11 `_pages = ceil(_total/_per); if _pages < 1 → 1`).
func (p Page) TotalPages() int {
	pages := 0
	if p.Total > 0 {
		pages = (p.Total + p.PerPageOr() - 1) / p.PerPageOr()
	}
	if pages < 1 {
		pages = 1
	}
	return pages
}

// HasPager reports whether the browse pager must render (more than one page),
// mirroring browse_pager.twig's `{% if _total > 1 %}` gate.
func (p Page) HasPager() bool { return p.TotalPages() > 1 }

// pagerState returns the clamped (cur, total) page pair, mirroring
// browse_pager.twig: total is clamped to [1,∞), cur to [1, total].
func (p Page) pagerState() (cur, total int) {
	total = p.TotalPages()
	if total < 1 {
		total = 1
	}
	cur = p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > total {
		cur = total
	}
	return cur, total
}

// PagerCur returns the clamped current page.
func (p Page) PagerCur() int { cur, _ := p.pagerState(); return cur }

// PagerTotal returns the clamped total page count.
func (p Page) PagerTotal() int { _, total := p.pagerState(); return total }

// PagerHasPrev reports whether a previous-page link renders (v11 `_cur > 1`).
func (p Page) PagerHasPrev() bool { cur, _ := p.pagerState(); return cur > 1 }

// PagerHasNext reports whether a next-page link renders (v11 `_cur < _total`).
func (p Page) PagerHasNext() bool { cur, total := p.pagerState(); return cur < total }

// PagerPrevHref returns the previous-page href (v11 mac_url_page(page_url, _prev)).
func (p Page) PagerPrevHref() string {
	cur, _ := p.pagerState()
	if cur <= 1 {
		return ""
	}
	return pagerHref(cur - 1)
}

// PagerNextHref returns the next-page href (v11 mac_url_page(page_url, _next)).
func (p Page) PagerNextHref() string {
	cur, total := p.pagerState()
	if cur >= total {
		return ""
	}
	return pagerHref(cur + 1)
}

// PageHref returns the page URL for page n (v11 mac_url_page('/user/orders?page=PAGELINK', n)).
func (Page) PageHref(n int) string { return pagerHref(n) }

// pagerHref replaces the PAGELINK placeholder in the orders page_url template
// with the page number (v11 PageBuilderMacPaging::urlPage — there is no '-'
// before PAGELINK in '/user/orders?page=PAGELINK', so the plain PAGELINK
// replacement path applies).
func pagerHref(n int) string {
	return strings.ReplaceAll(pageURL, "PAGELINK", strconv.Itoa(n))
}

// PageNum returns the page-number window produced by v11 mac_paging with
// pageHalf=5 (PageBuilderMacPaging::pageParam): [1..total] when total ≤ 5,
// otherwise a half-5 window. The right-edge window reproduces the v11
// off-by-one verbatim — when current > total-5 the loop runs from (total-5) to
// total inclusive, yielding six numbers (v10 mac_paging behaviour kept for
// B02 现状复现).
func (p Page) PageNum() []int {
	cur, total := p.pagerState()
	if total <= 5 {
		out := make([]int, 0, total)
		for i := 1; i <= total; i++ {
			out = append(out, i)
		}
		return out
	}
	left := 2
	right := total - 5
	var from, to int
	switch {
	case cur <= left:
		from, to = 1, 5
	case cur > right:
		from, to = right, total
	default:
		from, to = cur-left, cur+left
	}
	out := make([]int, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// PageNumMin returns the smallest number in the mac_paging window.
func (p Page) PageNumMin() int {
	nums := p.PageNum()
	if len(nums) == 0 {
		return 1
	}
	return nums[0]
}

// PageNumMax returns the largest number in the mac_paging window.
func (p Page) PageNumMax() int {
	nums := p.PageNum()
	if len(nums) == 0 {
		return 1
	}
	return nums[len(nums)-1]
}

// HasPrefixLink reports whether the boundary "1" link renders before the window
// (v11 `_pg.page_num_min > 1`).
func (p Page) HasPrefixLink() bool { return p.PageNumMin() > 1 }

// HasPrefixEllipsis reports whether the leading ellipsis renders (v11
// `_pg.page_num_min > 2`).
func (p Page) HasPrefixEllipsis() bool { return p.PageNumMin() > 2 }

// HasSuffixLink reports whether the boundary "total" link renders after the
// window (v11 `_pg.page_num_max < _total`).
func (p Page) HasSuffixLink() bool { return p.PageNumMax() < p.PagerTotal() }

// HasSuffixEllipsis reports whether the trailing ellipsis renders (v11
// `_pg.page_num_max < _total - 1`).
func (p Page) HasSuffixEllipsis() bool { return p.PageNumMax() < p.PagerTotal()-1 }

// PagerUID returns the jump-input id (v11 `lulu-pg-{cur}-{total}`).
func (p Page) PagerUID() string {
	cur, total := p.pagerState()
	return "lulu-pg-" + strconv.Itoa(cur) + "-" + strconv.Itoa(total)
}

// PagerPageURL returns the raw page_url template carried on the pager nav's
// data-page-url attribute (v11 `_url_tpl|e('html_attr')`).
func (Page) PagerPageURL() string { return pageURL }

// PagerPageSP returns the page_sp separator carried on the pager nav's
// data-page-sp attribute (v11 `page_sp|default('-')`).
func (Page) PagerPageSP() string { return pageSP }

// PageLink is one numbered pager entry (current page has Active set).
type PageLink struct {
	Num    int
	Href   string
	Active bool
}

// PageLinks returns the windowed page-number links from mac_paging, with the
// current page marked Active (v11 browse_pager.twig `{% for num in _pg.page_num %}`).
func (p Page) PageLinks() []PageLink {
	cur, _ := p.pagerState()
	nums := p.PageNum()
	out := make([]PageLink, 0, len(nums))
	for _, n := range nums {
		out = append(out, PageLink{Num: n, Href: pagerHref(n), Active: n == cur})
	}
	return out
}

// Render executes the lulu theme 充值记录 template into w.
func Render(w io.Writer, p Page) error {
	return ordersTmpl.Execute(w, p)
}
