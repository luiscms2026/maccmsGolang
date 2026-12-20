package usercash

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

// fullPage builds a representative /user/cash page with an available+ frozen
// balance and three withdrawal rows covering every status branch.
func fullPage() Page {
	return Page{
		SiteName: "默认站",
		Title:    "提现申请 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Tab:      "",
		Cash: Cash{
			Ratio:       10,
			MinMoney:    "1",
			Points:      1000,
			PointsMoney: "100",
			PointsFroze: 500,
			FrozeMoney:  "50",
			List: []CashItem{
				{ID: 3, Status: 1, Points: 300, Money: "30.00", CreatedAt: "2026-12-18 10:00:00"},
				{ID: 2, Status: 0, Points: 200, Money: "20.00", CreatedAt: "2026-12-17 09:30:00"},
				{ID: 1, Status: 2, Points: 100, Money: "10.00", CreatedAt: "2026-12-16 08:00:00"},
			},
			Page:      1,
			PageCount: 1,
		},
	}
}

// TestRenderNoJSFirstScreen locks the document shell: a standalone HTML document
// whose title/withdrawal list render server-side, with no <script> dependency
// and no canonical link (member-center pages are structurally uncacheable and
// never emit page.canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>提现申请 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="user-cash-body">`) {
		t.Errorf("user-cash-body body class missing:\n%s", got)
	}
	if !strings.Contains(got, `id="mac-user-cash-root"`) {
		t.Errorf("mac-user-cash-root container id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-cash-ratio="10"`) {
		t.Errorf("data-cash-ratio attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back-to-member-center link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderApplyTabDefault locks the default tab: 我要提现 is active, the form
// is visible (no noshow-content) and the 提现记录 list is hidden.
func TestRenderApplyTabDefault(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 1, PageCount: 1}})

	if !strings.Contains(got, `<div class="label-item active" data-step="1" role="button" tabindex="0">`) {
		t.Errorf("我要提现 tab must be active by default:\n%s", got)
	}
	if !strings.Contains(got, `<div class="label-item" data-step="2" role="button" tabindex="0">`) {
		t.Errorf("提现记录 tab must be inactive by default:\n%s", got)
	}
	if !strings.Contains(got, `<div class="co-right co-hi label-one">`) {
		t.Errorf("apply form must be visible (no noshow-content) by default:\n%s", got)
	}
	if !strings.Contains(got, `class="co-right co-hi co-bottom co-bottom-bg label-two noshow-content"`) {
		t.Errorf("records list must be hidden by default:\n%s", got)
	}
}

// TestRenderListTab locks the records tab (tab=list): 提现记录 is active, the
// list is visible and the form is hidden.
func TestRenderListTab(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Tab: "list", Cash: Cash{Ratio: 10, Page: 1, PageCount: 1}})

	if !strings.Contains(got, `<div class="label-item" data-step="1" role="button" tabindex="0">`) {
		t.Errorf("我要提现 tab must be inactive in list view:\n%s", got)
	}
	if !strings.Contains(got, `<div class="label-item active" data-step="2" role="button" tabindex="0">`) {
		t.Errorf("提现记录 tab must be active in list view:\n%s", got)
	}
	if !strings.Contains(got, `<div class="co-right co-hi label-one noshow-content">`) {
		t.Errorf("apply form must be hidden in list view:\n%s", got)
	}
	if !strings.Contains(got, `class="co-right co-hi co-bottom co-bottom-bg label-two"`) {
		t.Errorf("records list must be visible in list view:\n%s", got)
	}
}

// TestRenderFormFields locks the withdrawal application form: the four empty
// inputs with their v11 name/class/placeholder/data-placeholder attributes and
// the inert submit button (type="button", never type="submit").
func TestRenderFormFields(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 1, PageCount: 1}})

	if !strings.Contains(got, `<form id="fm" name="fm" method="post" action="">`) {
		t.Errorf("withdrawal form missing:\n%s", got)
	}
	for _, want := range []string{
		`<input type="text" name="cash_bank_name" class="member-input" placeholder="开户行名称或支付宝微信" data-placeholder="user_place_yhmc" value="">`,
		`<input type="text" name="cash_bank_no" class="member-input" placeholder="银行卡号或支付宝微信号" data-placeholder="user_place_yhzh" value="">`,
		`<input type="text" name="cash_payee_name" class="member-input" placeholder="收款人姓名与上方账户对应" data-placeholder="user_place_skxm" value="">`,
		`<input type="text" name="cash_money" class="member-input" placeholder="提现金额" data-placeholder="user_txje" value="">`,
		`<input type="button" id="btn_submit" class="search-button" data-value="user_tjsq" value="提交申请">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form field missing:\n  want: %s\n%s", want, got)
		}
	}
	for _, want := range []string{
		`data-lang="user_yhmc"`,
		`data-lang="user_yhzh"`,
		`data-lang="user_skxm"`,
		`data-lang="user_txje"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form label data-lang missing:\n  want: %s\n%s", want, got)
		}
	}
	if strings.Contains(got, `type="submit"`) {
		t.Errorf("withdraw must not submit without JS (no type=submit):\n%s", got)
	}
}

