// Package usercash renders the default theme 会员中心「提现申请」page — the
// JavaScript-free first screen of the login-gated GET /user/cash — as an
// independent Go html/template page that reuses the D09 trade read model
// (CashService::pageData: the cash summary + the member's own withdrawal rows).
//
// This package is a self-contained feature slice: it owns the typed page model,
// the embedded html/template and the single render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/default/*), so the internal page API must render this page through
// this package directly — that wiring is pending integration (待联调). It does
// not touch any public template, registry, route, menu or shared model.
//
// Faithful to v11 (theme/default/html/user/cash.twig extending
// user/_user_layout.twig, driven by app/web/controller/UserTrade.php:106
// cash(), which reads app/common/service/trade/CashService.php:158 pageData()):
// the first screen — document shell, the resolved title (提现申请 - site.name),
// the member-center shell, the 我要提现/提现记录 tab pair, the withdrawal
// application form (bank name / bank account / payee name / amount, plus the
// server-rendered 说明 note carrying ratio / minimum / available / frozen
// points and their 元 equivalents), and the server-side list of the member's
// own withdrawal records (status label, money, 编号, points, time) with the
// member-center pager — is fully server-rendered and readable without
// JavaScript. The v11 form submit (POST /api/cash/apply) and cancel action
// (POST /api/cash/{id}/cancel) are progressive enhancement driven by JavaScript
// and are intentionally rendered inert here (the submit control is a
// type="button", never a type="submit", and the form action is empty) so the
// first screen stays readable and no withdrawal can be triggered without JS.
//
// Two structural guarantees, both mirroring v11 exactly:
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so Page has no
//     Canonical field and the template renders none — a canonical URL is
//     structurally impossible.
//  2. Member-center pages never enter the page cache. v11's MemberPageController
//     and its subclasses never call PageCacheGate (opt-in), and /user/cash is a
//     per-user private page, so this package performs no cache read/write.
//
// Escaping contract: every model field that reaches the browser is escaped
// contextually by html/template (ratio/points are integers, min_money/
// points_money/froze_money/money are pre-formatted decimal strings,
// created_at is the pre-formatted display time, the member-nav labels/URLs are
// plain strings). Unsafe URL schemes in the nav are neutralized by
// html/template (javascript: becomes #ZgotmplZ). The page model deliberately
// carries no bank account fields (bank_name/bank_no/payee_name) — the v11
// pageData()/listOwn() DTO includes them for the member API, but cash.twig
// never renders them, so this render model does not carry that financial PII
// at all (component ≠ whole site; the withdraw form fields are empty inputs).
//
// 待联调（pending wiring，未改动公共文件，需整合人串行接线）：
//  1. 页面守卫：未登录访问 /user/cash 302 到 /user/login（v11
//     MemberPageGuard::LOGIN_PATH）—— 不在本切片（页壳渲染），由整合人在 SSR
//     路由/守卫层接线（依赖 08-member 身份）。
//  2. 数据源：本页首屏数据来自 CashService::pageData()（server/service/trade/cash
//     已实现 apply/listOwn/approve/reject/cancel 等；本切片只定义渲染契约），
//     由整合人把 pageData 输出映射进本包 Page/Cash/CashItem。
//  3. render.Render 的 embed 通配不递归 templates/default/html-user-cash-twig/*.html，
//     需整合人扩展 render 的 dispatch 或让内部页面 API 直接调用本包 Render。
package usercash

