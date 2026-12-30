// Package user_order_info renders the lulu (噜噜视频) theme member-center recharge
// order detail page (v11 GET /user/order-info?code=<订单号> →
// UserTrade::orderInfo(), theme/lulu/html/user/order_info.twig) as a
// server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch
// any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/lulu/html/user/order_info.twig, driven by
// app/web/controller/UserTrade.php:61-84 + OrderService::showOrder
// app/common/service/trade/OrderService.php:598-618): the first screen — the
// document shell (title = `订单详情 - {_doc_site}` where _doc_site is
// lulu_brand.name fallback site.name), the two page_css stylesheet links, the
// compact bar (back-to-orders link, 订单详情 title, theme-toggle button), the
// orders-page header (h1 订单详情 / 查看这一笔充值订单 / 充值记录 wallet link)
// and the 订单详情 deflist card (订单编号/订单金额/金币/状态/支付方式/支付时间
// plus the conditional 继续支付 action) — is fully server-rendered and
// readable/navigable without JavaScript. The theme toggle (data-k-theme-toggle)
// and the ad slot are progressive-enhancement hooks emitted as inert markup
// that JavaScript consumes later; they are not required for the first screen to
// be readable.
//
// Escaping contract (v11 order_info.twig):
//
//   - order.code, order.pay_type and order.paid_at are plain text and are
//     escaped contextually by html/template (text/attribute/URL). order.code is
//     also URL-encoded when embedded in the 继续支付 link (v11
//     `_code|url_encode`), matching Twig's RFC 3986 url_encode.
//   - order.price is the cash amount in 元 already normalized by the internal
//     page API (v11 YuanAmount::normalize: whole yuan is "10", fractional yuan
//     is "10.5"). It is carried as a float64 (like the sibling default
//     html-user-orders-twig slice) and rendered directly; zero/missing renders
//     "¥0" (v11 `price|default(0)`).
//   - order.status is an integer (0=待支付 / 1=已支付 / 2=已取消(预留)); the
//     label is resolved server-side (v11 `_st == 1 ? 已支付 : (_st == 0 ?
//     待支付 : 未支付)`), never as a user-controlled string.
//
// Structural guarantees mirroring v11 (08-member.md E + G08, same as the
// sibling lulu/user package):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page, so no model here has a Canonical field and no template renders one.
//  2. Member-center pages never enter the page cache. The order is per-user
//     private data fetched in real time through the internal API
//     (09-trade.md §E); render is stateless and performs no cache read/write.
//
// Out of scope / 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//
//  1. 页面守卫：未登录访问 /user/order-info 302 到 /user/login，以及
//     `code` 为空或查无此单/不属于本人 404（UserTrade::orderInfo 的
//     requireLogin + abort(404)）—— 不在本切片（页壳渲染），由整合人在 SSR
//     路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/lulu/html-user-order_info-twig/*.html，
//     本包模板尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部
//     页面 API 直接调用本包的 Render。
//  3. 订单数据（order.code/price/points/pay_type/status/paid_at）由内部页面
//     API 经 /internal/v1/ 实时取（v11 OrderService::showOrder），价格按
//     YuanAmount::normalize 归一为整元 "10" / 带小数 "10.5" 的展示形态后再
//     注入本包 Page 模型；该内部 API 尚不存在。
//  4. 继续支付链接 /user/pay?order_code={code} 与主题脚本（切换主题、支付
//     收银台）是 JS 渐进增强，需整合人接上前台内部 API 与主题脚本。
package user_order_info

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"strings"
)

//go:embed order_info.html
var tmplFS embed.FS

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// The two stylesheet URLs from v11 order_info.twig `{% block page_css %}` with
// their hardcoded cache-busting version queries.
const (
	mineCSS   = defaultAssetBase + "/css/lulu-mine.css?v=1794762903"
	ordersCSS = defaultAssetBase + "/css/lulu-user-orders.css?v=1794744000"
)

// defaultTitle is the in-page/document heading (v11 `_title = '订单详情'`).
const defaultTitle = "订单详情"

// iconBodies maps icon.twig names to their inner SVG path markup for the two
// icons order_info.twig uses (widget/icon.twig). These are static, trusted
// strings (never user input); svgIcon embeds them into the fixed inline-SVG
// shell of icon.twig.
var iconBodies = map[string]string{
	"chevronL": `<path d="m15 18-6-6 6-6"/>`,
	"moon":     `<path fill="currentColor" stroke="none" fill-rule="evenodd" d="M9.528 1.718a.75.75 0 0 1 .162.819A8.97 8.97 0 0 0 9 6a9 9 0 0 0 9 9 8.97 8.97 0 0 0 3.463-.69.75.75 0 0 1 .981.98 10.503 10.503 0 0 1-9.694 6.46c-5.799 0-10.5-4.7-10.5-10.5 0-4.368 2.667-8.112 6.46-9.694a.75.75 0 0 1 .818.162Z" clip-rule="evenodd"/>`,
}

