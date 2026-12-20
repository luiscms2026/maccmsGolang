// Package plog renders the lulu (噜噜视频) theme member-center wallet page
// (我的钱包, GET /user/plog, v11 UserCenterPages::plog,
// theme/lulu/html/user/plog.twig) as a server-side, JavaScript-free first
// screen.
//
// This package is a self-contained feature slice: it owns the typed page
// model, the embedded html/template and the render entrypoint. It is not wired
// into the shared render package (render.Render drives the minimal page.Model
// against templates/*.html and its embed glob does not recurse into
// templates/lulu/*), so the internal page API must render through this package
// directly — that wiring is pending integration (待联调). It does not touch any
// public template, registry, route, menu or shared model.
//
// Faithful to v11 theme/lulu/html/user/plog.twig (driven by
// UserCenterPages::plog() → LegacyUserService::plogList()): the first screen —
// the document shell (title = `我的钱包 - _doc_site`, the lulu-mine.css
// page_css), the mine-shell compact header (back to /user/index, 我的钱包
// title, theme-toggle), the wallet balance card (current points, refresh,
// the pay_enabled-gated 钱包充值 entry), the 收支明细 records list
// (income/expense rows with signed amounts and time), the browse pager and the
// empty state, plus the fixed 弹窗广告 ad slot — is fully server-rendered and
// readable/navigable without JavaScript. The theme toggle (data-k-theme-toggle)
// and the pager-jump button are progressive enhancement and are rendered inert
// here; prev/next and numbered page links are plain <a> and work without JS.
//
// Two structural guarantees, both mirroring v11 exactly (08-member.md E + G08):
//
//  1. Member-center pages never emit <link rel="canonical">. v11
//     MemberPageController.baseEnvelope() omits page.canonical for every member
//     page (app/web/controller/MemberPageController.php:39), so this model has
//     no Canonical field and the template renders none — a canonical URL is
//     structurally impossible. Acceptance G08: GET /user/index renders with no
//     page.canonical; the same rule holds for /user/plog.
//  2. Member-center pages never enter the page cache (v11 never calls
//     PageCacheGate for them). This package performs no cache read/write;
//     render is stateless.
//
// Row shape: the model re-declares the render half of the v11 plog list-item
// (plog_points/plog_type_text/plog_remarks/plog_time from
// LegacyUserService::plogList()) one-for-one, because the SSR module and the
// server module are separate Go modules; the integrator maps the page API's
// user/plog payload straight into Page/Row. plog_id/plog_type/user_id/
// user_id_1/user_name/order_status are not consumed by the lulu template and
// are therefore not modelled.
//
// Time formatting: v11 formats plog_time (a unix timestamp) with PHP date('c')
// (ISO 8601, the <time datetime> attribute) and date('Y-m-d H:i') (the display
// text) in the site process timezone config/app.php default_timezone =
// Asia/Shanghai (UTC+8, no DST). Row.TimeISO/TimeDisplay reproduce those two
// formats deterministically with a fixed +08:00 location.
package plog

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"time"
)

//go:embed plog.html
var plogFS embed.FS

// plogTmpl parses the embedded template; ParseFS names it by its base name
// ("plog.html"), the value the internal page API must dispatch to once the
// shared renderer learns to route per theme/page.
var plogTmpl = template.Must(template.ParseFS(plogFS, "plog.html"))

// defaultAssetBase is the built-in lulu theme asset prefix: v11's asset() for
// the built-in pack resolves to /theme/{pack}/asset.
const defaultAssetBase = "/theme/lulu/asset"

// mineCSS is the v11 built-in lulu member-center stylesheet URL
// (user/plog.twig page_css block: asset('css/lulu-mine.css')?v=1794764700).
const mineCSS = defaultAssetBase + "/css/lulu-mine.css?v=1794764700"

// zh-Hans i18n defaults (v11 theme/lulu/html/widget/i18n.twig). The remaining
// labels (上一页/下一页/跳至/跳转/金币/返回上一层 etc.) are rendered as static
// zh-Hans literals directly in the template, matching the sibling lulu slices.
const (
	defaultLang      = "zh-Hans"
	defaultPageTitle = "我的钱包" // v11 plog.twig hardcoded _title
	defaultTypeText  = "积分变动" // v11 plog.twig row.plog_type_text fallback
)

