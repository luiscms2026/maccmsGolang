package userorders

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func countSubstr(s, sub string) int { return strings.Count(s, sub) }

// fullPage returns a populated lulu orders page (two items, multi-page) for
// positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName: "噜噜视频",
		Lang:     "zh-Hans",
		Items: []OrderItem{
			{Code: "PAY202601010001", Price: 10, Points: 100, Status: 1, CreatedAt: "2026-01-01 10:00:00"},
			{Code: "PAY202601020002", Price: 20.5, Points: 205, Status: 0, CreatedAt: "2026-01-02 11:30:00"},
		},
		Total:   25,
		Page:    1,
		PerPage: 20,
	}
}

func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1>充值记录</h1>`) {
		t.Errorf("h1 充值记录 missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">充值记录</strong>`) {
		t.Errorf("compact-bar title missing:\n%s", got)
	}
	// Back link goes to /user (not /user/orders, unlike order_info).
	if !strings.Contains(got, `<a class="site-header__compact-button is-back is-previous" href="/user" aria-label="返回上一层" title="返回上一层">`) {
		t.Errorf("back link missing or wrong href (v11 orders.twig href=/user):\n%s", got)
	}
	// Both page_css stylesheet links are present.
	if !strings.Contains(got, `<link rel="stylesheet" href="`+mineCSS+`">`) {
		t.Errorf("lulu-mine.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="`+ordersCSS+`">`) {
		t.Errorf("lulu-user-orders.css link missing:\n%s", got)
	}
	// Member pages never emit a canonical link.
	if strings.Contains(got, "canonical") {
		t.Errorf("member page must not emit a canonical link:\n%s", got)
	}
}

func TestRenderPaidOrder(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: "PAY0001", Price: 10, Points: 100, Status: 1, CreatedAt: "2026-01-01 10:00:00"},
		},
		Total: 1,
	})

	for _, want := range []string{
		`<strong>单号：PAY0001</strong>`,
		`<span class="orders-page__status is-paid">已支付</span>`,
		`<small>已支付：¥10 · 金币 +100</small>`,
		`<time>2026-01-01 10:00:00</time>`,
		`<a class="orders-page__item-action" href="/user/order-info?code=PAY0001">详情</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("paid order missing %q:\n%s", want, got)
		}
	}
	// A paid order must not render the pending badge or the 支付 action. (The
	// page header legitimately contains 待支付, so assert the badge markup and
	// the price branch text specifically.)
	if strings.Contains(got, "orders-page__status is-pending") {
		t.Errorf("paid order must not render the is-pending badge:\n%s", got)
	}
	if strings.Contains(got, "<small>待支付：") {
		t.Errorf("paid order must not render the pending price branch:\n%s", got)
	}
	if strings.Contains(got, "is-pay") || strings.Contains(got, ">支付<") {
		t.Errorf("paid order must not render the 支付 action:\n%s", got)
	}
}

func TestRenderPendingOrder(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: "PAY0002", Price: 20.5, Status: 0, CreatedAt: "2026-01-02 11:30:00"},
		},
		Total: 1,
	})

	for _, want := range []string{
		`<strong>单号：PAY0002</strong>`,
		`<span class="orders-page__status is-pending">待支付</span>`,
		`<small>待支付：¥20.5</small>`,
		`<time>2026-01-02 11:30:00</time>`,
		`<a class="orders-page__item-action is-pay" href="/user/pay?order_code=PAY0002">支付</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pending order missing %q:\n%s", want, got)
		}
	}
	// A pending order must not render the paid badge or 金币 credits.
	if strings.Contains(got, "is-paid") || strings.Contains(got, "金币") {
		t.Errorf("pending order must not render the paid badge/credits:\n%s", got)
	}
	if strings.Contains(got, ">详情<") {
		t.Errorf("pending order must not render the 详情 action:\n%s", got)
	}
}

