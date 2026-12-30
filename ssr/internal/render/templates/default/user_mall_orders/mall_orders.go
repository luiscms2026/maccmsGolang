// Package usermallorders renders the default theme 兑换记录 page
// (`/user/mall-orders`, v11 UserMall::mallOrders, theme/default/html/user/
// mall_orders.twig) as a server-side, JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/user/mall_orders.twig): the first screen
// — the document title (兑换记录 - site.name), the order list (goods name,
// 成功/失败/处理中 status, -N 金币, created_at, the delivery fields 卡号/密码/
// VIP天数/下载额度 and remarks) and the pager — is fully server-rendered. The
// card_pwd is already server-decrypted (issue #729) before reaching this model.
//
// The member-page envelope deliberately carries no Canonical/Robots/alternates
// (v11 user/_user_layout.twig sets no page.canonical/page.alternates).
package usermallorders

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed mall_orders.html
var ordersFS embed.FS

var ordersTmpl = template.Must(template.ParseFS(ordersFS, "mall_orders.html"))

// defaultTitle is the v11 title_user_mall_orders fallback (兑换记录).
const defaultTitle = "兑换记录"

// Page is the typed model for the default theme 兑换记录 first screen.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "兑换记录 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation.
	Nav []page.Item `json:"nav,omitempty"`

	// Items are the current page order rows (v11 mall_orders.items).
	Items []OrderItem `json:"items,omitempty"`
	// Page is the current 1-based page (v11 mall_orders.page).
	Page int `json:"page,omitempty"`
	// PageCount is the total page count (v11 mall_orders.pagecount).
	PageCount int `json:"pagecount,omitempty"`

	// Error is the page-level error message (错误态).
	Error string `json:"error,omitempty"`
}

// OrderItem is one 兑换记录 row (v11 MallOrderService::pageListOwn item).
type OrderItem struct {
	ID        int64  `json:"id"`
	GoodsName string `json:"goods_name"`
	GoodsType string `json:"goods_type"` // vip/card/download_quota
	// Status is the order state: 1=成功 / 2=失败 / 其它=处理中.
	Status int `json:"status"`
	// Points is the coin cost (rendered as -N 金币).
	Points int `json:"points"`
	// CreatedAt is the order time.
	CreatedAt string `json:"created_at,omitempty"`
	// Delivery carries the redeemed item (card_no/card_pwd/days/quota).
	Delivery Delivery `json:"delivery,omitempty"`
	// Remarks is the admin remark.
	Remarks string `json:"remarks,omitempty"`
}

// Delivery carries the redeemed item detail (v11 vo.delivery).
type Delivery struct {
	CardNo  string `json:"card_no,omitempty"`
	CardPwd string `json:"card_pwd,omitempty"`
	Days    string `json:"days,omitempty"`
	Quota   string `json:"quota,omitempty"`
}

// StatusLabel returns the order state label (v11 成功/失败/处理中).
func (o OrderItem) StatusLabel() string {
	switch o.Status {
	case 1:
		return "成功"
	case 2:
		return "失败"
	default:
		return "处理中"
	}
}

// StatusClass returns the order state CSS class (is-ok/is-fail/is-pending).
func (o OrderItem) StatusClass() string {
	switch o.Status {
	case 1:
		return "is-ok"
	case 2:
		return "is-fail"
	default:
		return "is-pending"
	}
}

// TypeLabel returns the goods type label.
func (o OrderItem) TypeLabel() string {
	switch o.GoodsType {
	case "vip":
		return "VIP天数"
	case "card":
		return "充值卡密"
	case "download_quota":
		return "下载额度"
	default:
		return o.GoodsType
	}
}

// DocTitle returns the document <title>.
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

// HasItems reports whether the order list renders.
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// HasPager reports whether the pager renders.
func (p Page) HasPager() bool { return p.PageCount > 1 }

// CurrentPage returns the 1-based current page, clamped to at least 1.
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PagerURL builds the no-JS page link (/user/mall-orders?page=N).
func (p Page) PagerURL(n int) string {
	return "/user/mall-orders?page=" + strconv.Itoa(n)
}

// HasPrev / HasNext report pager edges.
func (p Page) HasPrev() bool { return p.CurrentPage() > 1 }
func (p Page) HasNext() bool { return p.CurrentPage() < p.PageCount }

// PrevPage / NextPage clamp the pager edges.
func (p Page) PrevPage() int {
	if p.CurrentPage() > 1 {
		return p.CurrentPage() - 1
	}
	return 1
}
func (p Page) NextPage() int {
	if p.CurrentPage() < p.PageCount {
		return p.CurrentPage() + 1
	}
	return p.PageCount
}

// Render executes the default theme 兑换记录 template into w.
func Render(w io.Writer, p Page) error {
	return ordersTmpl.Execute(w, p)
}