// pagerHalf is the v11 mac_paging half-window (browse_pager.twig half=5).
const pagerHalf = 5

// shanghai is the site process timezone (v11 config/app.php default_timezone =
// Asia/Shanghai, UTC+8 with no DST), used to format plog_time exactly like PHP
// date('c') / date('Y-m-d H:i').
var shanghai = time.FixedZone("CST", 8*3600)

// Page is the typed model for the lulu member-center wallet first screen.
// Every field that reaches the browser is escaped contextually by
// html/template. SiteName and Description are resolved by the internal page
// API before rendering (the SSR process never talks to business storage).
type Page struct {
	// SiteName is the brand/site name used as the <title> suffix (v11
	// lulu_brand.name fallback site.name → _doc_site).
	SiteName string `json:"site_name,omitempty"`
	// Description is the SEO meta description (v11 widget/seo_meta.twig site
	// description fallback). Member pages emit no keywords/robots/canonical.
	Description string `json:"description,omitempty"`
	// Lang is the html lang attribute; empty defaults to "zh-Hans".
	Lang string `json:"lang,omitempty"`

	// Points is the member balance (v11 _u.user_points|_u.points, D18 台账).
	Points int64 `json:"points,omitempty"`
	// PayEnabled gates the 钱包充值 entry (v11 pay_enabled|default(true)). A
	// nil pointer means "not configured" and, matching the Twig default(true),
	// the entry is shown.
	PayEnabled *bool `json:"pay_enabled,omitempty"`

	// Filter is the income/expense filter (empty means 全部, v11
	// UserCenterPages::plog), used to build the pager URL; the page API
	// pre-filters List to the same filter.
	Filter string `json:"filter,omitempty"`

	// List are the plog rows (v11 plog.list / list).
	List []Row `json:"list,omitempty"`
	// Total is the total row count (v11 plog.total); <=0 falls back to
	// len(List).
	Total int `json:"total,omitempty"`
	// Page is the current page (1-based, v11 plog.page); the pager clamps it.
	Page int `json:"page,omitempty"`
	// PageCount is the last page number (v11 plog.pagecount); <1 renders 1.
	PageCount int `json:"pagecount,omitempty"`
}

// Row is one wallet ledger entry (v11 plog.list item, the render half of
// LegacyUserService::plogList()). Every field reaches the browser via
// html/template contextual escaping.
type Row struct {
	// Points is the signed delta (v11 plog_points, D18 points_log.delta):
	// positive = income, negative/zero = expense. The sign drives the row
	// class and the leading "+" in the amount, exactly like v11.
	Points int64 `json:"plog_points,omitempty"`
	// TypeText is the resolved record label (v11 plog_type_text); empty
	// defaults to "积分变动".
	TypeText string `json:"plog_type_text,omitempty"`
	// Remarks is the optional record note (v11 plog_remarks); empty omits the
	// <small> line.
	Remarks string `json:"plog_remarks,omitempty"`
	// TimeUnix is the unix timestamp (v11 plog_time); <=0 omits the <time>
	// element.
	TimeUnix int64 `json:"plog_time,omitempty"`
}

// DocTitle builds the document <title> (v11 "{_title} - {_doc_site}"). v11
// always emits the " - " separator, even when the site name is empty.
func (p Page) DocTitle() string {
	return defaultPageTitle + " - " + p.SiteName
}

// MineCSS returns the lulu-mine.css asset URL (v11 page_css block).
func (Page) MineCSS() string { return mineCSS }

// RechargeShown reports whether the 钱包充值 entry must be rendered. A nil
// PayEnabled means "not configured" and defaults to shown, matching the v11
// `pay_enabled|default(true)` guard.
func (p Page) RechargeShown() bool {
	return p.PayEnabled == nil || *p.PayEnabled
}

// PayOn returns a non-nil pointer to true (充值 entry shown).
func PayOn() *bool { b := true; return &b }

// PayOff returns a non-nil pointer to false (充值 entry hidden).
func PayOff() *bool { b := false; return &b }

