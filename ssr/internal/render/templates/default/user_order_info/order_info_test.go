package orderinfo

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p OrderInfoPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

// samplePaid returns a well-formed paid order for the positive cases.
func samplePaid() Order {
	return Order{
		Code:      "PAY20251220123456999999",
		Price:     "10",
		Points:    1000,
		Status:    1,
		PayType:   "alipay",
		CreatedAt: "2025-12-20",
		PayTime:   "2025-12-20",
	}
}

// TestRenderOrderInfoNoJSFirstScreen locks the default theme order detail first
// screen: a standalone document whose title, member shell and the c-deflist
// detail sheet are server-rendered, with the v11 data-lang keys, the paid
// status branch, no canonical and no <script>.
func TestRenderOrderInfoNoJSFirstScreen(t *testing.T) {
	got := render(t, OrderInfoPage{
		SiteName: "默认站",
		Title:    "订单详情 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Order:    samplePaid(),
	})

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
	if !strings.Contains(got, `<title>订单详情 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="user-order-info-page-wrap">`) {
		t.Errorf("body class missing:\n%s", got)
	}
	// Mobile m-nav back header + title.
	if !strings.Contains(got, `href="/user/orders" class="btn-left"`) {
		t.Errorf("back link to /user/orders missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="ui_8054f719f7" class="mac-plog-page-title">订单详情</h2>`) {
		t.Errorf("page title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="order_detail" class="c-deflist">`) {
		t.Errorf("order_detail deflist missing:\n%s", got)
	}
	// Detail rows with the v11 data-lang keys.
	if !strings.Contains(got, `<span data-lang="string_pay_ddbh" class="c-deflist__lbl">订单编号</span>`) ||
		!strings.Contains(got, "PAY20251220123456999999") {
		t.Errorf("订单编号 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_pay_ddje" class="c-deflist__lbl">订单金额</span>`) {
		t.Errorf("订单金额 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_c16655df81">元</span>`) {
		t.Errorf("元 unit span missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_jf" class="c-deflist__lbl">金币</span>`) {
		t.Errorf("金币 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_pay_zffs" class="c-deflist__lbl">支付方式</span>`) {
		t.Errorf("支付方式 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_2240cc452c" class="c-deflist__lbl">下单时间</span>`) {
		t.Errorf("下单时间 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_05c5dc0485" class="c-deflist__lbl">支付时间</span>`) {
		t.Errorf("支付时间 row missing:\n%s", got)
	}
	// Paid order renders 已支付 with the paid data-lang key.
	if !strings.Contains(got, `<span data-lang="ui_8d02a56220">已支付</span>`) {
		t.Errorf("paid status branch missing:\n%s", got)
	}
	if strings.Contains(got, "未支付") {
		t.Errorf("paid order must not render 未支付:\n%s", got)
	}
	// Paid order must not render the 去充值中心 CTA.
	if strings.Contains(got, "去充值中心") || strings.Contains(got, "order-pay-action") {
		t.Errorf("paid order must not render the pay CTA:\n%s", got)
	}
	// Left nav + logout.
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderOrderInfoUnpaidStatus locks the unpaid branch: 未支付 with the
// unpaid data-lang key, and the 去充值中心 CTA pointing at /user/buy.
func TestRenderOrderInfoUnpaidStatus(t *testing.T) {
	got := render(t, OrderInfoPage{
		SiteName: "默认站",
		Order: Order{
			Code:   "PAY20251220123456999998",
			Price:  "10.5",
			Points: 1050,
			Status: 0,
		},
	})

	if !strings.Contains(got, `<span data-lang="ui_608afd772b">未支付</span>`) {
		t.Errorf("unpaid status branch missing:\n%s", got)
	}
	if strings.Contains(got, "已支付") {
		t.Errorf("unpaid order must not render 已支付:\n%s", got)
	}
	if !strings.Contains(got, `<div class="order-pay-action" style="margin-top:1rem;text-align:center;">`) {
		t.Errorf("pay action wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<a data-lang="ui_b0f9e82787" class="btn-brand btn-sub" href="/user/buy">去充值中心</a>`) {
		t.Errorf("去充值中心 CTA missing:\n%s", got)
	}
	if !strings.Contains(got, "10.5") {
		t.Errorf("normalized decimal price missing:\n%s", got)
	}
}

// TestRenderOrderInfoEmptyState is the negative case: a zero-value order
// renders the v11 placeholders (code '-', price 0 元, points 0, 未支付,
// pay_type '-', 支付时间 '-', 下单时间 empty) and the pay CTA (unpaid), still
// without JavaScript.
func TestRenderOrderInfoEmptyState(t *testing.T) {
	got := render(t, OrderInfoPage{SiteName: "默认站"})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	// code '-' placeholder.
	if !strings.Contains(got, `<span class="c-deflist__val">-</span>`) {
		t.Errorf("empty code must render '-':\n%s", got)
	}
	// price 0 元.
	if !strings.Contains(got, `<span class="c-deflist__val">0 <span data-lang="ui_c16655df81">元</span></span>`) {
		t.Errorf("empty price must render '0 元':\n%s", got)
	}
	// points 0.
	if !strings.Contains(got, `<span class="c-deflist__val">0</span>`) {
		t.Errorf("empty points must render 0:\n%s", got)
	}
	// 未支付.
	if !strings.Contains(got, `<span data-lang="ui_608afd772b">未支付</span>`) {
		t.Errorf("empty status must render 未支付:\n%s", got)
	}
	// code/pay_type/pay_time each render the '-' placeholder.
	if strings.Count(got, `<span class="c-deflist__val">-</span>`) != 3 {
		t.Errorf("empty code/pay_type/pay_time must each render '-' (got %d):\n%s",
			strings.Count(got, `<span class="c-deflist__val">-</span>`), got)
	}
	// The unpaid empty order still renders the pay CTA (status 0 != 1).
	if !strings.Contains(got, `href="/user/buy">去充值中心</a>`) {
		t.Errorf("empty unpaid order must render the pay CTA:\n%s", got)
	}
}

// TestRenderOrderInfoEscapesContent is the negative case: hostile input in the
// title, site name, order fields and nav items must be escaped or neutralized,
// never emitted as live markup or a script.
func TestRenderOrderInfoEscapesContent(t *testing.T) {
	got := render(t, OrderInfoPage{
		SiteName: `站<script>alert(1)</script>`,
		Title:    `订单 <详情> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Order: Order{
			Code:      `<script>alert(2)</script>`,
			Price:     `10"><script>alert(3)</script>`,
			PayType:   `支付宝<script>alert(4)</script>`,
			CreatedAt: `2025<img src=x onerror=alert(5)>`,
			PayTime:   `2025"><script>alert(6)</script>`,
			Status:    0,
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile img markup was not escaped:\n%s", got)
	}
	const title = "订单 &lt;详情&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+title+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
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
	if !strings.Contains(got, "&lt;script&gt;alert(2)&lt;/script&gt;") {
		t.Errorf("order code script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "支付宝&lt;script&gt;alert(4)&lt;/script&gt;") {
		t.Errorf("pay_type script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "2025&lt;img src=x onerror=alert(5)&gt;") {
		t.Errorf("created_at markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "2025&#34;&gt;&lt;script&gt;alert(6)&lt;/script&gt;") {
		t.Errorf("pay_time markup was not escaped:\n%s", got)
	}
}

// TestRenderOrderInfoSiteNameFallbackEscapes asserts the document <title>
// fallback (SiteName) is escaped when Title is empty, exactly like the sibling
// default/user member-center slice.
func TestRenderOrderInfoSiteNameFallbackEscapes(t *testing.T) {
	got := render(t, OrderInfoPage{SiteName: `站<script>alert(1)</script>`})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile site name produced a live <script> tag:\n%s", got)
	}
	if !strings.Contains(got, "<title>站&lt;script&gt;alert(1)&lt;/script&gt;</title>") {
		t.Errorf("site name script was not escaped in the title fallback:\n%s", got)
	}
}

// TestRenderOrderInfoJSONContract locks the wire shape the internal page API
// must produce for /user/order-info, and proves the model has no canonical
// field and round trips losslessly.
func TestRenderOrderInfoJSONContract(t *testing.T) {
	p := OrderInfoPage{
		SiteName: "默认站",
		Title:    "订单详情 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Order: Order{
			Code:      "PAY20251220123456999999",
			Price:     "10",
			Points:    1000,
			Status:    1,
			PayType:   "alipay",
			CreatedAt: "2025-12-20",
			PayTime:   "2025-12-20",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("OrderInfoPage must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"订单详情 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"order":{"code":"PAY20251220123456999999","price":"10","points":1000,"status":1,"pay_type":"alipay","created_at":"2025-12-20","pay_time":"2025-12-20"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back OrderInfoPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestOrderHelpers locks the v11 placeholder/fallback derivations.
func TestOrderHelpers(t *testing.T) {
	empty := Order{}
	if empty.CodeOr() != "-" {
		t.Errorf("CodeOr(empty) = %q, want -", empty.CodeOr())
	}
	if empty.PriceOr() != "0" {
		t.Errorf("PriceOr(empty) = %q, want 0", empty.PriceOr())
	}
	if empty.PayTypeOr() != "-" {
		t.Errorf("PayTypeOr(empty) = %q, want -", empty.PayTypeOr())
	}
	if empty.PayTimeOr() != "-" {
		t.Errorf("PayTimeOr(empty) = %q, want -", empty.PayTimeOr())
	}
	if empty.StatusPaid() {
		t.Errorf("StatusPaid(empty) = true, want false")
	}
	if !empty.ShowPayAction() {
		t.Errorf("ShowPayAction(empty/unpaid) = false, want true")
	}

	full := Order{Code: "C", Price: "10.5", PayType: "alipay", PayTime: "2025-12-20", Status: 1}
	if full.CodeOr() != "C" || full.PriceOr() != "10.5" || full.PayTypeOr() != "alipay" || full.PayTimeOr() != "2025-12-20" {
		t.Errorf("helper must return explicit values")
	}
	if !full.StatusPaid() {
		t.Errorf("StatusPaid(status=1) = false, want true")
	}
	if full.ShowPayAction() {
		t.Errorf("ShowPayAction(paid) = true, want false")
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("order_info.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/default/html-user-order_info-twig/*.
func TestTemplateName(t *testing.T) {
	if orderInfoTmpl.Name() != "order_info.html" {
		t.Errorf("template base name = %q, want %q", orderInfoTmpl.Name(), "order_info.html")
	}
	if orderInfoTmpl.Lookup("order_info.html") == nil {
		t.Errorf("Lookup(%q) is nil", "order_info.html")
	}
}
