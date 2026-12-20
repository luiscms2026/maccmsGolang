package plog

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// sampleRow returns a fully-populated income ledger row.
func sampleRow() Row {
	return Row{
		Points:   100,
		TypeText: "签到奖励",
		Remarks:  "每日签到",
		TimeUnix: time.Date(2026, 1, 2, 15, 4, 5, 0, shanghai).Unix(),
	}
}

// TestRenderNoJSFirstScreen asserts the wallet page is a standalone HTML
// document whose title, balance, records shell and record states render
// server-side without any <script> dependency, and that the v11 page_css
// stylesheet is emitted.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Points:    1200,
		List:      []Row{sampleRow()},
		Total:     1,
		PageCount: 1,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// G08: member pages must never carry a canonical link.
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的钱包 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">我的钱包</strong>`) {
		t.Errorf("compact header title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>我的钱包</h1>`) {
		t.Errorf("wallet header h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>1200</strong><em>金币</em>`) {
		t.Errorf("balance copy missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="钱包收支明细"`) {
		t.Errorf("records list aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/buy"`) {
		t.Errorf("recharge link missing (default pay_enabled=true):\n%s", got)
	}
}

// TestRenderMineCSS asserts the v11 user/plog.twig page_css block carries the
// lulu-mine.css asset URL with the page-specific version string (v=1794764700).
func TestRenderMineCSS(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	const css = "/theme/lulu/asset/css/lulu-mine.css?v=1794764700"
	if !strings.Contains(got, `<link rel="stylesheet" href="`+css+`">`) {
		t.Errorf("page_css stylesheet link missing or wrong:\n%s", got)
	}
}

// TestDocTitle locks the <title> composition rule (v11 "{_title} - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"site-name", Page{SiteName: "噜噜视频"}, "我的钱包 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{}, "我的钱包 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderEscapesContent asserts row text (type text, remarks) and the
// <title> are escaped, so a raw-HTML bypass cannot leak markup into the first
// screen.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 <b>视频</b> & "站点"`,
		List: []Row{{
			Points:   50,
			TypeText: `积分 <em>变动</em> & 奖励`,
			Remarks:  `备注 <script>alert(1)</script>`,
			TimeUnix: time.Date(2026, 1, 2, 15, 4, 5, 0, shanghai).Unix(),
		}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的钱包 - 噜噜 &lt;b&gt;视频&lt;/b&gt; &amp; &#34;站点&#34;</title>`) {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<strong>积分 &lt;em&gt;变动&lt;/em&gt; &amp; 奖励</strong>`) {
		t.Errorf("escaped type text missing from <strong>:\n%s", got)
	}
	if !strings.Contains(got, `<small>备注 &lt;script&gt;alert(1)&lt;/script&gt;</small>`) {
		t.Errorf("escaped remarks missing from <small>:\n%s", got)
	}
	if strings.Contains(got, "积分 <em>变动</em>") {
		t.Errorf("raw type text markup was not escaped:\n%s", got)
	}
}

// TestRenderEmptyState asserts the no-records placeholder renders when the
// list is empty, and no list head / record / pager leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Points: 0})

	if !strings.Contains(got, `<h2 class="vv-page-state__title">暂无收支记录</h2>`) {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, "余额变动后，可在这里查看每一笔收支。") {
		t.Errorf("empty-state hint missing:\n%s", got)
	}
	if strings.Contains(got, "wallet-page__list-head") {
		t.Errorf("empty page must not render the list head:\n%s", got)
	}
	if strings.Contains(got, "wallet-page__list") {
		t.Errorf("empty page must not render a record list:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRowIncomeExpense locks the v11 income/expense row rendering: the
// row class and the amount sign follow plog_points sign, and the zero/negative
// delta renders without a leading "+".
func TestRenderRowIncomeExpense(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		List: []Row{
			{Points: 100, TypeText: "收入"},
			{Points: -60, TypeText: "支出"},
			{Points: 0, TypeText: "零"},
		},
	})

	if n := strings.Count(got, `<li class="is-income">`); n != 1 {
		t.Errorf("income rows = %d, want 1:\n%s", n, got)
	}
	if n := strings.Count(got, `<li class="is-expense">`); n != 2 {
		t.Errorf("expense rows = %d, want 2 (negative and zero):\n%s", n, got)
	}
	// Income renders "+100" (html/template escapes "+" to "&#43;", the HTML
	// numeric reference for the plus sign — visually identical to v11's +100),
	// expense "-60", zero renders "0" with no sign.
	if !strings.Contains(got, `<span class="wallet-page__amount is-income">&#43;100</span>`) {
		t.Errorf("income amount missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<span class="wallet-page__amount is-expense">-60</span>`) {
		t.Errorf("expense amount missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<span class="wallet-page__amount is-expense">0</span>`) {
		t.Errorf("zero amount missing or wrong:\n%s", got)
	}
}

// TestRenderTime locks the v11 plog_time formatting: the display text is
// "2006-01-02 15:04" and the <time datetime> is ISO 8601, both in
// Asia/Shanghai (config/app.php default_timezone).
func TestRenderTime(t *testing.T) {
	ts := time.Date(2026, 1, 2, 15, 4, 5, 0, shanghai).Unix()
	got := render(t, Page{
		SiteName: "噜噜视频",
		List:     []Row{{Points: 10, TypeText: "变动", TimeUnix: ts}},
	})

	// html/template escapes the "+" in the ISO offset to "&#43;" (the HTML
	// numeric reference for the plus sign — visually identical to v11's +08:00).
	if !strings.Contains(got, `<time class="wallet-page__record-time" datetime="2026-01-02T15:04:05&#43;08:00">2026-01-02 15:04</time>`) {
		t.Errorf("formatted time missing or wrong:\n%s", got)
	}
}

// TestRenderTimeOmitted locks the v11 `row.plog_time|default(0)` guard: a row
// with a zero timestamp renders no <time> element at all.
func TestRenderTimeOmitted(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		List:     []Row{{Points: 10, TypeText: "无时间", TimeUnix: 0}},
	})

	if strings.Contains(got, "<time") {
		t.Errorf("row with zero plog_time must not render a <time> element:\n%s", got)
	}
}

// TestRenderTypeTextDefault locks the v11 `row.plog_type_text|default('积分变动')`
// fallback.
func TestRenderTypeTextDefault(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		List:     []Row{{Points: 10, TimeUnix: 1}},
	})

	if !strings.Contains(got, `<strong>积分变动</strong>`) {
		t.Errorf("empty plog_type_text must default to 积分变动:\n%s", got)
	}
}

// TestRenderRemarksOmitted locks the v11 row.plog_remarks default-empty guard:
// a row without remarks renders no <small> for it (the only <small> elements
// are the records count header and the per-row 金币 label).
func TestRenderRemarksOmitted(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		List:     []Row{{Points: 10, TypeText: "变动"}},
		Total:    1,
	})

	// Expected <small>: one "共 1 条" header + one "金币" amount label.
	if n := strings.Count(got, "<small>"); n != 2 {
		t.Errorf("row without remarks rendered %d <small> elements, want 2:\n%s", n, got)
	}
}

