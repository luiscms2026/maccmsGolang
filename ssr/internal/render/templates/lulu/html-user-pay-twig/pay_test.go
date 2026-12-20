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

func i64(v int64) *int64 { return &v }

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

// TestRenderNoJSFirstScreen locks the lulu theme 确认支付 first screen: a
// standalone document whose <title> (确认支付 - _doc_site), page_css
// (lulu-mine.css + lulu-user-pay.css), data-mine-compact-bar header (back to
// /user/buy chevron + 确认支付 title + theme-toggle moon), the recharge page
// body carrying data-mine-pay/data-order-id/data-order-code/data-has-pay/
// data-paid, the order summary (订单编号/订单金额/到账金币), the unpaid form
// (method=post action=/user/gopay + hidden order_id/order_code, per-method
// channel buttons with data-payment/data-paytype/data-paytype-group and the
// first method pressed, alipay/weixin/wechat channel icons, hidden
// payment/paytype inputs and the 确认支付 submit button) are server-rendered
// and escaped, with no <script> and no canonical — matching 09-trade.md E
// (支付页仅保留配置边界, 用户私有页不进页面缓存、不发 canonical).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       "确认支付 - 噜噜视频",
		Description: "站点描述",
		Lang:        "zh-Hans",
		Order: Order{
			ID:     7,
			Code:   "MGO202612180001",
			Price:  "10.00",
			Points: i64(5000),
			Status: 0,
		},
		Pay: Pay{
			Enabled: EnabledOn(),
			PayTypes: []PayMethod{
				{Code: "alipay", Name: "支付宝"},
				{Code: "codepay", Name: "码支付", SubTypes: []SubType{
					{Value: "wxpay", Label: "微信"},
					{Value: "alipay", Label: "支付宝"},
				}},
				{Code: "weixin", Name: "微信"},
			},
		},
		PayEnabled: EnabledOn(),
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, "pay", got)
	noCanonical(t, "pay", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>确认支付 - 噜噜视频</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}

	// page_css block (v11 lulu-mine.css + lulu-user-pay.css).
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-mine.css?v=1794762903">`) {
		t.Errorf("lulu-mine.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-user-pay.css?v=1794743003">`) {
		t.Errorf("lulu-user-pay.css link missing:\n%s", got)
	}

	// Compact bar header (back to /user/buy + title + theme toggle).
	if !strings.Contains(got, `<header class="mine-shell-header" data-mine-compact-bar>`) {
		t.Errorf("mine-shell-header data-mine-compact-bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="site-header__compact-button is-back is-previous" href="/user/buy" aria-label="返回上一层" title="返回上一层">`) {
		t.Errorf("back button to /user/buy missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">确认支付</strong>`) {
		t.Errorf("compact title 确认支付 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-theme-toggle aria-label="切换主题" title="切换主题"`) {
		t.Errorf("theme-toggle button missing:\n%s", got)
	}
	if !strings.Contains(got, `width="20" height="20" viewBox="0 0 24 24"`) {
		t.Errorf("inline icons (chevronL/moon) missing:\n%s", got)
	}

	// Pay container data attributes.
	if !strings.Contains(got, "data-mine-pay") {
		t.Errorf("data-mine-pay container missing:\n%s", got)
	}
	if !strings.Contains(got, `data-order-id="7"`) {
		t.Errorf("data-order-id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-order-code="MGO202612180001"`) {
		t.Errorf("data-order-code missing:\n%s", got)
	}
	if !strings.Contains(got, `data-has-pay="1"`) {
		t.Errorf("data-has-pay must be 1 with methods:\n%s", got)
	}
	if !strings.Contains(got, `data-paid="0"`) {
		t.Errorf("data-paid must be 0 for an unpaid order:\n%s", got)
	}

	// Recharge header.
	if !strings.Contains(got, `<h1>确认支付</h1>`) {
		t.Errorf("h1 确认支付 missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>核对订单并选择支付方式</p>`) {
		t.Errorf("核对订单并选择支付方式 missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/buy" class="recharge-page__wallet-link">返回充值</a>`) {
		t.Errorf("返回充值 link missing:\n%s", got)
	}

	// Order summary rows.
	if !strings.Contains(got, `<span>订单编号</span>`) {
		t.Errorf("订单编号 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>MGO202612180001</strong>`) {
		t.Errorf("order code summary missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>订单金额</span>`) {
		t.Errorf("订单金额 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="is-price">10.00 元</strong>`) {
		t.Errorf("order amount summary missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>到账金币</span>`) {
		t.Errorf("到账金币 row missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>5000</strong>`) {
		t.Errorf("points summary missing:\n%s", got)
	}

	// Unpaid form shell + hidden inputs.
	if !strings.Contains(got, `<form method="post" action="/user/gopay" id="payForm" data-mine-pay-form>`) {
		t.Errorf("unpaid form shell (action=/user/gopay) missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="order_id" value="7">`) {
		t.Errorf("hidden order_id input missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="order_code" value="MGO202612180001">`) {
		t.Errorf("hidden order_code input missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="recharge-page__section-title">支付方式</h2>`) {
		t.Errorf("支付方式 section title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mine-channels`) {
		t.Errorf("data-mine-channels group missing:\n%s", got)
	}

	// First method pressed, later methods not.
	if !strings.Contains(got, `<button type="button" data-payment="alipay" aria-pressed="true">`) {
		t.Errorf("first method must be aria-pressed=true:\n%s", got)
	}
	if !strings.Contains(got, `data-payment="weixin" aria-pressed="false"`) {
		t.Errorf("later method must be aria-pressed=false:\n%s", got)
	}

	// Built-in channel icons: alipay code → alipay.png, weixin code → wechat.png.
	if !strings.Contains(got, `src="/theme/lulu/asset/images/pay/alipay.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28"`) {
		t.Errorf("alipay built-in channel icon missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/lulu/asset/images/pay/wechat.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28"`) {
		t.Errorf("weixin built-in channel icon (wechat.png) missing:\n%s", got)
	}

	// Sub-channel group (codepay is the 2nd method, so hidden and not is-on).
	if !strings.Contains(got, `<div class="pay-page__subtypes" role="group" aria-label="码支付子渠道" data-paytype-group="codepay" hidden>`) {
		t.Errorf("codepay subtypes group (data-paytype-group + hidden, non-first method) missing:\n%s", got)
	}
	if !strings.Contains(got, `<button class="pay-page__subtype is-on" type="button" data-paytype="wxpay" aria-pressed="true">`) {
		t.Errorf("first subtype (is-on, data-paytype, aria-pressed=true) missing:\n%s", got)
	}
	if !strings.Contains(got, `data-paytype="alipay" aria-pressed="false"`) {
		t.Errorf("later subtype must be aria-pressed=false:\n%s", got)
	}

	// Hidden payment/paytype inputs + tip + submit.
	if !strings.Contains(got, `<input type="hidden" name="payment" value="alipay" data-mine-payment>`) {
		t.Errorf("hidden payment input (first method code) missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="paytype" value="" data-mine-paytype>`) {
		t.Errorf("hidden paytype input missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="pay-page__tip" id="pay_tip" data-mine-pay-tip></p>`) {
		t.Errorf("pay tip missing:\n%s", got)
	}
	if !strings.Contains(got, `<button class="recharge-page__primary" type="submit" id="btn_submit" data-mine-pay-submit>`) {
		t.Errorf("确认支付 submit button missing:\n%s", got)
	}

	// No paid hint / no payment-none placeholder for a non-empty unpaid order.
	if strings.Contains(got, "该订单已支付完成") {
		t.Errorf("unpaid order must not render the paid hint:\n%s", got)
	}
	if strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("non-empty pay_types must not render the payment-none placeholder:\n%s", got)
	}
}

// TestRenderPaidOrder locks the paid branch: order.status == 1 renders the
// data-paid=1, data-order-paid 该订单已支付完成 hint and omits the whole form.
func TestRenderPaidOrder(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order: Order{
			ID:     9,
			Code:   "PAID1",
			Price:  "10.00",
			Points: i64(1000),
			Status: 1,
		},
		Pay:        Pay{Enabled: EnabledOn(), PayTypes: []PayMethod{{Code: "alipay", Name: "支付宝"}}},
		PayEnabled: EnabledOn(),
	})

	noJS(t, "paid", got)
	if !strings.Contains(got, `data-paid="1"`) {
		t.Errorf("data-paid must be 1 for a paid order:\n%s", got)
	}
	if !strings.Contains(got, `<p class="pay-page__status" data-order-paid>该订单已支付完成</p>`) {
		t.Errorf("paid hint with data-order-paid missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="recharge-page__primary" href="/user/orders">查看充值记录</a>`) {
		t.Errorf("查看充值记录 link missing:\n%s", got)
	}
	if strings.Contains(got, "<form") {
		t.Errorf("paid order must not render the payment form:\n%s", got)
	}
	if strings.Contains(got, `id="btn_submit"`) {
		t.Errorf("paid order must not render the submit button:\n%s", got)
	}
	if strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("paid order must not render the payment-none placeholder:\n%s", got)
	}
}

// TestRenderEmptyPayMethods locks the empty-state branch: no pay_types renders
// the data-payment-none 暂无可用的支付方式 placeholder, data-has-pay=0 and a
// disabled submit button.
func TestRenderEmptyPayMethods(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay:      Pay{Enabled: EnabledOn()},
	})

	noJS(t, "empty-methods", got)
	if !strings.Contains(got, `data-has-pay="0"`) {
		t.Errorf("data-has-pay must be 0 with no methods:\n%s", got)
	}
	if !strings.Contains(got, `<p class="recharge-page__empty" data-payment-none>暂无可用的支付方式</p>`) {
		t.Errorf("payment-none placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mine-pay-submit disabled aria-disabled="true" title="暂无可用的支付方式"`) {
		t.Errorf("submit button must be disabled with no methods:\n%s", got)
	}
	if strings.Contains(got, `data-payment="`) {
		t.Errorf("empty pay_types must not render any payment channel button:\n%s", got)
	}
}

// TestRenderPayDisabled locks the pay-disabled branch: pay_enabled=false or
// pay.enabled=false empties the methods list (v11 `_methods = _pay_enabled ?
// _methods : []`), rendering the same empty-state placeholder.
func TestRenderPayDisabled(t *testing.T) {
	methods := []PayMethod{{Code: "alipay", Name: "支付宝"}}

	got := render(t, Page{
		Order:      Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay:        Pay{Enabled: EnabledOn(), PayTypes: methods},
		PayEnabled: EnabledOff(), // global pay_enabled = false
	})
	if !strings.Contains(got, `<p class="recharge-page__empty" data-payment-none>暂无可用的支付方式</p>`) {
		t.Errorf("pay_enabled=false must empty the methods list:\n%s", got)
	}
	if !strings.Contains(got, `data-has-pay="0"`) {
		t.Errorf("pay_enabled=false must set data-has-pay=0:\n%s", got)
	}

	got = render(t, Page{
		Order:      Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay:        Pay{Enabled: EnabledOff(), PayTypes: methods}, // pay.enabled = false
		PayEnabled: EnabledOn(),
	})
	if !strings.Contains(got, `<p class="recharge-page__empty" data-payment-none>暂无可用的支付方式</p>`) {
		t.Errorf("pay.enabled=false must empty the methods list:\n%s", got)
	}
	if !strings.Contains(got, `data-has-pay="0"`) {
		t.Errorf("pay.enabled=false must set data-has-pay=0:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty pay page: a zero-valued
// Page renders the zh-Hans defaults — title 确认支付 - (empty site), <html
// lang>="zh-Hans", data-order-code="" / data-order-id="0" / data-has-pay="0" /
// data-paid="0", the unpaid form and the payment-none placeholder — still
// without JavaScript and without canonical.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	noJS(t, "empty", got)
	noCanonical(t, "empty", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>确认支付 - </title>`) {
		t.Errorf("empty page must render the 确认支付 - site.name shape:\n%s", got)
	}
	if !strings.Contains(got, `data-order-code=""`) {
		t.Errorf("empty order must render empty data-order-code:\n%s", got)
	}
	if !strings.Contains(got, `data-order-id="0"`) {
		t.Errorf("empty order must render 0 data-order-id:\n%s", got)
	}
	if !strings.Contains(got, "暂无可用的支付方式") {
		t.Errorf("empty pay_types must render the payment-none placeholder:\n%s", got)
	}
	if strings.Contains(got, "到账金币") {
		t.Errorf("empty order without points must omit the 到账金币 row:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="is-price"> 元</strong>`) {
		t.Errorf("empty order price row missing:\n%s", got)
	}
}

// TestRenderEscapesOrderFields locks that the dynamic order code/price/points
// are escaped in both text and attribute positions, so a malicious code can
// never break out of an attribute or inject a <script>.
func TestRenderEscapesOrderFields(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order: Order{
			ID:     1,
			Code:   `AB"><script>alert(1)</script>`,
			Price:  `10.00<&>"`,
			Points: i64(5000),
			Status: 0,
		},
		Pay: Pay{Enabled: EnabledOn(), PayTypes: []PayMethod{{Code: "alipay", Name: "支付宝"}}},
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
	if !strings.Contains(got, `<strong>AB&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;</strong>`) {
		t.Errorf("order code text was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="is-price">10.00&lt;&amp;&gt;&#34; 元</strong>`) {
		t.Errorf("order price text was not escaped in place:\n%s", got)
	}
}

// TestRenderEscapesMethodAndSubType locks the payment method/sub-channel escape
// and the icon/attribute contract: method code/name, sub-channel value/label
// are escaped, and an unsafe icon URL is neutralised by html/template.
func TestRenderEscapesMethodAndSubType(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Order:    Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay: Pay{
			Enabled: EnabledOn(),
			PayTypes: []PayMethod{
				{
					Code: `alipay" onmouseover="alert(2)`,
					Name: `支付宝<b>&</b>`,
					SubTypes: []SubType{
						{Value: `v"<1>`, Label: `微信<b>&</b>`},
					},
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
	if !strings.Contains(got, `>支付宝&lt;b&gt;&amp;&lt;/b&gt;</span>`) {
		t.Errorf("method name was not escaped in place:\n%s", got)
	}

	// Sub-type value/label escaped, with the label also driving the wechat icon.
	if !strings.Contains(got, `data-paytype="v&#34;&lt;1&gt;"`) {
		t.Errorf("sub-type value was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `<span>微信&lt;b&gt;&amp;&lt;/b&gt;</span>`) {
		t.Errorf("sub-type label was not escaped in place:\n%s", got)
	}
}

// TestRenderUnsafeIconURL locks the URL-sanitisation guarantee: a javascript:
// channel icon URL is neutralised by html/template (rendered as #ZgotmplZ),
// exactly matching the no-open-redirect/no-executable-URL behaviour.
func TestRenderUnsafeIconURL(t *testing.T) {
	got := render(t, Page{
		Order: Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay: Pay{
			Enabled: EnabledOn(),
			PayTypes: []PayMethod{
				{Code: "evil", Name: "恶意", Icon: `javascript:alert(1)`},
			},
		},
	})

	noJS(t, "unsafe icon", got)
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("javascript: icon URL must be neutralised:\n%s", got)
	}
	if !strings.Contains(got, `src="#ZgotmplZ"`) {
		t.Errorf("javascript: icon URL must render as #ZgotmplZ:\n%s", got)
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

// TestRenderChannelIcons locks the channel/sub-channel icon selection: a custom
// method icon wins over the built-in fallbacks; a sub-channel label drives the
// alipay/wechat subtype icon via the v11 label predicates.
func TestRenderChannelIcons(t *testing.T) {
	got := render(t, Page{
		Order: Order{ID: 1, Code: "X", Price: "1.00", Status: 0},
		Pay: Pay{
			Enabled: EnabledOn(),
			PayTypes: []PayMethod{
				{Code: "custom", Name: "自定义", Icon: "/static/pay/custom.png", SubTypes: []SubType{
					{Value: "alipay", Label: "支付宝"},
					{Value: "wx", Label: "微信"},
					{Value: "wc", Label: "WeChat"},
					{Value: "wx2", Label: "weixin"},
					{Value: "plain", Label: "银行卡"},
				}},
			},
		},
	})

	// Custom method icon wins (no built-in fallback for this method).
	if !strings.Contains(got, `src="/static/pay/custom.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28"`) {
		t.Errorf("custom method icon missing:\n%s", got)
	}

	// The single (first) method's sub-channel group is is-on and not hidden.
	if !strings.Contains(got, `<div class="pay-page__subtypes is-on" role="group" aria-label="自定义子渠道" data-paytype-group="custom">`) {
		t.Errorf("first method subtype group must be is-on and visible:\n%s", got)
	}

	// Sub-channel icons driven by label: 支付宝/微信/WeChat/weixin → alipay/wechat png.
	alipay := strings.Count(got, `src="/theme/lulu/asset/images/pay/alipay.png" alt="" width="20" height="20" loading="eager"`)
	if alipay != 1 {
		t.Errorf("want exactly 1 alipay subtype icon, got %d:\n%s", alipay, got)
	}
	wechat := strings.Count(got, `src="/theme/lulu/asset/images/pay/wechat.png" alt="" width="20" height="20" loading="eager"`)
	if wechat != 3 { // 微信 / WeChat / weixin
		t.Errorf("want 3 wechat subtype icons, got %d:\n%s", wechat, got)
	}
	// 银行卡 label must not render a subtype icon, but the button still renders.
	if !strings.Contains(got, `<button class="pay-page__subtype" type="button" data-paytype="plain" aria-pressed="false">`) {
		t.Errorf("plain-label subtype button must still render:\n%s", got)
	}
}

// TestFallbackMethods locks the render-side fallback helpers: empty Lang falls
// back to zh-Hans, the document title derives from the 确认支付 prefix,
// Order.IsPaid is status==1 only, Order.HasPoints is points!=nil, Enabled and
// Methods honour the two pay-enabled flags, FirstMethodCode returns the first
// method code, and the label predicates match the v11 twig expressions.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr() = %q, want zh-Hans", got)
	}
	if got := (Page{}).DocumentTitle(); got != "确认支付 - " {
		t.Errorf("DocumentTitle() = %q, want 确认支付 - ", got)
	}
	if got := (Page{SiteName: "站点"}).DocumentTitle(); got != "确认支付 - 站点" {
		t.Errorf("DocumentTitle(site) = %q, want 确认支付 - 站点", got)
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
	if (Order{}).HasPoints() {
		t.Errorf("nil points must report HasPoints=false")
	}
	if (Order{Points: i64(0)}).HasPoints() != true {
		t.Errorf("non-nil points (even 0) must report HasPoints=true")
	}

	payTypes := []PayMethod{{Code: "alipay", Name: "支付宝"}}
	enabledPage := Page{Pay: Pay{Enabled: EnabledOn(), PayTypes: payTypes}}
	if !enabledPage.Enabled() {
		t.Errorf("default flags must report Enabled=true")
	}
	if len(enabledPage.Methods()) != 1 {
		t.Errorf("enabled page must keep its methods")
	}
	if !enabledPage.HasPay() {
		t.Errorf("enabled page with methods must report HasPay=true")
	}
	if got := enabledPage.FirstMethodCode(); got != "alipay" {
		t.Errorf("FirstMethodCode() = %q, want alipay", got)
	}

	off := Page{Pay: Pay{Enabled: EnabledOn(), PayTypes: payTypes}, PayEnabled: EnabledOff()}
	if off.Enabled() {
		t.Errorf("pay_enabled=false must disable")
	}
	if len(off.Methods()) != 0 || off.HasPay() {
		t.Errorf("pay_enabled=false must empty the methods list")
	}
	if got := off.FirstMethodCode(); got != "" {
		t.Errorf("FirstMethodCode() with no methods = %q, want empty", got)
	}

	// Label predicates (v11 `'支付宝' in t.label or 'alipay' in t.label|lower`, etc.).
	var p Page
	wechatCases := map[string]bool{
		"微信": true, "wechat": true, "WECHAT": true, "weixin": true,
		"支付宝": false, "alipay": false, "银行卡": false, "": false,
	}
	for label, want := range wechatCases {
		if got := p.IsWechatLabel(label); got != want {
			t.Errorf("IsWechatLabel(%q) = %v, want %v", label, got, want)
		}
	}
	alipayCases := map[string]bool{
		"支付宝": true, "alipay": true, "ALIPAY": true,
		"微信": false, "wechat": false, "银行卡": false, "": false,
	}
	for label, want := range alipayCases {
		if got := p.IsAlipayLabel(label); got != want {
			t.Errorf("IsAlipayLabel(%q) = %v, want %v", label, got, want)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/pay (order + pay.enabled + pay.pay_types + pay_enabled) and proves
// the model has no canonical field, mirroring the v11 MemberPageController
// envelope.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "确认支付 - 噜噜视频",
		Description: "站点描述",
		Lang:        "zh-Hans",
		Order: Order{
			ID:     7,
			Code:   "MGO202612180001",
			Price:  "10.00",
			Points: i64(5000),
			Status: 0,
		},
		Pay: Pay{
			Enabled: EnabledOn(),
			PayTypes: []PayMethod{
				{Code: "alipay", Name: "支付宝"},
				{Code: "codepay", Name: "码支付", SubTypes: []SubType{
					{Value: "wxpay", Label: "微信"},
				}},
			},
		},
		PayEnabled: EnabledOn(),
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"噜噜视频","title":"确认支付 - 噜噜视频","description":"站点描述","lang":"zh-Hans","order":{"id":7,"code":"MGO202612180001","price":"10.00","points":5000,"status":0},"pay":{"enabled":true,"pay_types":[{"code":"alipay","name":"支付宝"},{"code":"codepay","name":"码支付","sub_types":[{"value":"wxpay","label":"微信"}]}]},"pay_enabled":true}`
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
// the embed glob includes templates/lulu/html-user-pay-twig/*.
func TestTemplateNames(t *testing.T) {
	if payTmpl.Lookup("pay.html") == nil {
		t.Error(`Lookup("pay.html") is nil`)
	}
}