import (
	"embed"
	"html/template"
	"io"
	"strconv"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

//go:embed cash.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "cash.html"))

// v11 i18n 出厂文案与固定地址（zh-Hans；theme_lang 回退值固定）。
const (
	// DefaultEmptyText is the empty-list message (v11 data-lang=ui_d627754e79).
	DefaultEmptyText = "暂无内容~~"
	// ListPageBase is the records-tab pagination base URL (v11 _pager.twig
	// pg_url = '/user/cash?tab=list&'), so every pager link is
	// /user/cash?tab=list&page=N.
	ListPageBase = "/user/cash?tab=list&"
)

// CashItem is one withdrawal row of the member's own list, mirroring the fields
// cash.twig renders from v11 CashService::format() (id/status/points/money/
// created_at). bank_name/bank_no/payee_name/audited_at are intentionally not
// carried — the page never renders them (see package doc). Every field reaches
// the browser via html/template contextual escaping.
type CashItem struct {
	// ID is the withdrawal row id (v11 item.id).
	ID int64 `json:"id"`
	// Status is the cash.status state machine value (v11 item.status):
	// 0 提现中, 1 已提现, 2 已驳回, 3 已撤销.
	Status int8 `json:"status"`
	// Points is the frozen points amount of this withdrawal (v11 item.points).
	Points int64 `json:"points"`
	// Money is the pre-formatted withdrawal amount string (v11 item.money,
	// CashService::format MoneyCents → FormatMoney two-decimal string).
	Money string `json:"money"`
	// CreatedAt is the pre-formatted display time (v11 item.created_at).
	CreatedAt string `json:"created_at"`
}

// StatusLabel returns the zh-Hans status label, mirroring v11 cash.twig's
// status branch (1 已提现 / 2 已驳回 / 3 已撤销 / else 提现中).
func (it CashItem) StatusLabel() string {
	switch it.Status {
	case 1:
		return "已提现"
	case 2:
		return "已驳回"
	case 3:
		return "已撤销"
	default:
		return "提现中"
	}
}

// StatusLangKey returns the v11 data-lang key for the status label, mirroring
// cash.twig's status branch (user_yjtixian / user_cash_rejected /
// user_cash_cancelled / user_tixianz).
func (it CashItem) StatusLangKey() string {
	switch it.Status {
	case 1:
		return "user_yjtixian"
	case 2:
		return "user_cash_rejected"
	case 3:
		return "user_cash_cancelled"
	default:
		return "user_tixianz"
	}
}

// Cash is the v11 CashService::pageData() summary the /user/cash page renders
// (ratio/min_money/points/points_money/points_froze/froze_money plus the paged
// list envelope page/pagecount). min_points/limit/total are envelope-only and
// are not rendered by cash.twig, so they are not carried here.
type Cash struct {
	// Ratio is cash_ratio: 1 元 = ratio 积分 (v11 cash.ratio, >= 1).
	Ratio int64 `json:"ratio"`
	// MinMoney is the minimum withdrawal in 元, pre-formatted (v11
	// cash.min_money, CashService::moneyOf(min_points, ratio)).
	MinMoney string `json:"min_money"`
	// Points is the member's available points (v11 cash.points).
	Points int64 `json:"points"`
	// PointsMoney is the available points in 元, pre-formatted (v11
	// cash.points_money).
	PointsMoney string `json:"points_money"`
	// PointsFroze is the member's frozen points (v11 cash.points_froze).
	PointsFroze int64 `json:"points_froze"`
	// FrozeMoney is the frozen points in 元, pre-formatted (v11 cash.froze_money).
	FrozeMoney string `json:"froze_money"`
	// List is the member's own withdrawal rows (v11 cash.list, id desc). Empty
	// renders the 暂无内容~~ placeholder.
	List []CashItem `json:"list,omitempty"`
	// Page is the current 1-based page (v11 cash.page).
	Page int `json:"page"`
	// PageCount is the total page count (v11 cash.pagecount).
	PageCount int `json:"pagecount"`
}

// TotalPages returns the total page count (v11 cash.pagecount).
func (c Cash) TotalPages() int { return c.PageCount }

// HasPager reports whether the member pager must render (more than one page),
// mirroring user/_pager.twig's `{% if pg_count > 1 %}` gate.
func (c Cash) HasPager() bool { return c.PageCount > 1 }

// CurrentPage returns the current page clamped to [1, PageCount], defaulting to
// 1 when there is no pagination data (v11 `_cur = pg_page < 1 ? 1 :
// (pg_page > pg_count ? pg_count : pg_page)`).
func (c Cash) CurrentPage() int {
	if c.PageCount <= 0 {
		return 1
	}
	if c.Page < 1 {
		return 1
	}
	if c.Page > c.PageCount {
		return c.PageCount
	}
	return c.Page
}

// PrevPage returns the previous page number, clamped to 1.
func (c Cash) PrevPage() int {
	if cur := c.CurrentPage(); cur > 1 {
		return cur - 1
	}
	return 1
}

// NextPage returns the next page number, clamped to PageCount.
func (c Cash) NextPage() int {
	if cur := c.CurrentPage(); cur < c.PageCount {
		return cur + 1
	}
	if c.PageCount <= 0 {
		return 1
	}
	return c.PageCount
}

// Pages returns the page-number window around the current page, faithful to
// user/_pager.twig: `_from = max(1, cur-2)`, `_to = min(count, _from+4)`, then
// `_from = max(1, _to-4)` — a window of up to five pages clamped to [1, count].
// It is nil when there is nothing to page.
func (c Cash) Pages() []int {
	total := c.PageCount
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

// PageURL returns the no-JS pager link for page n (v11 pg_url
// '/user/cash?tab=list&' + 'page=N').
func (c Cash) PageURL(n int) string {
	return ListPageBase + "page=" + strconv.Itoa(n)
}

// Page renders GET /user/cash. The page is login-gated: the integrator's page
// guard 302-redirects guests to /user/login before this render runs, so the
// list is the member's own withdrawals. It has no Canonical field — see the
// package doc.
type Page struct {
	// SiteName is site.name, the document <title> fallback when Title is empty.
	SiteName string `json:"site_name,omitempty"`
	// Title is the resolved document <title> (v11: 提现申请 - site.name, the
	// internal page API resolves the full title).
	Title string `json:"title,omitempty"`
	// Robots is the robots meta directive (member pages have none by default).
	Robots string `json:"robots,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Nav is the left member navigation (我的资料/消息中心/…). It reuses the
	// existing page.Item model (Title=label, URL=href).
	Nav []page.Item `json:"nav,omitempty"`

	// Tab selects the initial view (v11 `tab == 'list'`): "" renders the
	// 我要提现 application form, "list" renders the 提现记录 list.
	Tab string `json:"tab,omitempty"`

	// Cash is the v11 CashService::pageData() summary (see Cash).
	Cash Cash `json:"cash"`
}

// ShowList reports whether the 提现记录 tab is the active view (v11
// `_show_list = tab == 'list'`).
func (p Page) ShowList() bool { return p.Tab == "list" }

// Render executes the default theme 提现申请 template into w.
func Render(w io.Writer, p Page) error {
	return templates.ExecuteTemplate(w, "cash.html", p)
}