func TestRenderStatusFallbackUnpaid(t *testing.T) {
	// status=2 (已取消/预留) and unknown statuses render the classless 未支付
	// badge, the unpaid price branch and the 支付 action (v11 `else` branches).
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: "PAY0003", Price: 30, Status: 2},
		},
		Total: 1,
	})

	if !strings.Contains(got, `<span class="orders-page__status">未支付</span>`) {
		t.Errorf("status=2 must render the classless 未支付 badge:\n%s", got)
	}
	if !strings.Contains(got, `<small>待支付：¥30</small>`) {
		t.Errorf("status=2 must render the unpaid price branch:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/pay?order_code=PAY0003"`) {
		t.Errorf("status=2 must render the 支付 action:\n%s", got)
	}
	if strings.Contains(got, "is-paid") || strings.Contains(got, "is-pending") {
		t.Errorf("status=2 must not render is-paid/is-pending classes:\n%s", got)
	}
}

func TestRenderNoCodeOmitsAction(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Price: 10, Status: 1},
			{Price: 20, Status: 0},
		},
		Total: 2,
	})

	if strings.Contains(got, "orders-page__item-action") {
		t.Errorf("orders without a code must not render an action link:\n%s", got)
	}
	// The order still renders the 单号/status/price rows.
	if !strings.Contains(got, `<strong>单号：</strong>`) {
		t.Errorf("code-less order still renders the 单号 label:\n%s", got)
	}
}

func TestRenderEscapesOrderFields(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{
				Code:      `PAY<&"0001`,
				Price:     10,
				Points:    100,
				Status:    1,
				CreatedAt: `2026-01-01 <script>alert(1)</script>`,
			},
		},
		Total: 1,
	})

	// Code is escaped as text.
	if !strings.Contains(got, `<strong>单号：PAY&lt;&amp;&#34;0001</strong>`) {
		t.Errorf("code not escaped in the 单号 label:\n%s", got)
	}
	if strings.Contains(got, `<strong>单号：PAY<&"0001</strong>`) {
		t.Errorf("raw markup in code was not escaped:\n%s", got)
	}
	// created_at is escaped as text inside <time>.
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("raw markup in created_at was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<time>2026-01-01 &lt;script&gt;alert(1)&lt;/script&gt;</time>`) {
		t.Errorf("escaped created_at missing:\n%s", got)
	}
}

func TestRenderURLEncodesCode(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []OrderItem{
			{Code: "PAY 1&2/3", Price: 10, Status: 1},
			{Code: "PAY a+b", Price: 20, Status: 0},
		},
		Total: 2,
	})

	// Twig url_encode is RFC 3986: space → %20 (not '+'), '&' → %26.
	if !strings.Contains(got, `href="/user/order-info?code=PAY%201%262%2F3"`) {
		t.Errorf("paid order code not RFC 3986 encoded:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/pay?order_code=PAY%20a%2Bb"`) {
		t.Errorf("pending order code not RFC 3986 encoded:\n%s", got)
	}
	if strings.Contains(got, "code=PAY+1") || strings.Contains(got, "order_code=PAY+a") {
		t.Errorf("space must be %%20, not '+' (Twig url_encode is RFC 3986):\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Total: 0})

	if !strings.Contains(got, `<h2 class="vv-page-state__title">还没有充值记录</h2>`) {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="vv-page-state__description">创建的订单会显示在这里</p>`) {
		t.Errorf("empty-state description missing:\n%s", got)
	}
	if strings.Contains(got, "orders-page__list") {
		t.Errorf("empty page must not render the order list:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
}

func TestRenderPagerHiddenWhenSinglePage(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []OrderItem{{Code: "PAY1", Price: 10, Status: 1}},
		Total:    3,
		Page:     1,
		PerPage:  20,
	})

	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("single-page result must not render a pager:\n%s", got)
	}
}

func TestRenderPagerMultiPage(t *testing.T) {
	got := render(t, fullPage()) // total=25, per=20 → 2 pages, page=1

	if !strings.Contains(got, `class="lulu-browse__pager orders-page__pagination"`) {
		t.Errorf("pager nav missing (extra_class orders-page__pagination):\n%s", got)
	}
	for _, want := range []string{
		`data-page="1"`,
		`data-total="2"`,
		`data-page-url="/user/orders?page=PAGELINK"`,
		`data-page-sp="-"`,
		`class="lulu-browse__pager-summary-cur">1<`,
		`class="lulu-browse__pager-summary-total">2<`,
		`id="lulu-pg-1-2"`,
		`class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="/user/orders?page=2"`,
		`class="lulu-browse__pager-btn lulu-browse__pager-btn--jump" data-lulu-pager-jump>跳转<`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager missing %q:\n%s", want, got)
		}
	}
	// On the first page the prev control is a disabled button, not a link.
	if !strings.Contains(got, `<button class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled aria-label="上一页">上一页</button>`) {
		t.Errorf("first page must render a disabled prev button:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager-btn--prev\" href=") {
		t.Errorf("first page must not render a prev link:\n%s", got)
	}
}

func TestRenderPagerLastPage(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []OrderItem{{Code: "PAY1", Price: 10, Status: 1}},
		Total:    25,
		Page:     2,
		PerPage:  20,
	})

	if !strings.Contains(got, `<button class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled aria-label="下一页">下一页</button>`) {
		t.Errorf("last page must render a disabled next button:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="/user/orders?page=1"`) {
		t.Errorf("last page must render a prev link to page 1:\n%s", got)
	}
}

