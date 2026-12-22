// Package usermall renders the default theme 金币商城 page (`/user/mall`, v11
// UserMall::mall, theme/default/html/user/mall.twig) as a server-side,
// JavaScript-free first screen.
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the render entrypoint. It is not wired into
// the shared render package (render.Render drives the minimal page.Model
// against templates/*.html), so the internal page API must render through this
// package directly — that wiring is pending integration (待联调).
//
// Faithful to v11 (theme/default/html/user/mall.twig): the first screen — the
// document title (金币商城 - site.name), the 我的金币 points hero, the type tabs
// (全部/VIP天数/充值卡密/下载额度), the goods grid (type/name/points/stock, with
// 已售罄 for stock ≤ 0) and the pager — is fully server-rendered. The exchange
// confirm/success/orders/card-redeem modals and the goods-orders ajax are
// JavaScript-driven (user-mall-api.js / user-cards-api.js) and are intentionally
// absent here; the 兑换 buttons are rendered as inert data-um-exchange hooks.
//
// The member-page envelope deliberately carries no Canonical/Robots/alternates
// (v11 user/_user_layout.twig sets no page.canonical/page.alternates).
package usermall

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed mall.html
var mallFS embed.FS

var mallTmpl = template.Must(template.ParseFS(mallFS, "mall.html"))

const (
	// defaultTitle is the v11 title_user_mall fallback (金币商城).
	defaultTitle = "金币商城"
	// defaultLimit is the v11 mall goods page size default (20).
	defaultLimit = 20
)

// Page is the typed model for the default theme 金币商城 first screen.
type Page struct {
	// SiteName is site.name, the document <title> suffix.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title>; empty falls back to
	// "金币商城 - {SiteName}".
	Title string `json:"title,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…).
	Nav []page.Item `json:"nav,omitempty"`

	// Points is the member's coin balance (v11 user.points, "--" when not
	// logged in).
	Points string `json:"points,omitempty"`

	// Type is the current goods tab (''/vip/card/download_quota).
	Type string `json:"type,omitempty"`
	// Items are the current page goods cards (v11 mall.items).
	Items []Goods `json:"items,omitempty"`
	// Total is the matched goods count (v11 mall.total).
	Total int `json:"total,omitempty"`
	// Page is the current 1-based page (v11 page).
	Page int `json:"page,omitempty"`
	// Limit is the page size (v11 limit, default 20).
	Limit int `json:"limit,omitempty"`

	// Error is the page-level error message (错误态).
	Error string `json:"error,omitempty"`
}

// Goods is one mall goods card (v11 mall.items row).
type Goods struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // vip/card/download_quota
	// Name is the goods display name.
	Name string `json:"name"`
	// Points is the coin price.
	Points int `json:"points"`
	// Stock is the remaining stock; ≤ 0 renders 已售罄.
	Stock int `json:"stock"`
}

// TypeLabel returns the goods type label (v11 mall_type_* zh-Hans).
func (g Goods) TypeLabel() string {
	switch g.Type {
	case "vip":
		return "VIP天数"
	case "card":
		return "充值卡密"
	case "download_quota":
		return "下载额度"
	default:
		return g.Type
	}
}

// SoldOut reports whether the goods is out of stock (v11 `item.stock <= 0`).
func (g Goods) SoldOut() bool { return g.Stock <= 0 }

// PointsOr returns the member's coin balance, falling back to "--".
func (p Page) PointsOr() string {
	if p.Points == "" {
		return "--"
	}
	return p.Points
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

// HasItems reports whether the goods grid renders.
func (p Page) HasItems() bool { return len(p.Items) > 0 }

// IsTabActive reports whether tab t is the current tab (v11 `_type == _t`).
func (p Page) IsTabActive(t string) bool { return p.Type == t }

// TabURL builds the tab filter link (/user/mall?type=…).
func (p Page) TabURL(t string) string {
	if t == "" {
		return "/user/mall"
	}
	return "/user/mall?type=" + t
}

// PageCount returns the total page count (v11 ceil(total/limit)).
func (p Page) PageCount() int {
	limit := p.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if p.Total <= 0 {
		return 0
	}
	return (p.Total + limit - 1) / limit
}

// HasPager reports whether the pager renders.
func (p Page) HasPager() bool { return p.PageCount() > 1 }

// CurrentPage returns the 1-based current page, clamped to at least 1.
func (p Page) CurrentPage() int {
	if p.Page < 1 {
		return 1
	}
	return p.Page
}

// PagerURL builds the no-JS page link (/user/mall?type=…&page=N).
func (p Page) PagerURL(n int) string {
	if p.Type != "" {
		return "/user/mall?type=" + p.Type + "&page=" + strconv.Itoa(n)
	}
	return "/user/mall?page=" + strconv.Itoa(n)
}

// HasPrev / HasNext report pager edges.
func (p Page) HasPrev() bool { return p.CurrentPage() > 1 }
func (p Page) HasNext() bool { return p.CurrentPage() < p.PageCount() }

// PrevPage / NextPage clamp the pager edges.
func (p Page) PrevPage() int {
	if p.CurrentPage() > 1 {
		return p.CurrentPage() - 1
	}
	return 1
}
func (p Page) NextPage() int {
	if p.CurrentPage() < p.PageCount() {
		return p.CurrentPage() + 1
	}
	return p.PageCount()
}

// Render executes the default theme 金币商城 template into w.
func Render(w io.Writer, p Page) error {
	return mallTmpl.Execute(w, p)
}
