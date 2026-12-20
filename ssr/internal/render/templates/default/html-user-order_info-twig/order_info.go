// Package orderinfo renders the default theme 会员中心「订单详情」page
// (GET /user/order-info?code=<订单号>, v11 UserTrade::orderInfo,
// theme/default/html/user/order_info.twig) as a server-side, JavaScript-free
// first screen.
//
// This package is a self-contained feature slice: it owns the typed order
// model, the embedded html/template and the render entrypoint. It is not yet
// wired into the shared render package (render.Render drives the minimal
// page.Model against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/order_info.twig, driven by
// app/web/controller/UserTrade.php:62 and OrderService::showOrder): the first
// screen — the member-center shell (left nav + logout), the mobile m-nav back
// header to /user/orders, the 订单详情 page title and the c-deflist detail
// sheet (订单编号/订单金额/金币/状态/支付方式/下单时间/支付时间) plus the
// conditional 去充值中心 CTA for unpaid orders — is fully server-rendered and
// readable without JavaScript. The v11 left-nav collapse, the i18n lang-switch
// and the date `friendly_date_i18n` relative-time `<span data-lang>` wrappers
// are progressive enhancement driven by JavaScript and are intentionally
// absent here; the date values are pre-resolved display strings (Order.
// CreatedAt/Order.PayTime) the integrator supplies, rendered as escaped plain
// text.
//
// Two structural guarantees, both mirroring v11 exactly (and shared with the
// sibling default/user member-center slice):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so the model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     never calls PageCacheGate, so the page is per-user and structurally
//     uncacheable. This package performs no cache read/write.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/order-info 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH，UserTrade::orderInfo 的 requireLogin），
//     不在本切片（页壳渲染），由整合人在 SSR 路由/守卫层接线。
//  2. render.Render 的 embed 通配目前不递归 templates/default/*，本包模板
//     尚未进入受信模板集，需整合人扩展 render 的 dispatch 或让内部页面 API
//     直接调用本包的 Render。
//  3. 数据契约：v11 OrderService::showOrder 只返回 {code,price,points,
//     pay_type,status,paid_at}，不返回 created_at/pay_time（模板引用
//     order.created_at/order.pay_time，实际渲染为空/"-"）。整合人需把 paid_at
//     映射到 PayTime，并从 payment_order.created_at 列补 CreatedAt，同时按
//     YuanAmount::normalize 规范化 Price（整元→int、带小数→float 的展示串）。
package orderinfo

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed order_info.html
var orderInfoFS embed.FS

var orderInfoTmpl = template.Must(template.ParseFS(orderInfoFS, "order_info.html"))

// Order is the recharge-order detail rendered by the page. It re-declares the
// render-half of the server-side trade order (server/service/trade/order) plus
// the two display fields the v11 template needs but v11 showOrder does not
// currently supply (CreatedAt/PayTime). Every field reaches the browser via
// html/template contextual escaping.
type Order struct {
	// Code is the order number (payment_order.code, v11 order.code); empty
	// renders the v11 '-' placeholder.
	Code string `json:"code,omitempty"`
	// Price is the normalized cash amount in 元 (v11 YuanAmount::normalize:
	// whole yuan → int, else float, e.g. "10"/"10.5"); empty renders "0".
	Price string `json:"price,omitempty"`
	// Points is the credited 金币 balance (payment_order.points).
	Points int64 `json:"points,omitempty"`
	// Status is payment_order.status: 1 = 已支付, any other value (0 pending,
	// 2 canceled) renders 未支付.
	Status int8 `json:"status,omitempty"`
	// PayType is the payment channel (v11 order.pay_type); empty renders '-'.
	PayType string `json:"pay_type,omitempty"`
	// CreatedAt is the pre-resolved 下单时间 display string (v11
	// `order.created_at|friendly_date_i18n`); empty renders empty.
	CreatedAt string `json:"created_at,omitempty"`
	// PayTime is the pre-resolved 支付时间 display string (v11
	// `order.pay_time|friendly_date_i18n`); empty renders the v11 '-' fallback.
	PayTime string `json:"pay_time,omitempty"`
}

// CodeOr returns the order number, falling back to the v11 '-' placeholder
// (v11 `order.code|default('-')`).
func (o Order) CodeOr() string {
	if o.Code == "" {
		return "-"
	}
	return o.Code
}

// PriceOr returns the normalized amount, falling back to "0" (v11
// `order.price|default(0)`).
func (o Order) PriceOr() string {
	if o.Price == "" {
		return "0"
	}
	return o.Price
}

// PayTypeOr returns the payment channel, falling back to '-' (v11
// `order.pay_type|default('-')`).
func (o Order) PayTypeOr() string {
	if o.PayType == "" {
		return "-"
	}
	return o.PayType
}

// PayTimeOr returns the payment time, falling back to '-' when the order has
// no payment time (v11 `order.pay_time is defined and > 0` else '-').
func (o Order) PayTimeOr() string {
	if o.PayTime == "" {
		return "-"
	}
	return o.PayTime
}

// StatusPaid reports whether the order is 已支付 (v11 `order.status == 1`).
func (o Order) StatusPaid() bool { return o.Status == 1 }

// ShowPayAction reports whether the 去充值中心 CTA renders (v11
// `order.status != 1 and order.code is defined`). showOrder always returns a
// code string, so the code-presence guard is always satisfied and the CTA is
// driven purely by the unpaid status.
func (o Order) ShowPayAction() bool { return o.Status != 1 }

// OrderInfoPage renders GET /user/order-info?code=<订单号>. The page is
// login-gated (member-only/私有 per page-matrix.tsv): the integrator's page
// guard 302-redirects guests to /user/login before this render runs. It has no
// Canonical field — see the package doc.
type OrderInfoPage struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 订单详情 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// Order is the recharge-order detail; a required value (v11 aborts 404
	// before rendering when the order is missing).
	Order Order `json:"order"`
}

// Render executes the default theme order detail template into w.
func Render(w io.Writer, p OrderInfoPage) error {
	return orderInfoTmpl.Execute(w, p)
}
