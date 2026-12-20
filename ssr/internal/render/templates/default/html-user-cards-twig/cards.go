// Package usercards renders the default theme 会员中心「我的卡密记录」page —
// the JavaScript-free first screen of the login-gated GET /user/cards (v11
// `UserCards::cards()`, `default/html/user/cards.twig`) — as an independent Go
// html/template page that reuses the D09 card read model (the member's own
// redeemed cards, v11 `CardService::listOwn()`).
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/cards.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserCards.php:36 which
// reads app/common/service/trade/CardService.php:396 listOwn()): the first
// screen — document shell, the resolved title (充值卡记录 - site.name), the
// member-center shell (left nav + logout), the mobile back-to-member-center
// header, the 在线充值记录/充值卡记录 tab strip, the 兑换卡密 redeem form
// (卡号/密码/兑换卡密 button) and the server-side list of the member's own
// redeemed cards (card number, 已使用/未使用 status, face value 元 + optional
// 积分, used/created time) with the empty placeholder 暂无记录 and the
// server-side member pager — is fully server-rendered. The redeem submit
// itself (`POST /api/trade/cards/redeem`, the `data-mac-user-cards` component)
// and the `data-lang`/`data-placeholder`/`data-value` i18n switch are
// progressive enhancement driven by JavaScript; the zh-Hans fallback text is
// rendered inline so the first screen stays readable and navigable without JS.
// This slice emits no `<script>` element at all — component ≠ whole site, the
// redeem enhancement is wired by the integrator later.
//
// 复用 D09 卡密读模型: CardItem mirrors the field shape of v11
// CardService::list() (app/common/service/trade/CardService.php:225) — the row
// columns id/no/money/points/use_status/sale_status/user_id/used_at/created_at.
// Only the template-rendered subset (no, use_status, money, points, used_at,
// created_at) is surfaced for display; the remaining columns are carried for
// read-model parity and are not rendered. The cross-user "my redeemed cards"
// query (WHERE user_id = current member AND use_status = 1, id desc) is the
// data source's job and is pending integration (待联调): this slice only
// renders the already-aggregated `cards` envelope it receives.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so Page has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), and /user/cards is a
//     per-user private list, so this package performs no cache read/write.
//
// Escaping: every CardItem field reaches the browser via html/template
// contextual escaping. Card numbers, face values and times are plain strings
// rendered as text nodes (no raw HTML), and nav labels/URLs are escaped with
// unsafe URL schemes neutralized by html/template. The redeem form inputs carry
// no echoed user values (v11 cards.twig renders empty card_no/card_pwd inputs),
// so there is no reflected-value injection surface on this page.
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/cards 302 到 /user/login（v11
//     MemberPageController.requireLogin）—— 不在本切片，由整合人在 SSR
//     路由/守卫层接线（依赖 08-member 身份）。
//  2. 数据源：listOwn（本人已核销卡密，按 user_id 过滤 + id 倒序分页）读模型
//     由整合人在 server 侧实现，并把 `{items, total, page, per_page}` 经内部
//     页面 API 传入本包的 Cards；本包不直连业务库。
//  3. 核销提交：`POST /api/trade/cards/redeem` 的 JS 组件（data-mac-user-cards）
//     由整合人接上前台内部 API 与主题脚本；本切片只渲染表单骨架。
//  4. render.Render 的 embed 通配目前不递归 templates/default/html-user-cards-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package usercards

