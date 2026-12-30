package userpay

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

func noJS(t *testing.T, name, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("%s first screen must not emit javascript: URLs:\n%s", name, got)
	}
}

func noCanonical(t *testing.T, name, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") || strings.Contains(got, `rel="canonical"`) {
		t.Errorf("%s member-center page must not emit page.canonical:\n%s", name, got)
	}
}

// TestRenderNoJSFirstScreen locks the default theme 支付确认页 first screen: a
// standalone document whose <title> (title_user_pay - site.name), mobile back
// bar, order summary (订单编号 order.code / 订单金额 order.price + 元), the
// unpaid form (method=post action=/user/gopay, hidden order_id/order_code,
// radio payment methods with the first one checked, select sub-channels) and
// the data-mac-user-pay/data-order-code/data-order-id/data-payment/
// data-paytype-for/data-lang attributes are server-rendered and escaped, with
// no <script> and no canonical — matching 09-trade.md E (支付页仅保留配置边界,
// 用户私有页不进页面缓存、不发 canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "确认订单 - 默认站",
		Lang:     "zh-Hans",
		Order:    Order{ID: 7, Code: "MGO202612180001", Price: "10.00", Status: 0},
		PayTypes: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "codepay", Name: "码支付", SubTypes: []SubType{
				{Value: "wxpay", Label: "微信", LabelKey: "pay_codepay_wx"},
				{Value: "alipay", Label: "支付宝", LabelKey: "pay_codepay_alipay"},
			}},
			{Code: "weixin", Name: "微信"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, "pay", got)
	noCanonical(t, "pay", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-user-pay">`) {
		t.Errorf("body class page-user-pay missing (v11 body_attrs block):\n%s", got)
	}
	if !strings.Contains(got, `<title>确认订单 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}

	// Mobile back bar (v11 user_content .m-nav → /user/index).
	if !strings.Contains(got, `<a href="/user/index" class="btn-left">`) {
		t.Errorf("mobile back bar link to /user/index missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mb-title" data-lang="string_pay_qrdd">确认订单</span>`) {
		t.Errorf("mobile nav title 确认订单 missing:\n%s", got)
	}

	// Pay container contract: data-mac-user-pay + order code/id attributes.
	if !strings.Contains(got, `data-mac-user-pay data-order-code="MGO202612180001" data-order-id="7"`) {
		t.Errorf("pay-container data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="string_pay_qrdd">确认订单</h2>`) {
		t.Errorf("h2 确认订单 missing:\n%s", got)
	}

	// Order summary rows (订单编号 / 订单金额).
	if !strings.Contains(got, `data-lang="string_pay_ddbh">订单编号</span><span class="order-value">MGO202612180001</span>`) {
		t.Errorf("order code summary row missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="string_pay_ddje">订单金额</span><span class="order-value price">10.00<span data-lang="user_yuan">元</span></span>`) {
		t.Errorf("order amount summary row missing:\n%s", got)
	}

	// Unpaid form (status=0): form shell + hidden inputs + 支付方式 section.
	if !strings.Contains(got, `<form method="post" action="/user/gopay" id="payForm" onsubmit="return false;">`) {
		t.Errorf("unpaid form shell (action=/user/gopay + inert onsubmit) missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="order_id" value="7">`) {
		t.Errorf("hidden order_id input missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="order_code" value="MGO202612180001">`) {
		t.Errorf("hidden order_code input missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_pay_zffs">支付方式</span>`) {
		t.Errorf("支付方式 section missing:\n%s", got)
	}

	// First method checked, later methods not.
	if !strings.Contains(got, `<input type="radio" name="payment" value="alipay" checked>`) {
		t.Errorf("first payment method must be checked (v11 loop.first):\n%s", got)
	}
	if !strings.Contains(got, `<label class="pm-item" data-payment="weixin">`) {
		t.Errorf("weixin label data-payment missing:\n%s", got)
	}
	if strings.Contains(got, `value="weixin" checked`) {
		t.Errorf("non-first payment method must not be checked:\n%s", got)
	}

	// Method with sub_types renders a select; method without does not.
	if !strings.Contains(got, `<select name="paytype" data-paytype-for="codepay">`) {
		t.Errorf("codepay select (data-paytype-for) missing:\n%s", got)
	}
	if !strings.Contains(got, `<option value="wxpay" data-lang="pay_codepay_wx">微信</option>`) {
		t.Errorf("codepay wxpay option with data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<option value="alipay" data-lang="pay_codepay_alipay">支付宝</option>`) {
		t.Errorf("codepay alipay option with data-lang missing:\n%s", got)
	}
	if strings.Contains(got, `data-paytype-for="alipay"`) || strings.Contains(got, `data-paytype-for="weixin"`) {
		t.Errorf("methods without sub_types must not render a select:\n%s", got)
	}

	// Submit button (确认支付 + data-value=string_submit).
	if !strings.Contains(got, `<button data-lang="ui_936de2c404" type="button" id="btn_submit" class="pay-confirm-btn" data-value="string_submit">确认支付</button>`) {
		t.Errorf("确认支付 submit button missing:\n%s", got)
	}

	// No paid hint for an unpaid order, no payment-none placeholder with methods.
	if strings.Contains(got, "该订单已支付完成") {
		t.Errorf("unpaid order must not render the paid hint:\n%s", got)
	}
	if strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("non-empty pay_types must not render the payment-none placeholder:\n%s", got)
	}
}

// TestRenderPaidOrder locks the paid branch: order.status == 1 renders the
// data-order-paid 该订单已支付完成 hint and omits the whole form.
func TestRenderPaidOrder(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Order:    Order{ID: 9, Code: "PAID1", Price: "10.00", Status: 1},
		PayTypes: []PayMethod{{Code: "alipay", Name: "支付宝"}},
	})

	noJS(t, "paid", got)
	if !strings.Contains(got, `<p data-lang="ui_ba31650b73" class="mac-pay-status-hint" data-order-paid>该订单已支付完成</p>`) {
		t.Errorf("paid hint with data-order-paid missing:\n%s", got)
	}
	if strings.Contains(got, "<form") {
		t.Errorf("paid order must not render the payment form:\n%s", got)
	}
	if strings.Contains(got, `id="btn_submit"`) {
		t.Errorf("paid order must not render the submit button:\n%s", got)
	}
}

// TestRenderEmptyPayMethods locks the empty-state branch: no pay_types renders
// the data-payment-none 暂无可用的支付方式 placeholder instead of any radio.
func TestRenderEmptyPayMethods(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Order:    Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
	})

	noJS(t, "empty-methods", got)
	if !strings.Contains(got, `<p data-lang="string_pay_no_method" class="pm-empty" data-payment-none>暂无可用的支付方式</p>`) {
		t.Errorf("payment-none placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `type="radio"`) {
		t.Errorf("empty pay_types must not render any payment radio:\n%s", got)
	}
	if strings.Contains(got, `<select name="paytype"`) {
		t.Errorf("empty pay_types must not render any select:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty pay page: a zero-valued
// Page renders the zh-Hans defaults — title_user_pay - (empty site), <html
// lang>="zh-Hans", body page-user-pay, data-order-code="" / data-order-id="0",
// the unpaid form and the payment-none placeholder — still without JavaScript
// and without canonical.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	noJS(t, "empty", got)
	noCanonical(t, "empty", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>确认订单 - </title>`) {
		t.Errorf("empty page must render the title_user_pay - site.name shape:\n%s", got)
	}
	if !strings.Contains(got, `data-order-code="" data-order-id="0"`) {
		t.Errorf("empty order must render empty data-order-code and 0 data-order-id:\n%s", got)
	}
	if !strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("empty pay_types must render the payment-none placeholder:\n%s", got)
	}
	if !strings.Contains(got, `<span class="order-label" data-lang="string_pay_ddbh">订单编号</span><span class="order-value"></span>`) {
		t.Errorf("empty order code row missing:\n%s", got)
	}
}

// TestRenderEscapesOrderFields locks that the dynamic order code and price are
// escaped in both text and attribute positions, so a malicious code can never
// break out of an attribute or inject a <script>.
func TestRenderEscapesOrderFields(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Order: Order{
			ID:     1,
			Code:   `AB"><script>alert(1)</script>`,
			Price:  `10.00<&>"`,
			Status: 0,
		},
		PayTypes: []PayMethod{{Code: "alipay", Name: "支付宝"}},
	})

	noJS(t, "escaped order", got)
	if strings.Contains(got, `<script>alert`) || strings.Contains(got, `AB"><script>`) {
		t.Errorf("attribute injection leaked raw <script>:\n%s", got)
	}

	// Attribute position (data-order-code + hidden input value).
	if !strings.Contains(got, `data-order-code="AB&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Errorf("data-order-code was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="order_code" value="AB&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;">`) {
		t.Errorf("hidden order_code value was not escaped in place:\n%s", got)
	}

	// Text position (order-value code + price).
	if !strings.Contains(got, `<span class="order-value">AB&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;</span>`) {
		t.Errorf("order code text was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `<span class="order-value price">10.00&lt;&amp;&gt;&#34;<span data-lang="user_yuan">`) {
		t.Errorf("order price text was not escaped in place:\n%s", got)
	}
}

// TestRenderEscapesMethodAndSubType locks the payment method/sub-channel escape
// and the data-lang-only-when-label_key contract: method code/name, sub-channel
// value/label/label_key are escaped, and an empty label_key omits data-lang.
func TestRenderEscapesMethodAndSubType(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Order:    Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		PayTypes: []PayMethod{
			{
				Code: `alipay" onmouseover="alert(2)`,
				Name: `支付宝<b>&</b>`,
				SubTypes: []SubType{
					{Value: `v"<1>`, Label: `微信<b>&</b>`, LabelKey: `k"<x>`},
					{Value: "plain", Label: "无key", LabelKey: ""},
				},
			},
		},
	})

	noJS(t, "escaped method", got)
	if strings.Contains(got, `onmouseover="alert(2)`) {
		t.Errorf("method code attribute injection leaked:\n%s", got)
	}
	if strings.Contains(got, "<b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}

	if !strings.Contains(got, `data-payment="alipay&#34; onmouseover=&#34;alert(2)"`) {
		t.Errorf("data-payment was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `value="alipay&#34; onmouseover=&#34;alert(2)"`) {
		t.Errorf("radio value was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `> 支付宝&lt;b&gt;&amp;&lt;/b&gt;</label>`) {
		t.Errorf("method name was not escaped in place:\n%s", got)
	}

	// Sub-type option with a label_key carries data-lang; one without omits it.
	if !strings.Contains(got, `<option value="v&#34;&lt;1&gt;" data-lang="k&#34;&lt;x&gt;">微信&lt;b&gt;&amp;&lt;/b&gt;</option>`) {
		t.Errorf("sub-type option (value/label/label_key) was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `<option value="plain">无key</option>`) {
		t.Errorf("sub-type without label_key must omit data-lang:\n%s", got)
	}
}

// TestRenderNoExternalBeacon locks the 差异单列 divergence: the v11
// global_iframe.twig third-party analytics iframe is intentionally not
// reproduced, so the first screen emits no iframe and no external URL.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{Order: Order{ID: 1, Code: "X", Price: "1.00", Status: 0}})
	if strings.Contains(strings.ToLower(got), "<iframe") {
		t.Errorf("third-party analytics iframe must not be emitted:\n%s", got)
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") {
		t.Errorf("external analytics URL must not be emitted:\n%s", got)
	}
}

// TestFallbackMethods lock the render-side fallback helpers: empty Lang falls
// back to zh-Hans, the document title derives from the title_user_pay prefix,
// Order.IsPaid is status==1 only, and SubType.HasLabelKey is label_key!=="".
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr() = %q, want zh-Hans", got)
	}
	if got := (Page{}).DocumentTitle(); got != "确认订单 - " {
		t.Errorf("DocumentTitle() = %q, want 确认订单 - ", got)
	}
	if got := (Page{SiteName: "站点"}).DocumentTitle(); got != "确认订单 - 站点" {
		t.Errorf("DocumentTitle(site) = %q, want 确认订单 - 站点", got)
	}
	if got := (Page{SiteName: "站点", Title: "自定义"}).DocumentTitle(); got != "自定义" {
		t.Errorf("explicit Title must win: %q", got)
	}

	if (Order{Status: 1}).IsPaid() != true {
		t.Errorf("status 1 must be paid")
	}
	if (Order{Status: 0}).IsPaid() || (Order{Status: 2}).IsPaid() {
		t.Errorf("status 0/2 must render the unpaid branch (not paid)")
	}
	if (SubType{LabelKey: "k"}).HasLabelKey() != true {
		t.Errorf("non-empty label_key must report true")
	}
	if (SubType{}).HasLabelKey() {
		t.Errorf("empty label_key must report false")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/pay (order + pay_types) and proves the model has no canonical
// field, mirroring the v11 MemberPageController envelope.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站",
		Title:    "确认订单 - 默认站",
		Lang:     "zh-Hans",
		Order:    Order{ID: 7, Code: "ABC123", Price: "10.00", Status: 0},
		PayTypes: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "codepay", Name: "码支付", SubTypes: []SubType{
				{Value: "wxpay", Label: "微信", LabelKey: "pay_codepay_wx"},
			}},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"确认订单 - 默认站","lang":"zh-Hans","order":{"id":7,"code":"ABC123","price":"10.00","status":0},"pay_types":[{"code":"alipay","name":"支付宝"},{"code":"codepay","name":"码支付","sub_types":[{"value":"wxpay","label":"微信","label_key":"pay_codepay_wx"}]}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("pay.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-user-pay-twig/*.
func TestTemplateNames(t *testing.T) {
	if payTmpl.Lookup("pay.html") == nil {
		t.Error(`Lookup("pay.html") is nil`)
	}
}