func TestRenderPagerMiddlePageWithEllipsis(t *testing.T) {
	// total=200, per=20 → 10 pages, page=5 → mac_paging window [3..7] with the
	// "1 …" prefix and "… 10" suffix (exercises .PageHref with an argument).
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []OrderItem{{Code: "PAY1", Price: 10, Status: 1}},
		Total:    200,
		Page:     5,
		PerPage:  20,
	})

	for _, want := range []string{
		`data-page="5"`,
		`data-total="10"`,
		`id="lulu-pg-5-10"`,
		// prefix boundary "1" link.
		`<a class="lulu-browse__pager-num" role="listitem" href="/user/orders?page=1">1</a>`,
		// active current page.
		`<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`,
		// suffix boundary "10" link.
		`<a class="lulu-browse__pager-num" role="listitem" href="/user/orders?page=10">10</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager missing %q:\n%s", want, got)
		}
	}
	// Two ellipses: one before the window, one after.
	if n := countSubstr(got, `class="lulu-browse__pager-ellipsis"`); n != 2 {
		t.Errorf("ellipsis count = %d, want 2:\n%s", n, got)
	}
}

func TestPageNumWindow(t *testing.T) {
	cases := []struct {
		name           string
		total, page, p int // total orders, page, per-page
		want           []int
	}{
		{"single page", 5, 1, 20, []int{1}},
		{"total<=5 window", 100, 1, 20, []int{1, 2, 3, 4, 5}},
		{"middle window", 200, 5, 20, []int{3, 4, 5, 6, 7}},
		{"left edge", 200, 1, 20, []int{1, 2, 3, 4, 5}},
		{"right edge quirk", 200, 6, 20, []int{5, 6, 7, 8, 9, 10}},
		{"last page", 200, 10, 20, []int{5, 6, 7, 8, 9, 10}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := Page{Total: c.total, Page: c.page, PerPage: c.p}
			if got := p.PageNum(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("PageNum() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestTotalPages(t *testing.T) {
	cases := []struct {
		total, per int
		want       int
	}{
		{0, 20, 1},  // no data → 1 (clamped)
		{1, 20, 1},  // ceil(1/20) = 1
		{20, 20, 1}, // exact page
		{21, 20, 2}, // ceil(21/20) = 2
		{25, 20, 2}, // ceil(25/20) = 2
		{25, 0, 2},  // per_page ≤ 0 → 20
		{25, -5, 2}, // negative per_page → 20
	}
	for _, c := range cases {
		if got := (Page{Total: c.total, PerPage: c.per}).TotalPages(); got != c.want {
			t.Errorf("TotalPages(total=%d, per=%d) = %d, want %d", c.total, c.per, got, c.want)
		}
	}
}

func TestPagerClamping(t *testing.T) {
	// page beyond total clamps to total; page < 1 clamps to 1.
	p := Page{Total: 25, Page: 99, PerPage: 20}
	if got := p.PagerCur(); got != 2 {
		t.Errorf("PagerCur() clamped = %d, want 2", got)
	}
	p = Page{Total: 25, Page: 0, PerPage: 20}
	if got := p.PagerCur(); got != 1 {
		t.Errorf("PagerCur() with page 0 = %d, want 1", got)
	}
}

func TestDocTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频"}).DocTitle(); got != "充值记录 - 噜噜视频" {
		t.Errorf("DocTitle fallback = %q", got)
	}
	if got := (Page{}).DocTitle(); got != "充值记录" {
		t.Errorf("DocTitle no-site = %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题"}).DocTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
}

func TestURLEncodeHelper(t *testing.T) {
	// Twig url_encode is RFC 3986 (space → %20), unlike url.QueryEscape (+).
	if got := urlencode("PAY 1&2/3"); got != "PAY%201%262%2F3" {
		t.Errorf("urlencode = %q", got)
	}
	if got := urlencode("a+b"); got != "a%2Bb" {
		t.Errorf("urlencode('a+b') = %q, want a%%2Bb", got)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"lang":"zh-Hans"`,
		`"items":[{"code":"PAY202601010001","price":10,"points":100,"status":1,"created_at":"2026-01-01 10:00:00"},{"code":"PAY202601020002","price":20.5,"points":205,"status":0,"created_at":"2026-01-02 11:30:00"}]`,
		`"total":25`,
		`"page":1`,
		`"per_page":20`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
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

func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"lang"`, `"items"`, `"total"`, `"page"`, `"per_page"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}

func TestOrderItemFlags(t *testing.T) {
	if !(OrderItem{Status: 1}).IsPaid() {
		t.Errorf("status 1 must be paid")
	}
	if (OrderItem{Status: 0}).IsPaid() {
		t.Errorf("status 0 must not be paid")
	}
	if !(OrderItem{Status: 0}).IsPending() {
		t.Errorf("status 0 must be pending")
	}
	if (OrderItem{Status: 1}).IsPending() || (OrderItem{Status: 2}).IsPending() {
		t.Errorf("status 1/2 must not be pending")
	}
}

func TestRenderNoItemsButTotalSet(t *testing.T) {
	// total > per_page but no items on the page: still no pager, no list, but
	// the empty state renders. (The page API never produces this, but the
	// renderer must stay coherent.)
	got := render(t, Page{SiteName: "噜噜视频", Total: 25, Page: 1, PerPage: 20})
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("pager must not render when there are no items:\n%s", got)
	}
	if !strings.Contains(got, "还没有充值记录") {
		t.Errorf("empty state must render:\n%s", got)
	}
}