// svgIcon renders the lulu icon.twig inline-SVG for the named icon at the given
// size. Unknown names render an empty, aria-hidden SVG body, mirroring the v11
// icon.twig fallback when an icon name is absent.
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
// 继续支付 link.
func urlencode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

var orderInfoTmpl = template.Must(template.New("order_info.html").Funcs(template.FuncMap{
	"svgIcon": svgIcon,
}).ParseFS(tmplFS, "order_info.html"))

// Page is the typed model for the lulu theme 订单详情 first screen. Every field
// that reaches the browser is escaped contextually by html/template; the order
// code is additionally URL-encoded when embedded in the 继续支付 link.
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Title is the explicit document <title>. When empty, DocTitle falls back
	// to "订单详情 - {SiteName}" (v11 block title).
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`
	// Order is the recharge order entity rendered on the page (v11 `order`).
	Order Order `json:"order"`
}

// Order is the recharge order detail (v11 OrderService::showOrder, a subset of
// payment_order: code/price/points/pay_type/status/paid_at — no remarks, which
// are internal-only). Price is the cash amount in 元 already normalized by the
// internal page API (v11 YuanAmount::normalize: whole yuan 10, fractional 10.5).
type Order struct {
	// Code is the order number (v11 payment_order.code, the PAY… unique code).
	Code string `json:"code,omitempty"`
	// Price is the cash amount in 元, already normalized by the internal page
	// API (v11 YuanAmount::normalize: whole yuan as "10", fractional yuan as
	// "10.5"). Zero/missing renders "0" (v11 `price|default(0)`).
	Price float64 `json:"price,omitempty"`
	// Points is the credited 金币 (v11 payment_order.points).
	Points int64 `json:"points,omitempty"`
	// PayType is the selected channel display label (v11 payment_order.pay_type).
	PayType string `json:"pay_type,omitempty"`
	// Status is the order state: 0=待支付 / 1=已支付 / 2=已取消(预留).
	Status int `json:"status"`
	// PaidAt is the payment completion time (v11 payment_order.paid_at, display
	// form). Empty renders "-".
	PaidAt string `json:"paid_at,omitempty"`
}

// DocTitle returns the document <title> (v11
// `{% block title %}{{ _title }} - {{ _doc_site }}{% endblock %}`). An
// explicit Title wins; otherwise "订单详情 - {SiteName}", then "订单详情".
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// LangOr resolves the html lang attribute, defaulting to "zh-Hans".
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// MineCSS returns the lulu-mine stylesheet URL (v11 page_css).
func (Page) MineCSS() string { return mineCSS }

// OrdersCSS returns the lulu-user-orders stylesheet URL (v11 page_css).
func (Page) OrdersCSS() string { return ordersCSS }

// CodeOr returns the 订单编号 display value: the code when set, else "-"
// (v11 `_code ? _code : '-'`).
func (o Order) CodeOr() string {
	if o.Code != "" {
		return o.Code
	}
	return "-"
}

// PayTypeOr returns the 支付方式 display value: the pay_type when set, else "-"
// (v11 `_order.pay_type|default('-')`).
func (o Order) PayTypeOr() string {
	if o.PayType != "" {
		return o.PayType
	}
	return "-"
}

// PaidAtOr returns the 支付时间 display value: the paid_at when set, else "-"
// (v11 `_paid ? _paid : '-'`).
func (o Order) PaidAtOr() string {
	if o.PaidAt != "" {
		return o.PaidAt
	}
	return "-"
}

// StatusLabel resolves the 状态 display label exactly as v11:
// `_st == 1 ? 已支付 : (_st == 0 ? 待支付 : 未支付)` — status=2 (已取消/预留)
// and any unknown value render 未支付.
func (o Order) StatusLabel() string {
	switch o.Status {
	case 1:
		return "已支付"
	case 0:
		return "待支付"
	default:
		return "未支付"
	}
}

// HasContinuePay reports whether the 继续支付 action renders (v11
// `{% if _st != 1 %}`): true for every status except 已支付.
func (o Order) HasContinuePay() bool { return o.Status != 1 }

// PayURL is the 继续支付 link target (v11
// `/user/pay?order_code={{ _code|url_encode }}`). The code is RFC 3986
// percent-encoded before it is embedded, matching Twig's url_encode.
func (o Order) PayURL() template.URL {
	return template.URL("/user/pay?order_code=" + urlencode(o.Code))
}

// Render executes the lulu theme 订单详情 template into w.
func Render(w io.Writer, p Page) error {
	return orderInfoTmpl.Execute(w, p)
}