import (
	"embed"
	"html/template"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

// v11 i18n 出厂文案（zh-Hans；`theme_lang` 回退值固定）。
const (
	// DefaultTitle is the member-center heading and the <title> prefix
	// (v11 theme_lang('title_user_cards', '充值卡记录')).
	DefaultTitle = "充值卡记录"
	// DefaultPageBase is the member pager base path (v11 _pager.twig pg_url
	// '/user/cards?').
	DefaultPageBase = "/user/cards"
	// DefaultPerPage mirrors v11 UserCards::DEFAULT_PER_PAGE.
	DefaultPerPage = 20
)

//go:embed cards.html
var cardsFS embed.FS

var cardsTmpl = template.Must(template.ParseFS(cardsFS, "cards.html"))

// CardsTitle builds the v11 document <title> for GET /user/cards:
//
//	theme_lang('title_user_cards', '充值卡记录') - site.name
//
// The internal page API resolves Page.Title with this value before rendering.
// It is the single source of truth for the title rule.
func CardsTitle(siteName string) string {
	return DefaultTitle + " - " + siteName
}

// CardItem is one of the member's own redeemed cards. It mirrors the v11
// CardService::list() row field-for-field (id/no/money/points/use_status/
// sale_status/user_id/used_at/created_at); the template renders the subset
// no/use_status/money/points/used_at/created_at. Money is the printed 面值
// decimal(12,2) string (a display reference, never credited as points); Points
// is the integer value actually credited on redeem. Every rendered field
// reaches the browser via html/template contextual escaping.
type CardItem struct {
	ID         int64  `json:"id"`
	No         string `json:"no"`
	Money      string `json:"money"`
	Points     int64  `json:"points"`
	UseStatus  int8   `json:"use_status"`
	SaleStatus int8   `json:"sale_status"`
	UserID     uint64 `json:"user_id"`
	// UsedAt is the redeem time (datetime; empty when never used, which the
	// template folds back to CreatedAt).
	UsedAt    string `json:"used_at,omitempty"`
	CreatedAt string `json:"created_at"`
}

// Used reports whether the card has been consumed (v11
// `card.use_status is defined and card.use_status == 1`).
func (c CardItem) Used() bool { return c.UseStatus == 1 }

// HasPoints reports whether the card carried points and the template must
// render the `· N 积分` suffix (v11 `card.points is defined and card.points`).
func (c CardItem) HasPoints() bool { return c.Points > 0 }

// NoOr returns the card number; an empty number renders as the empty string
// (v11 card.no|default, the empty-string fallback).
func (c CardItem) NoOr() string { return c.No }

// MoneyOr returns the face value, falling back to "0" (v11
// `card.money|default('0')`).
func (c CardItem) MoneyOr() string {
	if c.Money == "" {
		return "0"
	}
	return c.Money
}

// UsedOrCreatedAt returns the display time: used_at when present, otherwise
// created_at (v11 card.used_at|default(card.created_at|default), i.e. created_at
// with an empty-string fallback).
func (c CardItem) UsedOrCreatedAt() string {
	if c.UsedAt != "" {
		return c.UsedAt
	}
	return c.CreatedAt
}

// Cards is the v11 `cards` envelope for GET /user/cards — the
// CardService::listOwn() result {items, total} plus the unchanged page/per_page
// (UserCards.php:51 `+ ['page' => $page, 'per_page' => $perPage]`). Its pager
// methods reproduce user/_pager.twig's inputs (pg_page/pg_count).
type Cards struct {
	Items   []CardItem `json:"items,omitempty"`
	Page    int        `json:"page"`
	PerPage int        `json:"per_page"`
	Total   int        `json:"total"`
}

// effectivePerPage returns the page size, falling back to DefaultPerPage
// (v11 `cards.per_page|default(20) ?: 20`).
func (c Cards) effectivePerPage() int {
	if c.PerPage <= 0 {
		return DefaultPerPage
	}
	return c.PerPage
}

// TotalPages returns ceil(Total/PerPage), the v11 _pager.twig pg_count. A
// non-positive Total yields 0 (no pager).
func (c Cards) TotalPages() int {
	if c.Total <= 0 {
		return 0
	}
	per := c.effectivePerPage()
	return (c.Total + per - 1) / per
}

// HasPages reports whether the member pager must render (more than one page),
// mirroring user/_pager.twig's `{% if pg_count > 1 %}` gate.
func (c Cards) HasPages() bool { return c.TotalPages() > 1 }

// CurrentPage returns the current page clamped to [1, TotalPages], defaulting
// to 1 when there is no pagination data (v11 `_cur = pg_page < 1 ? 1 :
// (pg_page > pg_count ? pg_count : pg_page)`).
func (c Cards) CurrentPage() int {
	total := c.TotalPages()
	if total <= 0 {
		return 1
	}
	if c.Page < 1 {
		return 1
	}
	if c.Page > total {
		return total
	}
	return c.Page
}

// PrevPage returns the previous page number, clamped to 1 (v11
// `_cur > 1 ? _cur - 1 : 1`).
func (c Cards) PrevPage() int {
	if cur := c.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to TotalPages (v11
// `_cur < pg_count ? _cur + 1 : pg_count`).
func (c Cards) NextPage() int {
	cur := c.CurrentPage()
	if total := c.TotalPages(); cur < total {
		return cur + 1
	}
	return c.TotalPages()
}

// Pages returns the page-number window around the current page, faithful to
// user/_pager.twig: `_from = max(1, cur-2)`, `_to = min(count, _from+4)`,
// then `_from = max(1, _to-4)` — a window of up to five pages clamped so it
// always stays within [1, count]. It is empty when there is nothing to page.
func (c Cards) Pages() []int {
	total := c.TotalPages()
	if total <= 0 {
		return nil
	}
	cur := c.CurrentPage()
	first := cur - 2
	if first < 1 {
		first = 1
	}
	last := first + 4
	if last > total {
		last = total
	}
	first = last - 4
	if first < 1 {
		first = 1
	}
	out := make([]int, 0, last-first+1)
	for n := first; n <= last; n++ {
		out = append(out, n)
	}
	return out
}

// Page renders GET /user/cards. The page is login-gated: the integrator's page
// guard 302-redirects guests to /user/login before this render runs, so the
// card list is the member's own redeemed cards. It has no Canonical field —
// see the package doc.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 充值卡记录 - site.name,
	// the internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`
	// Cards is the member's own redeemed-card list with pagination (v11 cards
	// envelope: items/total/page/per_page).
	Cards Cards `json:"cards,omitempty"`
}

// Render executes the default theme 充值卡记录 template into w. Write errors
// propagate so the SSR handler can map a non-nil error to the controlled error
// page instead of swallowing it.
func Render(w io.Writer, p Page) error {
	return cardsTmpl.Execute(w, p)
}