// TestRenderNoteText locks the server-rendered 说明 note: ratio, minimum, the
// available/frozen points and their 元 equivalents, all in v11 order.
func TestRenderNoteText(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Cash: Cash{
		Ratio:       10,
		MinMoney:    "1",
		Points:      1000,
		PointsMoney: "100",
		PointsFroze: 500,
		FrozeMoney:  "50",
		Page:        1,
		PageCount:   1,
	}})

	if !strings.Contains(got, `data-cash-note`) {
		t.Errorf("cash note marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-cash-froze>500</span>`) {
		t.Errorf("frozen points marker missing:\n%s", got)
	}
	for _, want := range []string{
		`data-lang="user_sm1">说明：1元等于</span>`,
		`data-lang="user_sm2">金币，最低提现金额：</span>`,
		`data-lang="user_sm3">元，剩余</span>`,
		`data-lang="user_sm5">元；冻结</span>`,
		`data-lang="user_sm6">元；</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("note fragment missing:\n  want: %s\n%s", want, got)
		}
	}
	// The values appear in order: ratio, min_money, points, points_money, froze, froze_money.
	if !strings.Contains(got, "说明：1元等于</span>\n                  10\n                  <span") {
		t.Errorf("ratio value missing from note:\n%s", got)
	}
	if !strings.Contains(got, "1000") || !strings.Contains(got, "100") || !strings.Contains(got, "500") || !strings.Contains(got, "50") {
		t.Errorf("note numeric values missing:\n%s", got)
	}
}

// TestRenderListStatuses locks the four status labels (提现中/已提现/已驳回/
// 已撤销) and their data-lang keys, plus 编号/金币/时间 rows.
func TestRenderListStatuses(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`data-lang="user_yjtixian">已提现</span>`,
		`data-lang="user_tixianz">提现中</span>`,
		`data-lang="user_cash_rejected">已驳回</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("status label missing:\n  want: %s\n%s", want, got)
		}
	}
	for _, want := range []string{
		`data-cash-id="3" data-cash-status="1"`,
		`data-cash-id="2" data-cash-status="0"`,
		`data-cash-id="1" data-cash-status="2"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("row identity attributes missing:\n  want: %s\n%s", want, got)
		}
	}
	for _, want := range []string{
		`：¥30.00`,
		`：¥20.00`,
		`：¥10.00`,
		`data-lang="string_vod_num">编号：</span>3`,
		`data-lang="string_jf">金币</span>：300`,
		`data-lang="string_vod_time">时间：</span>2026-12-18 10:00:00`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list row fragment missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderCancelledStatus locks the fourth status branch (已撤销), which is
// not present in fullPage().
func TestRenderCancelledStatus(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Cash: Cash{
			Ratio:     10,
			Page:      1,
			PageCount: 1,
			List:      []CashItem{{ID: 9, Status: 3, Points: 90, Money: "9.00", CreatedAt: "2026-12-15 07:00:00"}},
		},
	})

	if !strings.Contains(got, `data-lang="user_cash_cancelled">已撤销</span>`) {
		t.Errorf("cancelled status label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-cash-status="3"`) {
		t.Errorf("cancelled status data attribute missing:\n%s", got)
	}
}

// TestRenderEmptyList locks the empty-list placeholder (暂无内容~~) rendered
// server-side when the member has no withdrawals.
func TestRenderEmptyList(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 1, PageCount: 1}})

	if !strings.Contains(got, `data-lang="ui_d627754e79">暂无内容~~</p>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="no-data-wrap"`) {
		t.Errorf("no-data-wrap class missing:\n%s", got)
	}
	if strings.Contains(got, `class="order__item"`) {
		t.Errorf("empty list must not render withdrawal rows:\n%s", got)
	}
}

