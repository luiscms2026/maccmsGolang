package userbuy

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p BuyPage) string {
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

// TestRenderBuyNoJSFirstScreen locks the default theme 在线充值 document shell:
// a standalone HTML document whose title and the recharge sheet (amount, scale,
// payment grid, card form) are served server-side, escaped, with no <script>
// dependency and no canonical link. Route under test: routes.tsv #1010
// (GET /user/buy, UserPayPages/buy).
func TestRenderBuyNoJSFirstScreen(t *testing.T) {
	got := render(t, BuyPage{
		SiteName: "默认站",
		Title:    "在线充值 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Min:      "10",
		Scale:    100,
		PayTypes: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "weixin", Name: "微信"},
		},
		Card: CardConfig{Enabled: true, URL: "https://example.test/cards"},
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
	if !strings.Contains(got, `<title>在线充值 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body id="upgrade" class="body-recharge-buy">`) {
		t.Errorf("buy body attrs (id=upgrade, body-recharge-buy) missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-user-buy`) {
		t.Errorf("buy root marker data-mac-user-buy missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
}

// TestRenderBuyRechargeSheet asserts the recharge amount and ratio render
// server-side: the 最低 {min} 元 placeholder, the 1 元 = {scale} 金币 hint and
// the data-min/data-scale markers — the display side of acceptance
// TestD09/G02 (充值下单定价, scale/min semantics; only报价展示, never 入账).
func TestRenderBuyRechargeSheet(t *testing.T) {
	got := render(t, BuyPage{
		SiteName: "默认站",
		Min:      "10",
		Scale:    100,
	})

	if !strings.Contains(got, `<label class="recharge-amount-label" for="price_input">充值的金额</label>`) {
		t.Errorf("amount label missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="最低 10 元"`) {
		t.Errorf("min placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-min="10"`) {
		t.Errorf("data-min marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-scale="100"`) {
		t.Errorf("data-scale marker missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>1 元 =</span> 100 <span>金币</span>`) {
		t.Errorf("scale ratio hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" maxlength="8" name="price" id="price_input" value="" class="reg-control"`) {
		t.Errorf("amount input missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" id="btn_buy" class="btn-brand btn-sub" value="立即充值">`) {
		t.Errorf("buy submit button missing:\n%s", got)
	}
}

// TestRenderBuyPaymentGrid asserts the payment channel grid renders each
// enabled channel with its data-payment code and escaped name, with no
// JavaScript dependency.
func TestRenderBuyPaymentGrid(t *testing.T) {
	got := render(t, BuyPage{
		SiteName: "默认站",
		PayTypes: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "jeepay", Name: "PGpay"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="pm-grid" id="payment_grid">`) {
		t.Errorf("payment grid missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="pm-item" data-payment="alipay">支付宝</li>`) {
		t.Errorf("alipay payment item missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="pm-item" data-payment="jeepay">PGpay</li>`) {
		t.Errorf("jeepay payment item missing:\n%s", got)
	}
	if strings.Contains(got, "pm-empty") {
		t.Errorf("empty placeholder must not render when channels exist:\n%s", got)
	}
}

// TestRenderBuyPaymentEmpty asserts the 暂无可用的支付方式 placeholder (反例:
// no enabled channel) renders server-side.
func TestRenderBuyPaymentEmpty(t *testing.T) {
	got := render(t, BuyPage{SiteName: "默认站"})

	if !strings.Contains(got, `<li class="pm-empty" data-payment-none>暂无可用的支付方式</li>`) {
		t.Errorf("no-method placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "pm-item") {
		t.Errorf("pm-item must not render without channels:\n%s", got)
	}
}

// TestRenderBuyCardForm asserts the recharge-card form renders the card
// number/password inputs and gates the 购买充值卡 link on Card.Enabled
// (v11 pay.card.enabled).
func TestRenderBuyCardForm(t *testing.T) {
	enabled := render(t, BuyPage{
		SiteName: "默认站",
		Card:     CardConfig{Enabled: true, URL: "https://example.test/cards"},
	})
	if !strings.Contains(enabled, `<h3>充值卡充值</h3>`) {
		t.Errorf("card form heading missing:\n%s", enabled)
	}
	if !strings.Contains(enabled, `<input type="text" name="card_no" id="card_no" class="reg-control" placeholder="充值卡号">`) {
		t.Errorf("card number input missing:\n%s", enabled)
	}
	if !strings.Contains(enabled, `<input type="password" name="card_pwd" id="card_pwd" class="reg-control" placeholder="充值卡密码">`) {
		t.Errorf("card password input missing:\n%s", enabled)
	}
	if !strings.Contains(enabled, `<a href="https://example.test/cards" target="_blank" rel="noopener">购买充值卡</a>`) {
		t.Errorf("card purchase link missing when enabled:\n%s", enabled)
	}
	if !strings.Contains(enabled, `<input type="button" id="btn_card" class="btn-brand btn-sub" value="使用充值卡">`) {
		t.Errorf("card submit button missing:\n%s", enabled)
	}

	disabled := render(t, BuyPage{SiteName: "默认站"})
	if strings.Contains(disabled, "购买充值卡") {
		t.Errorf("card purchase link must be omitted when card is disabled:\n%s", disabled)
	}
}

// TestRenderBuyTitleFallback locks the v11 `在线充值 - site.name` document title
// fallback and the bare fallback.
func TestRenderBuyTitleFallback(t *testing.T) {
	withSite := render(t, BuyPage{SiteName: "默认站"})
	if !strings.Contains(withSite, "<title>在线充值 - 默认站</title>") {
		t.Errorf("fallback title = %q, want %q", withSite, "在线充值 - 默认站")
	}

	bare := render(t, BuyPage{})
	if !strings.Contains(bare, "<title>在线充值</title>") {
		t.Errorf("bare fallback title = %q, want %q", bare, "在线充值")
	}
}

// TestRenderBuyEscapesContent asserts the title, min, scale and payment method
// names are escaped contextually, and unsafe URL schemes are neutralized by
// html/template (反例: 注入与 javascript: 方案).
func TestRenderBuyEscapesContent(t *testing.T) {
	got := render(t, BuyPage{
		SiteName: "默认站",
		Title:    `合成 <充值> "页" & 详情`,
		Min:      `10<x>&"`,
		Scale:    100,
		PayTypes: []PayMethod{
			{Code: `a"b&c`, Name: "支付宝 <b>X</b>"},
		},
		Card: CardConfig{Enabled: true, URL: "javascript:alert(1)"},
	})

	const escapedTitle = "合成 &lt;充值&gt; &#34;页&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<充值>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	// Min is a string placed in the placeholder attribute and data-min marker:
	// contextually escaped in both attribute slots.
	if !strings.Contains(got, `placeholder="最低 10&lt;x&gt;&amp;&#34; 元"`) {
		t.Errorf("escaped min placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-min="10&lt;x&gt;&amp;&#34;"`) {
		t.Errorf("escaped data-min marker missing:\n%s", got)
	}
	// Payment method name is text context; the code lands in an attribute.
	if !strings.Contains(got, `data-payment="a&#34;b&amp;c"`) {
		t.Errorf("escaped payment code missing:\n%s", got)
	}
	if !strings.Contains(got, "支付宝 &lt;b&gt;X&lt;/b&gt;") {
		t.Errorf("escaped payment name missing:\n%s", got)
	}
	if strings.Contains(got, "<b>X</b>") {
		t.Errorf("raw payment name markup was not escaped:\n%s", got)
	}
	// Unsafe card URL is neutralized, never emitted as a live javascript: href.
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in href:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderBuyCardURLAmpersand asserts a query-bearing card URL is
// context-escaped in the href attribute.
func TestRenderBuyCardURLAmpersand(t *testing.T) {
	got := render(t, BuyPage{
		SiteName: "默认站",
		Card:     CardConfig{Enabled: true, URL: "https://example.test/cards?a=1&b=2"},
	})
	if !strings.Contains(got, `href="https://example.test/cards?a=1&amp;b=2"`) {
		t.Errorf("ampersand in card href not escaped:\n%s", got)
	}
}

// TestBuyPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for /user/buy must populate, proves it has no
// canonical field and that it round trips losslessly.
func TestBuyPageJSONRoundTripContract(t *testing.T) {
	p := BuyPage{
		SiteName: "默认站",
		Title:    "在线充值 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Min:      "10",
		Scale:    100,
		PayTypes: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "weixin", Name: "微信"},
		},
		Card: CardConfig{Enabled: true, URL: "https://example.test/cards"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("BuyPage must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"在线充值 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"min":"10","scale":100,"pay_types":[{"code":"alipay","name":"支付宝"},{"code":"weixin","name":"微信"}],"card":{"enabled":true,"url":"https://example.test/cards"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back BuyPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderBuyTemplateName locks the lookup name: ParseFS names the template by
// its base name ("buy.html"), the name the shared renderer must dispatch to once
// the embed glob includes templates/default/html-user-buy-twig/*.
func TestRenderBuyTemplateName(t *testing.T) {
	if buyTmpl.Name() != "buy.html" {
		t.Errorf("template base name = %q, want %q", buyTmpl.Name(), "buy.html")
	}
	if buyTmpl.Lookup("buy.html") == nil {
		t.Errorf("Lookup(%q) is nil", "buy.html")
	}
}