// TestRenderRechargeSwitch locks the v11 pay_enabled|default(true) guard: the
// 钱包充值 entry appears by default and when explicitly enabled, and
// disappears when disabled.
func TestRenderRechargeSwitch(t *testing.T) {
	const recharge = `href="/user/buy" class="wallet-page__recharge"`

	t.Run("default-nil-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, recharge) {
			t.Errorf("default (nil) PayEnabled must show the recharge entry:\n%s", got)
		}
	})

	t.Run("explicit-true-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", PayEnabled: PayOn()})
		if !strings.Contains(got, recharge) {
			t.Errorf("PayEnabled=true must show the recharge entry:\n%s", got)
		}
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", PayEnabled: PayOff()})
		if strings.Contains(got, recharge) {
			t.Errorf("PayEnabled=false must hide the recharge entry:\n%s", got)
		}
		if strings.Contains(got, "钱包充值") {
			t.Errorf("PayEnabled=false must not render the 钱包充值 label:\n%s", got)
		}
	})
}

// TestRenderPagerWindow asserts prev/next render server-side and the v11
// mac_paging window (half=5, limit=1) is reproduced, with the filter carried
// in every page URL.
func TestRenderPagerWindow(t *testing.T) {
	rows := make([]Row, 3)
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Filter:    "income",
		List:      rows,
		Total:     100,
		Page:      3,
		PageCount: 20,
	})

	// html/template escapes the "&" in the query string to "&amp;" in the href
	// attribute (visually identical to v11's literal &).
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="/user/plog?filter=income&amp;page=2" aria-label="上一页">上一页</a>`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="/user/plog?filter=income&amp;page=4" aria-label="下一页">下一页</a>`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/user/plog?filter=income&amp;page=PAGELINK"`) {
		t.Errorf("data-page-url template missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager wallet-page__pagination"`) {
		t.Errorf("pager extra_class missing:\n%s", got)
	}
	// Current page 3 of 20 → mac_paging half=5 window is 1..5; page 3 is the
	// current page and renders as a span, the rest as links.
	for _, n := range []int{1, 2, 4, 5} {
		if !strings.Contains(got, `href="/user/plog?filter=income&amp;page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">3</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
}