// TestRenderPager locks the member-center pager: 首页/上一页/页码/下一页/尾页
// with the v11 /user/cash?tab=list&page=N hrefs, the current page active, the
// cur/count readout, and omission for a single page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Cash:     Cash{Ratio: 10, Page: 3, PageCount: 5},
	})

	if !strings.Contains(got, `<a href="/user/cash?tab=list&amp;page=1" data-lang="string_home">首页</a>`) {
		t.Errorf("home link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/cash?tab=list&amp;page=2" data-lang="string_syy" data-pager-prev>上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/cash?tab=list&amp;page=4" data-lang="string_xyy" data-pager-next>下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/cash?tab=list&amp;page=5" data-lang="string_last_page">尾页</a>`) {
		t.Errorf("last link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden-xs active"><a href="/user/cash?tab=list&amp;page=3">3</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, `<span class="num btns-disad">3/5</span>`) {
		t.Errorf("cur/count readout missing:\n%s", got)
	}
	if !strings.Contains(got, `data-member-pager data-page="3" data-pagecount="5"`) {
		t.Errorf("pager data attributes missing:\n%s", got)
	}

	// A single-page list renders no pager navigation at all.
	single := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 1, PageCount: 1}})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "num btns-disad"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderPagerDisabledEdges asserts first/prev are marked disabled on page 1
// and next/last on the final page, faithful to user/_pager.twig.
func TestRenderPagerDisabledEdges(t *testing.T) {
	first := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 1, PageCount: 5}})
	if !strings.Contains(first, `<a href="/user/cash?tab=list&amp;page=1" class="btns-disad" data-lang="string_home">首页</a>`) {
		t.Errorf("first-page home link must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/user/cash?tab=list&amp;page=1" class="btns-disad" data-lang="string_syy" data-pager-prev>上一页</a>`) {
		t.Errorf("first-page prev link must be disabled:\n%s", first)
	}

	last := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 5, PageCount: 5}})
	if !strings.Contains(last, `<a href="/user/cash?tab=list&amp;page=5" class="btns-disad" data-lang="string_xyy" data-pager-next>下一页</a>`) {
		t.Errorf("last-page next link must be disabled:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/user/cash?tab=list&amp;page=5" class="btns-disad" data-lang="string_last_page">尾页</a>`) {
		t.Errorf("last-page last link must be disabled:\n%s", last)
	}
}

// TestRenderEscapes locks contextual escaping: title, nav labels/URLs, money,
// created_at and the note values are escaped once (no raw markup), and unsafe
// URL schemes in the nav are neutralized (javascript: → #ZgotmplZ).
func TestRenderEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <提现> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Cash: Cash{
			Ratio:       10,
			MinMoney:    `<1`,
			Points:      1000,
			PointsMoney: `<100`,
			PointsFroze: 500,
			FrozeMoney:  `<50`,
			List: []CashItem{{
				ID:        1,
				Status:    0,
				Points:    300,
				Money:     `<script>alert("xss")</script>`,
				CreatedAt: `2026-12-18 <b>10:00</b>`,
			}},
			Page:      1,
			PageCount: 1,
		},
	})

	const escapedTitle = "合成 &lt;提现&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("withdrawal money markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "：¥&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;") {
		t.Errorf("escaped money missing:\n%s", got)
	}
	if strings.Contains(got, `<b>10:00</b>`) {
		t.Errorf("created_at markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "最低提现金额：</span>\n                  &lt;1") == false {
		t.Errorf("escaped min_money missing:\n%s", got)
	}
	if !strings.Contains(got, "&lt;1") || !strings.Contains(got, "&lt;100") || !strings.Contains(got, "&lt;50") {
		t.Errorf("note values were not escaped:\n%s", got)
	}
}

// TestCashItemStatusLabels locks the status label/lang-key mapping for every
// status value, mirroring v11 cash.twig's status branch.
func TestCashItemStatusLabels(t *testing.T) {
	cases := []struct {
		status int8
		label  string
		key    string
	}{
		{0, "提现中", "user_tixianz"},
		{1, "已提现", "user_yjtixian"},
		{2, "已驳回", "user_cash_rejected"},
		{3, "已撤销", "user_cash_cancelled"},
		{9, "提现中", "user_tixianz"}, // unknown falls back to pending
	}
	for _, c := range cases {
		it := CashItem{Status: c.status}
		if got := it.StatusLabel(); got != c.label {
			t.Errorf("StatusLabel(%d) = %q, want %q", c.status, got, c.label)
		}
		if got := it.StatusLangKey(); got != c.key {
			t.Errorf("StatusLangKey(%d) = %q, want %q", c.status, got, c.key)
		}
	}
}

// TestPagerWindow locks the user/_pager.twig window (cur±2, clamped to five
// pages) around a middle page of a long list.
func TestPagerWindow(t *testing.T) {
	c := Cash{Page: 5, PageCount: 10}
	if c.TotalPages() != 10 {
		t.Errorf("TotalPages = %d, want 10", c.TotalPages())
	}
	if got := c.Pages(); !reflect.DeepEqual(got, []int{3, 4, 5, 6, 7}) {
		t.Errorf("Pages = %v, want [3 4 5 6 7]", got)
	}

	start := Cash{Page: 2, PageCount: 10}
	if got := start.Pages(); !reflect.DeepEqual(got, []int{1, 2, 3, 4, 5}) {
		t.Errorf("start-clamped Pages = %v, want [1 2 3 4 5]", got)
	}
	end := Cash{Page: 9, PageCount: 10}
	if got := end.Pages(); !reflect.DeepEqual(got, []int{6, 7, 8, 9, 10}) {
		t.Errorf("end-clamped Pages = %v, want [6 7 8 9 10]", got)
	}
}

// TestPagerZeroValue asserts the zero-value Cash reports no pagination and
// clamps the current page to 1, so a page with no pagination data never
// renders a pager.
func TestPagerZeroValue(t *testing.T) {
	var c Cash
	if c.HasPager() {
		t.Errorf("zero-value Cash must not report pages")
	}
	if c.TotalPages() != 0 {
		t.Errorf("TotalPages = %d, want 0", c.TotalPages())
	}
	if c.CurrentPage() != 1 {
		t.Errorf("CurrentPage = %d, want 1", c.CurrentPage())
	}
	if c.Pages() != nil {
		t.Errorf("Pages = %v, want nil", c.Pages())
	}
	if got := c.PageURL(2); got != "/user/cash?tab=list&page=2" {
		t.Errorf("PageURL(2) = %q", got)
	}
}

// TestPageURLComposition locks the no-JS pager URL: every link is
// "/user/cash?tab=list&page=N", mirroring v11 pg_url = '/user/cash?tab=list&'.
func TestPageURLComposition(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Cash: Cash{Ratio: 10, Page: 2, PageCount: 5}})
	for _, n := range []int{1, 2, 3, 5} {
		want := `href="/user/cash?tab=list&amp;page=` + strconv.Itoa(n) + `"`
		if !strings.Contains(got, want) {
			t.Errorf("page %d link missing:\n  want: %s\n%s", n, want, got)
		}
	}
}

// TestShowList locks the tab→view mapping (only the literal "list" selects the
// records tab).
func TestShowList(t *testing.T) {
	if (Page{Tab: ""}).ShowList() {
		t.Errorf("empty tab must render the apply view")
	}
	if !(Page{Tab: "list"}).ShowList() {
		t.Errorf("tab=list must render the records view")
	}
	if (Page{Tab: "LIST"}).ShowList() {
		t.Errorf("tab matching must be case-sensitive (v11 === 'list')")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for GET /user/cash, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := fullPage()
	p.Lang = "zh-Hans"
	p.Tab = "list"

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"提现申请 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"tab":"list","cash":{"ratio":10,"min_money":"1","points":1000,"points_money":"100","points_froze":500,"froze_money":"50","list":[{"id":3,"status":1,"points":300,"money":"30.00","created_at":"2026-12-18 10:00:00"},{"id":2,"status":0,"points":200,"money":"20.00","created_at":"2026-12-17 09:30:00"},{"id":1,"status":2,"points":100,"money":"10.00","created_at":"2026-12-16 08:00:00"}],"page":1,"pagecount":1}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestCashItemMirrorsRenderedShape locks the CashItem field set to the fields
// cash.twig renders (id/status/points/money/created_at) and confirms the model
// carries no bank PII (bank_name/bank_no/payee_name).
func TestCashItemMirrorsRenderedShape(t *testing.T) {
	it := CashItem{ID: 7, Status: 1, Points: 300, Money: "30.00", CreatedAt: "2026-12-18 10:00:00"}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"status":1,"points":300,"money":"30.00","created_at":"2026-12-18 10:00:00"}`
	if string(b) != want {
		t.Errorf("CashItem marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
	for _, pii := range []string{"bank_name", "bank_no", "payee_name", "audited_at"} {
		if strings.Contains(string(b), pii) {
			t.Errorf("CashItem must not carry %s (not rendered by cash.twig): %s", pii, b)
		}
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("cash.html") == nil {
		t.Errorf("Lookup(%q) is nil", "cash.html")
	}
	if templates.Name() != "cash.html" {
		t.Errorf("template base name = %q, want %q", templates.Name(), "cash.html")
	}
}
