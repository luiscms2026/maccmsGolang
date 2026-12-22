// Package userorders renders the default theme 会员充值记录 page
// (`/user/orders`, v11 UserTrade::orders, theme/default/html/user/orders.twig)
// as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调). It does not
// touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/orders.twig, which extends
// user/_user_layout.twig): the first screen — the document title (充值记录 -
// site.name), the recharge-order list (单号, 已支付/待支付 state, ¥price +
// 金币 +points, 时间), the 支付/详情 link (both target /user/order-info?code=…),
// the empty state (暂无内容~~) and the pager (/user/orders?page=N) — is fully
// server-rendered and readable without JavaScript.
//
// The member-page envelope deliberately carries no Canonical/Robots/alternates
// (v11 user/_user_layout.twig sets no page.canonical/page.alternates), so this
// slice renders the document shell with only title + lang.
//
// The order-code link is RFC 3986 percent-encoded before it is embedded in the
// 支付/详情 href (v11 `order.code|url_encode`), matching Twig's rawurlencode.
// No real payment is wired here: the slice only renders display fields
// (code/price/points/status/created_at) already normalized by the internal page
// API; the 支付 action navigates to /user/order-info.
package userorders

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed orders.html
var ordersFS embed.FS

var ordersTmpl = template.Must(template.ParseFS(ordersFS, "orders.html"))

const (
	// defaultTitle is the v11 title_user_orders fallback (充值记录).
	defaultTitle = "充值记录"
	// defaultEmptyText is the v11 empty-state copy (ui_d627754e79 暂无内容~~).
	defaultEmptyText = "暂无内容~~"
	// defaultPerPage is the v11 orders.per_page factory default (20).
	defaultPerPage = 20
)

// urlencode mirrors Twig's url_encode (rawurlencode): RFC 3986 percent-encoding
// with space as %20 (not the form-style +).
func urlencode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Page is the typed model for the default theme 充值记录 first screen. Every
// field that reaches the browser is escaped contextually by html/template; the
// order code is additionally URL-encoded when embedded in the links.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "充值记录 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// shared page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Items are the current page recharge-order rows (v11 orders.items).
	Items []OrderItem `json:"items,omitempty"`
	// Total is the total number of the member's orders (v11 orders.total).
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page (v11 orders.page, default 1).
	Page int `json:"page,omitempty"`
	// PerPage is the page size (v11 orders.per_page, default 20).
	PerPage int `json:"per_page,omitempty"`

	// Error is the page-level error message (错误态). When non-empty the page
	// renders a controlled error state instead of the order list and pager.
	Error string `json:"error,omitempty"`
}

// OrderItem is one "my recharge order" entry, mirroring the field shape the
// default orders.twig reads (v11 OrderService::listOwn: code/status/price/
// points/created_at). Price is already normalized to a display string by the
// internal page API (YuanAmount::normalize: whole yuan "10", fractional "10.5").
type OrderItem struct {
	// Code is the order number (v11 payment_order.code).
	Code string `json:"code,omitempty"`
	// Status is the order state: 0=待支付 / 1=已支付.
	Status int `json:"status"`
	// Price is the order amount in 元, normalized display string.
	Price string `json:"price,omitempty"`
	// Points is the credited 金币 (v11 payment_order.points).
	Points int64 `json:"points,omitempty"`
	// CreatedAt is the order creation time (v11 created_at), rendered verbatim.
	CreatedAt string `json:"created_at,omitempty"`
}

// IsPaid reports whether the order is paid (v11 `order.status == 1`).
func (o OrderItem) IsPaid() bool { return o.Status == 1 }

// PriceOr returns the normalized amount, falling back to "0" (v11
// `order.price|default(0)`).
func (o OrderItem) PriceOr() string {
	if o.Price == "" {
		return "0"
	}
	return o.Price
}

// OrderInfoURL is the 支付/详情 link target (v11
// `/user/order-info?code={{ order.code|url_encode }}`). The code is RFC 3986
// percent-encoded before it is embedded.
func (o OrderItem) OrderInfoURL() template.URL {
	return template.URL("/user/order-info?code=" + urlencode(o.Code))
}

// DocTitle returns the document <title>: an explicit Title wins; otherwise
// "充值记录 - {SiteName}", then "充值记录".
func (p Page) DocTitle() string {
	if p.Title != "" {
		return p.Title
	}
	if p.SiteName != "" {
		return defaultTitle + " - " + p.SiteName
	}
	return defaultTitle
}

// LangOr returns the html lang, defaulting to zh-Hans.
func (p Page) LangOr() string {
	if p.Lang != "" {
		return p.Lang
	}
	return "zh-Hans"
}

// HasError reports whether the page must render the error state.
func (p Page) HasError() bool { return p.Error != "" }

// HasItems reports whether the order list renders (v11 `order_items|length > 0`).
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// EmptyText returns the empty-state copy (暂无内容~~).
func (Page) EmptyText() string { return defaultEmptyText }

// PageCount returns the total page count (v11 `ceil(total/per_page)`).
func (p Page) PageCount() int {
	per := p.PerPage
	if per <= 0 {
		per = defaultPerPage
	}
	if p.Total <= 0 {
		return 0
	}
	return (p.Total + per - 1) / per
}

// HasPager reports whether the pager renders (v11 `pg_count > 1`).
func (p Page) HasPager() bool { return p.PageCount() > 1 }

// CurrentPage returns the 1-based current page, clamped to at least 1.
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PagerURL builds the no-JS page link (/user/orders?page=N).
func (p Page) PagerURL(n int) string {
	return "/user/orders?page=" + strconv.Itoa(n)
}

// HasPrev reports whether a previous page exists.
func (p Page) HasPrev() bool { return p.CurrentPage() > 1 }

// HasNext reports whether a next page exists.
func (p Page) HasNext() bool { return p.CurrentPage() < p.PageCount() }

// PrevPage returns the previous page number, clamped to 1.
func (p Page) PrevPage() int {
	if p.CurrentPage() > 1 {
		return p.CurrentPage() - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to the last page.
func (p Page) NextPage() int {
	if p.CurrentPage() < p.PageCount() {
		return p.CurrentPage() + 1
	}
	return p.PageCount()
}

// Render executes the default theme 充值记录 template into w.
func Render(w io.Writer, p Page) error {
	return ordersTmpl.Execute(w, p)
}