// TotalN returns the total row count shown in the 共 N 条 header, falling back
// to len(List) when the caller did not provide it (v11 plog.total default
// _rows|length).
func (p Page) TotalN() int {
	if p.Total > 0 {
		return p.Total
	}
	return len(p.List)
}

// TotalPagesN returns the last page number, clamping values below 1 to 1.
func (p Page) TotalPagesN() int {
	if p.PageCount < 1 {
		return 1
	}
	return p.PageCount
}

// CurrentPage returns the page number clamped to [1, TotalPagesN]
// (browse_pager.twig _cur clamp).
func (p Page) CurrentPage() int {
	cur := p.Page
	if cur < 1 {
		cur = 1
	}
	if cur > p.TotalPagesN() {
		cur = p.TotalPagesN()
	}
	return cur
}

// PagerShown reports whether the browse pager must be rendered (v11
// browse_pager.twig only renders when total pages > 1).
func (p Page) PagerShown() bool { return p.TotalPagesN() > 1 }

// PagerUID returns the unique pager input id (v11 browse_pager.twig
// `_uid = 'lulu-pg-' ~ _cur ~ '-' ~ _total`).
func (p Page) PagerUID() string {
	return "lulu-pg-" + strconv.Itoa(p.CurrentPage()) + "-" + strconv.Itoa(p.TotalPagesN())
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

// PageHref returns the wallet page URL for the given 1-based page number.
func (p Page) PageHref(n int) string { return p.pageURL(n) }

// PageURLTemplate returns the pager URL with the v11 PAGELINK placeholder
// (/user/plog?[filter=X&]page=PAGELINK), used for the data-page-url
// progressive-enhancement hook.
func (p Page) PageURLTemplate() string {
	u := "/user/plog?"
	if p.Filter != "" {
		u += "filter=" + url.QueryEscape(p.Filter) + "&"
	}
	return u + "page=PAGELINK"
}

// pageURL builds a concrete /user/plog?[filter=X&]page=N URL (v11 _plog_pg_url
// with the PAGELINK placeholder replaced).
func (p Page) pageURL(page int) string {
	u := "/user/plog?"
	if p.Filter != "" {
		u += "filter=" + url.QueryEscape(p.Filter) + "&"
	}
	return u + "page=" + strconv.Itoa(page)
}

// AmountClass returns the row class (v11 `_pts > 0 ? 'is-income' :
// 'is-expense'`).
func (r Row) AmountClass() string {
	if r.Points > 0 {
		return "is-income"
	}
	return "is-expense"
}

// AmountSign returns the leading "+" for income rows and "" for expenses
// (v11 the plus sign only for positive deltas).
func (r Row) AmountSign() string {
	if r.Points > 0 {
		return "+"
	}
	return ""
}

// TypeTextN returns the record label, defaulting to "积分变动" (v11
// row.plog_type_text|default('积分变动')).
func (r Row) TypeTextN() string {
	if r.TypeText != "" {
		return r.TypeText
	}
	return defaultTypeText
}

// HasTime reports whether the <time> element must be rendered (v11
// `row.plog_time|default(0)` truthy guard).
func (r Row) HasTime() bool { return r.TimeUnix > 0 }

// TimeDisplay returns the record time formatted "2006-01-02 15:04" in
// Asia/Shanghai (v11 row.plog_time|date('Y-m-d H:i')); empty when HasTime is
// false.
func (r Row) TimeDisplay() string {
	if !r.HasTime() {
		return ""
	}
	return time.Unix(r.TimeUnix, 0).In(shanghai).Format("2006-01-02 15:04")
}

// TimeISO returns the <time datetime> attribute value (ISO 8601 / RFC 3339,
// v11 row.plog_time|date('c')); empty when HasTime is false.
func (r Row) TimeISO() string {
	if !r.HasTime() {
		return ""
	}
	return time.Unix(r.TimeUnix, 0).In(shanghai).Format(time.RFC3339)
}

// Render executes the lulu member-center wallet template into w. Defaults are
// applied to a local copy (language) so the embedded template can read fields
// directly without mutating the caller's Page.
func Render(w io.Writer, p Page) error {
	if p.Lang == "" {
		p.Lang = defaultLang
	}
	return plogTmpl.Execute(w, p)
}