// TestRenderPagerTail locks the trailing window (current near the last page):
// mac_paging half=5 shows the right-most 6 numbers plus the leading "1" and
// ellipsis.
func TestRenderPagerTail(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		List:      []Row{{Points: 1}},
		Total:     200,
		Page:      19,
		PageCount: 20,
	})

	if !strings.Contains(got, `<span class="lulu-browse__pager-ellipsis" aria-hidden="true">…</span>`) {
		t.Errorf("leading ellipsis missing:\n%s", got)
	}
	// Page 19 is the current page (span), the rest are links.
	for _, n := range []int{15, 16, 17, 18, 20} {
		if !strings.Contains(got, `href="/user/plog?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("tail page %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">19</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
}

// TestRenderPagerClamp asserts an out-of-range page is clamped into
// [1, TotalPagesN] (browse_pager.twig _cur clamp) and a single-page list
// renders no pager.
func TestRenderPagerClamp(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		List:      []Row{{Points: 1}},
		Total:     100,
		Page:      999,
		PageCount: 20,
	})
	if !strings.Contains(got, `data-page="20"`) {
		t.Errorf("over-range page must clamp to the last page:\n%s", got)
	}

	got = render(t, Page{SiteName: "噜噜视频", List: []Row{{Points: 1}}, Total: 3, Page: 1, PageCount: 1})
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("single-page list must not render a pager:\n%s", got)
	}
}

// TestPagerNums locks the v11 mac_paging window (half=5, limit=1) directly.
func TestPagerNums(t *testing.T) {
	cases := []struct {
		name      string
		page      int
		pageCount int
		want      []int
	}{
		{"single", 1, 1, []int{1}},
		{"few", 1, 4, []int{1, 2, 3, 4}},
		{"exact", 1, 5, []int{1, 2, 3, 4, 5}},
		{"middle", 3, 20, []int{1, 2, 3, 4, 5}},
		{"mid-tail", 10, 20, []int{8, 9, 10, 11, 12}},
		{"tail", 19, 20, []int{15, 16, 17, 18, 19, 20}},
		{"last", 20, 20, []int{15, 16, 17, 18, 19, 20}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := Page{Page: c.page, PageCount: c.pageCount}
			if got := p.PagerNums(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("PagerNums() = %v, want %v", got, c.want)
			}
		})
	}
}

// TestRowAmountHelpers locks the row sign helpers (v11 `_pts > 0 ? ...`).
func TestRowAmountHelpers(t *testing.T) {
	income := Row{Points: 100}
	expense := Row{Points: -60}
	zero := Row{Points: 0}

	if income.AmountClass() != "is-income" || income.AmountSign() != "+" {
		t.Errorf("positive delta must be income with a + sign")
	}
	if expense.AmountClass() != "is-expense" || expense.AmountSign() != "" {
		t.Errorf("negative delta must be expense with no sign")
	}
	if zero.AmountClass() != "is-expense" || zero.AmountSign() != "" {
		t.Errorf("zero delta must be expense with no sign")
	}
}

// TestRowTypeTextN locks the type-text fallback.
func TestRowTypeTextN(t *testing.T) {
	if got := (Row{TypeText: "签到"}).TypeTextN(); got != "签到" {
		t.Errorf("TypeTextN() = %q, want 签到", got)
	}
	if got := (Row{}).TypeTextN(); got != "积分变动" {
		t.Errorf("TypeTextN() empty = %q, want 积分变动", got)
	}
}

// TestRowTimeHelpers locks the time formatting helpers against PHP date('c') /
// date('Y-m-d H:i') in Asia/Shanghai.
func TestRowTimeHelpers(t *testing.T) {
	ts := time.Date(2026, 1, 2, 15, 4, 5, 0, shanghai).Unix()
	r := Row{TimeUnix: ts}

	if !r.HasTime() {
		t.Errorf("HasTime() = false, want true")
	}
	if got := r.TimeISO(); got != "2026-01-02T15:04:05+08:00" {
		t.Errorf("TimeISO() = %q, want 2026-01-02T15:04:05+08:00", got)
	}
	if got := r.TimeDisplay(); got != "2026-01-02 15:04" {
		t.Errorf("TimeDisplay() = %q, want 2026-01-02 15:04", got)
	}

	zero := Row{}
	if zero.HasTime() {
		t.Errorf("HasTime() = true for zero, want false")
	}
	if zero.TimeISO() != "" || zero.TimeDisplay() != "" {
		t.Errorf("zero plog_time must produce empty time strings")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu member-center wallet, including the v11 plog list-item field
// names (plog_points/plog_type_text/plog_remarks/plog_time) one-for-one.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Lang:        "zh-Hans",
		Points:      1200,
		PayEnabled:  PayOn(),
		Filter:      "income",
		List: []Row{
			{Points: 100, TypeText: "签到", Remarks: "每日", TimeUnix: 1735830245},
		},
		Total:     10,
		Page:      2,
		PageCount: 5,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"points":1200`,
		`"pay_enabled":true`,
		`"filter":"income"`,
		`"plog_points":100`,
		`"plog_type_text":"签到"`,
		`"plog_remarks":"每日"`,
		`"plog_time":1735830245`,
		`"total":10`,
		`"page":2`,
		`"pagecount":5`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONPayDefaultOmitted locks the default: an unset pay switch is
// omitted from the wire, decodes to nil, and still resolves to "shown".
func TestPageJSONPayDefaultOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "pay_enabled") {
		t.Errorf("nil PayEnabled must be omitted, got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.PayEnabled != nil {
		t.Errorf("unmarshaled pay_enabled should be nil, got %v", back.PayEnabled)
	}
	if !back.RechargeShown() {
		t.Errorf("default (nil) PayEnabled must show the recharge entry")
	}
}
