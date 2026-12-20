package orderinfo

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

// paidOrder returns a populated paid order for positive-path assertions.
func paidOrder() Page {
	return Page{
		SiteName: "噜噜视频",
		Order: Order{
			Code:    "PAY20261220103000123456",
			Price:   10.5,
			Points:  1050,
			PayType: "alipay",
			Status:  1,
			PaidAt:  "2026-12-20 10:30:00",
		},
	}
}

// TestRenderPaidOrderNoJSFirstScreen asserts the 已支付 first screen is a
// standalone, JS-free document with the compact bar, the deflist fields and no
// 继续支付 action (status=1).
func TestRenderPaidOrderNoJSFirstScreen(t *testing.T) {
	got := render(t, paidOrder())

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

	if !strings.Contains(got, `<title>订单详情 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}

	// Compact bar: back to /user/orders, title, theme toggle (inert hook).
	for _, want := range []string{
		`<header class="mine-shell-header" data-mine-compact-bar>`,
		`class="site-header__compact-button is-back is-previous" href="/user/orders"`,
		`<strong class="site-header__compact-title">订单详情</strong>`,
		`data-k-theme-toggle`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("compact bar %q missing:\n%s", want, got)
		}
	}

	// Page layout + header.
	for _, want := range []string{
		`class="vv-page-layout orders-page" data-size="content" data-user-order-info`,
		`<h1>订单详情</h1>`,
		`<p>查看这一笔充值订单</p>`,
		`class="orders-page__wallet-link"`,
		`href="/user/orders"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("orders header %q missing:\n%s", want, got)
		}
	}

	// Deflist fields.
	for _, want := range []string{
		`<dt>订单编号</dt>`,
		`<dd>PAY20261220103000123456</dd>`,
		`<dt>订单金额</dt>`,
		`<dd>¥10.5</dd>`,
		`<dt>金币</dt>`,
		`<dd>1050</dd>`,
		`<dt>状态</dt>`,
		`<dd>已支付</dd>`,
		`<dt>支付方式</dt>`,
		`<dd>alipay</dd>`,
		`<dt>支付时间</dt>`,
		`<dd>2026-12-20 10:30:00</dd>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("deflist field %q missing:\n%s", want, got)
		}
	}

	// A paid order must not offer 继续支付.
	if strings.Contains(got, "继续支付") {
		t.Errorf("paid order must not render 继续支付:\n%s", got)
	}

	// The two v11 page_css stylesheets.
	for _, want := range []string{
		`href="/theme/lulu/asset/css/lulu-mine.css?v=1794762903"`,
		`href="/theme/lulu/asset/css/lulu-user-orders.css?v=1794744000"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page_css %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPendingOrderContinuePay asserts a status=0 order renders 待支付,
// "-" fallbacks for pay_type/paid_at, and the 继续支付 link with the code
// URL-encoded (v11 `_code|url_encode`).
func TestRenderPendingOrderContinuePay(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order: Order{
			Code:    "PAY20261220110000999999",
			Price:   10,
			Points:  1000,
			PayType: "",
			Status:  0,
			PaidAt:  "",
		},
	})

	for _, want := range []string{
		`<dd>待支付</dd>`,
		`<dt>支付方式</dt>`,
		`<dd>-</dd>`,
		`<dt>支付时间</dt>`,
		`<dd>¥10</dd>`,
		`<dd>1000</dd>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pending field %q missing:\n%s", want, got)
		}
	}

	if !strings.Contains(got, `<div class="orders-page__detail-actions">`) {
		t.Errorf("pending order must render the detail-actions block:\n%s", got)
	}
	if !strings.Contains(got, `<a class="orders-page__primary" href="/user/pay?order_code=PAY20261220110000999999">继续支付</a>`) {
		t.Errorf("继续支付 link missing or malformed:\n%s", got)
	}
}

// TestRenderCanceledOrderStatusLabel asserts status=2 (已取消/预留) renders the
// v11 else-branch 未支付 and still offers 继续支付 (v11 `_st != 1`).
func TestRenderCanceledOrderStatusLabel(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{Code: "PAY20261220120000000000", Status: 2, Price: 1},
	})

	if !strings.Contains(got, `<dd>未支付</dd>`) {
		t.Errorf("canceled order must render 未支付:\n%s", got)
	}
	if !strings.Contains(got, "继续支付") {
		t.Errorf("canceled order must render 继续支付:\n%s", got)
	}
}

// TestRenderEmptyState asserts a zero-value page renders the v11 fallback
// labels without panicking or leaking markup.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<title>订单详情</title>`) {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	for _, want := range []string{
		`<dd>-</dd>`,   // code fallback
		`<dd>¥0</dd>`,  // price default 0
		`<dd>0</dd>`,   // points default 0
		`<dd>待支付</dd>`, // status default 0
		`<dd>-</dd>`,   // pay_type fallback
		`<dd>-</dd>`,   // paid_at fallback
	} {
		if !strings.Contains(got, want) {
			t.Errorf("empty state fallback %q missing:\n%s", want, got)
		}
	}
	// status=0 → 继续支付 to an empty code (v11 `_code|url_encode` of "").
	if !strings.Contains(got, `href="/user/pay?order_code="`) {
		t.Errorf("empty code continue-pay link missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("empty member page emitted a canonical reference:\n%s", got)
	}
}

// TestEscapingOrderContent asserts order-controlled strings are contextually
// escaped in text content and that the code is URL-encoded in the 继续支付 link
// (so special characters cannot break out of the href).
func TestEscapingOrderContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 <b>视频</b> & "伙伴"`,
		Order: Order{
			Code:    `PAY<&"'>x`,
			Price:   9.9,
			Points:  99,
			PayType: `<i>alipay</i>`,
			Status:  0,
			PaidAt:  `2026-12-20 <script>`,
		},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("order content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") || strings.Contains(got, "<i>alipay</i>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `¥9.9`) {
		t.Errorf("price not rendered:\n%s", got)
	}
	if !strings.Contains(got, `&lt;i&gt;alipay&lt;/i&gt;`) {
		t.Errorf("pay_type not escaped:\n%s", got)
	}
	if !strings.Contains(got, `2026-12-20 &lt;script&gt;`) {
		t.Errorf("paid_at not escaped:\n%s", got)
	}
	// The code is URL-encoded in the continue-pay link (no raw & or <).
	if strings.Contains(got, `order_code=PAY<`) {
		t.Errorf("code emitted raw in href:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/pay?order_code=PAY%3C%26%22%27%3Ex"`) {
		t.Errorf("code not URL-encoded in href:\n%s", got)
	}
	// The title suffix is escaped.
	if !strings.Contains(got, `订单详情 - 噜噜 &lt;b&gt;视频&lt;/b&gt; &amp; &#34;伙伴&#34;`) {
		t.Errorf("escaped title missing:\n%s", got)
	}
}

// TestPayURLEncoding locks the RFC 3986 url_encode behaviour for the 继续支付
// link (space → %20, & → %26, < → %3C), matching Twig's url_encode.
func TestPayURLEncoding(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"PAY20261220103000123456", "PAY20261220103000123456"},
		{"a b", "a%20b"},
		{"a&b", "a%26b"},
		{"a<b>", "a%3Cb%3E"},
		{"", ""},
	}
	for _, tc := range cases {
		got := string((Order{Code: tc.code}).PayURL())
		want := "/user/pay?order_code=" + tc.want
		if got != want {
			t.Errorf("PayURL(%q) = %q, want %q", tc.code, got, want)
		}
	}
}

// TestStatusLabelLocks the v11 three-way status resolution.
func TestStatusLabel(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{0, "待支付"},
		{1, "已支付"},
		{2, "未支付"},
		{9, "未支付"},
	}
	for _, tc := range cases {
		if got := (Order{Status: tc.status}).StatusLabel(); got != tc.want {
			t.Errorf("StatusLabel(%d) = %q, want %q", tc.status, got, tc.want)
		}
	}
}

// TestDocTitleFallback locks the document-title composition: an explicit Title
// wins, otherwise "订单详情 - {SiteName}", then "订单详情".
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"default", (Page{SiteName: "噜噜视频"}).DocTitle(), "订单详情 - 噜噜视频"},
		{"explicit", (Page{SiteName: "噜噜视频", Title: "显式标题"}).DocTitle(), "显式标题"},
		{"no-site", (Page{}).DocTitle(), "订单详情"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s: DocTitle = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

// TestNoCanonicalAcrossOrders asserts every render is structurally unable to
// emit a canonical link (08-member.md E + G08).
func TestNoCanonicalAcrossOrders(t *testing.T) {
	renders := map[string]string{
		"paid":    render(t, paidOrder()),
		"empty":   render(t, Page{}),
		"escaped": render(t, Page{SiteName: "x", Order: Order{Code: "a", Status: 0}}),
	}
	for name, got := range renders {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s order page emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// exact field names, declaration order and omitempty behaviour.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "噜噜视频",
		Lang:     "zh-Hans",
		Order: Order{
			Code:    "PAY20261220103000123456",
			Price:   10.5,
			Points:  1050,
			PayType: "alipay",
			Status:  1,
			PaidAt:  "2026-12-20 10:30:00",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","lang":"zh-Hans","order":{"code":"PAY20261220103000123456","price":10.5,"points":1050,"pay_type":"alipay","status":1,"paid_at":"2026-12-20 10:30:00"}}`
	if string(b) != want {
		t.Errorf("Page marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestOrderJSONContract locks the order wire shape, including the empty-status
// and points-omitted zero behaviour.
func TestOrderJSONContract(t *testing.T) {
	o := Order{Status: 0}
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if want := `{"status":0}`; string(b) != want {
		t.Errorf("Order marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}
