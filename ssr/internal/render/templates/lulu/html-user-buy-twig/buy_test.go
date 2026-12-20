package userbuy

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

// fullPage returns a populated, pay-enabled buy page for positive-path
// assertions (scale 100, min 1, two channels, card entry on).
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Description: "站点简介",
		Keywords:    "充值,钱包",
		Lang:        "zh-Hans",
		PayEnabled:  true,
		IsLogin:     true,
		UserPoints:  5000,
		Min:         1,
		Scale:       100,
		Methods: []PayMethod{
			{Code: "alipay", Name: "支付宝"},
			{Code: "weixin", Name: "微信"},
		},
		Card: CardPay{Enabled: true, URL: "https://card.example.test/buy"},
	}
}

func TestRenderBuyNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1>钱包充值</h1>`) {
		t.Errorf("page heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">钱包充值</strong>`) {
		t.Errorf("compact header title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="site-header__compact-button is-back is-previous" href="/user/plog" aria-label="返回上一层" title="返回上一层">`) {
		t.Errorf("back button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-theme-toggle aria-label="切换主题" title="切换主题"`) {
		t.Errorf("theme toggle missing:\n%s", got)
	}
}

func TestRenderBuyMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>钱包充值 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="站点简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="充值,钱包">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	// Member pages never emit canonical or robots (08-member.md E + G08).
	if strings.Contains(got, `<link rel="canonical"`) {
		t.Errorf("buy page must not emit a canonical link:\n%s", got)
	}
	if strings.Contains(got, `<meta name="robots"`) {
		t.Errorf("buy page must not emit a robots meta:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-mine.css?v=1794762903">`) {
		t.Errorf("mine stylesheet link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-user-pay.css?v=1794765400">`) {
		t.Errorf("user-pay stylesheet link missing:\n%s", got)
	}
}

func TestRenderBuyExplicitTitle(t *testing.T) {
	p := fullPage()
	p.Title = "自定义SEO标题"
	got := render(t, p)
	if !strings.Contains(got, "<title>自定义SEO标题</title>") {
		t.Errorf("explicit SEO title must win over the fallback:\n%s", got)
	}
}

func TestRenderBuyEnabledCheckout(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "选择金额与支付方式") {
		t.Errorf("enabled header copy missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>5000</strong><small>金币</small>`) {
		t.Errorf("balance missing:\n%s", got)
	}
	// Wallet links.
	if !strings.Contains(got, `<a href="/user/upgrade" class="recharge-page__wallet-link">`) ||
		!strings.Contains(got, "开通会员") ||
		!strings.Contains(got, "我的钱包") {
		t.Errorf("wallet links missing:\n%s", got)
	}
	// Payment channels.
	if !strings.Contains(got, `<button type="button" data-payment="alipay" aria-pressed="true">`) {
		t.Errorf("first channel button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" data-payment="weixin" aria-pressed="false">`) {
		t.Errorf("second channel button missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="vv-image__element" src="/theme/lulu/asset/images/pay/alipay.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28">`) {
		t.Errorf("alipay fallback icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="vv-image__element" src="/theme/lulu/asset/images/pay/wechat.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28">`) {
		t.Errorf("weixin fallback icon missing:\n%s", got)
	}
	// Order form.
	if !strings.Contains(got, `<form class="recharge-page__form" data-mine-buy-form action="/user/buy" method="post">`) {
		t.Errorf("order form missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="price" value="100" data-mine-price>`) {
		t.Errorf("hidden price input missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="payment" value="alipay" data-mine-payment>`) {
		t.Errorf("hidden payment input missing:\n%s", got)
	}
	if !strings.Contains(got, "创建充值订单") {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="recharge-page__orders-link" href="/user/orders">`) ||
		!strings.Contains(got, "查看充值记录") {
		t.Errorf("orders link missing:\n%s", got)
	}
	// Card entry.
	if !strings.Contains(got, `也可使用充值卡：`) ||
		!strings.Contains(got, `<a href="https://card.example.test/buy" target="_blank" rel="noopener noreferrer">购买充值卡</a>`) ||
		!strings.Contains(got, `<a href="/user/cards">卡密兑换</a>`) {
		t.Errorf("card entry missing:\n%s", got)
	}
}

func TestRenderBuyDataAttributes(t *testing.T) {
	p := fullPage()
	got := render(t, p)

	for _, want := range []string{
		`data-min="1"`,
		`data-scale="100"`,
		`data-logged="1"`,
		`data-has-pay="1"`,
		`data-pay-disabled="0"`,
		`data-display-min="30"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("data attribute %q missing:\n%s", want, got)
		}
	}
}

func TestRenderBuyGuest(t *testing.T) {
	p := fullPage()
	p.IsLogin = false
	p.UserPoints = 0
	got := render(t, p)

	if !strings.Contains(got, `data-logged="0"`) {
		t.Errorf("guest data-logged missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>0</strong><small>金币</small>`) {
		t.Errorf("guest zero balance missing:\n%s", got)
	}
}

func TestRenderBuyTiersDefaultSelection(t *testing.T) {
	got := render(t, fullPage())

	// All six tiers with the default amount (100) pre-pressed.
	for _, want := range []string{
		`<button type="button" data-amount="30" aria-pressed="false">`,
		`<button type="button" data-amount="50" aria-pressed="false">`,
		`<button type="button" data-amount="100" aria-pressed="true">`,
		`<button type="button" data-amount="300" aria-pressed="false">`,
		`<button type="button" data-amount="500" aria-pressed="false">`,
		`<button type="button" data-amount="1000" aria-pressed="false">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("tier %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<strong data-mine-confirm>100</strong>`) {
		t.Errorf("confirmation amount missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="recharge-page__limits">单笔最低 30，最高 1000</p>`) {
		t.Errorf("limits line missing:\n%s", got)
	}
}

func TestRenderBuyMinFiltersTiers(t *testing.T) {
	p := fullPage()
	p.Min = 50
	got := render(t, p)

	if strings.Contains(got, `data-amount="30"`) {
		t.Errorf("tier below min must be filtered out:\n%s", got)
	}
	for _, want := range []string{`data-amount="50"`, `data-amount="100"`, `data-amount="1000"`} {
		if !strings.Contains(got, want) {
			t.Errorf("tier %q missing:\n%s", want, got)
		}
	}
}

func TestRenderBuyMinRaisesDefaultAmount(t *testing.T) {
	p := fullPage()
	p.Min = 150.5
	got := render(t, p)

	// Default amount is raised to min; no tier matches 150.5, so none pressed.
	if !strings.Contains(got, `data-min="150.5"`) {
		t.Errorf("fractional data-min missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong data-mine-confirm>150.5</strong>`) {
		t.Errorf("raised confirmation amount missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="price" value="150.5" data-mine-price>`) {
		t.Errorf("raised hidden price missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" data-amount="300" aria-pressed="false">`) {
		t.Errorf("tier 300 must remain unpressed:\n%s", got)
	}
}

func TestRenderBuyDisabledState(t *testing.T) {
	p := fullPage()
	p.PayEnabled = false
	got := render(t, p)

	if !strings.Contains(got, "支付功能已关闭") {
		t.Errorf("disabled copy missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="vv-page-state__title">支付功能已关闭</h2>`) {
		t.Errorf("disabled state title missing:\n%s", got)
	}
	if !strings.Contains(got, "如需充值，请联系站点管理员开启支付功能。已有金币仍可正常使用。") {
		t.Errorf("disabled state description missing:\n%s", got)
	}
	if !strings.Contains(got, `data-pay-disabled="1"`) {
		t.Errorf("data-pay-disabled must be 1 when disabled:\n%s", got)
	}
	// The recharge form and wallet links must be suppressed.
	if strings.Contains(got, `<form class="recharge-page__form"`) {
		t.Errorf("disabled page must not render the order form:\n%s", got)
	}
	if strings.Contains(got, "创建充值订单") {
		t.Errorf("disabled page must not render the submit button:\n%s", got)
	}
	if strings.Contains(got, `href="/user/upgrade"`) {
		t.Errorf("disabled page must not render the upgrade link:\n%s", got)
	}
	if strings.Contains(got, "选择金额与支付方式") {
		t.Errorf("disabled page must not render the enabled header copy:\n%s", got)
	}
}

func TestRenderBuyNoMethods(t *testing.T) {
	p := fullPage()
	p.Methods = nil
	got := render(t, p)

	if !strings.Contains(got, `<p class="recharge-page__empty" data-payment-none>暂无可用的支付方式</p>`) {
		t.Errorf("empty channels placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-has-pay="0"`) {
		t.Errorf("data-has-pay must be 0 with no methods:\n%s", got)
	}
	// Submit is disabled with no payment methods.
	if !strings.Contains(got, `<button class="recharge-page__primary" type="submit" data-mine-submit disabled aria-disabled="true" title="暂无可用的支付方式">`) {
		t.Errorf("disabled submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="payment" value="" data-mine-payment>`) {
		t.Errorf("empty payment input missing:\n%s", got)
	}
}

func TestRenderBuyNoCard(t *testing.T) {
	p := fullPage()
	p.Card = CardPay{}
	got := render(t, p)

	if strings.Contains(got, "也可使用充值卡") {
		t.Errorf("card entry must be omitted when disabled:\n%s", got)
	}
	if strings.Contains(got, "卡密兑换") {
		t.Errorf("card redemption link must be omitted when disabled:\n%s", got)
	}
}

func TestRenderBuyCustomChannelIcon(t *testing.T) {
	p := fullPage()
	p.Methods = []PayMethod{{Code: "epay", Name: "易支付", Icon: "https://cdn.example.test/epay.png"}}
	got := render(t, p)

	if !strings.Contains(got, `<img class="vv-image__element" src="https://cdn.example.test/epay.png" alt="" loading="eager" style="object-fit:contain" width="28" height="28">`) {
		t.Errorf("custom channel icon missing:\n%s", got)
	}
	if strings.Contains(got, `data-payment="alipay"`) {
		t.Errorf("only the configured channel must render:\n%s", got)
	}
}

func TestRenderBuyEscapesTextFields(t *testing.T) {
	p := Page{
		SiteName:   "噜噜 <视频>",
		PayEnabled: true,
		IsLogin:    true,
		UserPoints: 100,
		Min:        1,
		Scale:      100,
		Methods:    []PayMethod{{Code: "alipay", Name: `支付 <script>alert(1)</script> "标签"`}},
		Card:       CardPay{Enabled: true, URL: "https://card.example.test/buy?a=1&b=2"},
	}
	got := render(t, p)

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("raw markup in channel name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `支付 &lt;script&gt;alert(1)&lt;/script&gt; &#34;标签&#34;`) {
		t.Errorf("escaped channel name missing:\n%s", got)
	}
	if strings.Contains(got, "噜噜 <视频>") {
		t.Errorf("raw markup in site name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://card.example.test/buy?a=1&amp;b=2"`) {
		t.Errorf("ampersand in card URL not escaped:\n%s", got)
	}
}

func TestRenderBuyUnsafeCardURLScheme(t *testing.T) {
	p := fullPage()
	p.Card.URL = "javascript:alert(1)"
	got := render(t, p)

	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in the card link:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderBuyEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>钱包充值</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if strings.Contains(got, `<meta name="description"`) || strings.Contains(got, `<meta name="keywords"`) {
		t.Errorf("empty meta must be omitted:\n%s", got)
	}
	// PayEnabled zero value → disabled state, no form.
	if !strings.Contains(got, "支付功能已关闭") {
		t.Errorf("empty state must render the disabled branch:\n%s", got)
	}
	if strings.Contains(got, `<form class="recharge-page__form"`) {
		t.Errorf("empty state must not render the order form:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderBuyAdSlot(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `<section class="vv-ad-slot" data-slot-code="弹窗广告" data-size-preset="popup" data-aspect-ratio="0.75" aria-label="弹窗广告"></section>`) {
		t.Errorf("popup ad slot placeholder missing:\n%s", got)
	}
}

func TestDocTitle(t *testing.T) {
	if got, want := (Page{SiteName: "噜噜视频"}).DocTitle(), "钱包充值 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if got, want := (Page{}).DocTitle(), "钱包充值"; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
	if got, want := (Page{Title: "自定义"}).DocTitle(), "自定义"; got != want {
		t.Errorf("DocTitle() explicit = %q, want %q", got, want)
	}
}

func TestLangAttr(t *testing.T) {
	if got, want := (Page{}).LangAttr(), "zh-Hans"; got != want {
		t.Errorf("LangAttr() empty = %q, want %q", got, want)
	}
	if got, want := (Page{Lang: "en"}).LangAttr(), "en"; got != want {
		t.Errorf("LangAttr() = %q, want %q", got, want)
	}
}

func TestDefaultAmount(t *testing.T) {
	if got, want := (Page{Min: 1}).DefaultAmount(), 100.0; got != want {
		t.Errorf("DefaultAmount(min=1) = %v, want %v", got, want)
	}
	if got, want := (Page{Min: 100}).DefaultAmount(), 100.0; got != want {
		t.Errorf("DefaultAmount(min=100) = %v, want %v", got, want)
	}
	if got, want := (Page{Min: 200}).DefaultAmount(), 200.0; got != want {
		t.Errorf("DefaultAmount(min=200) = %v, want %v", got, want)
	}
	if got, want := (Page{Min: 150.5}).DefaultAmount(), 150.5; got != want {
		t.Errorf("DefaultAmount(min=150.5) = %v, want %v", got, want)
	}
}

func TestTiers(t *testing.T) {
	all := (Page{Min: 1}).Tiers()
	if len(all) != 6 {
		t.Fatalf("Tiers(min=1) len = %d, want 6", len(all))
	}
	if !all[2].Pressed || all[2].Amount != 100 {
		t.Errorf("tier 100 must be pressed by default, got %+v", all[2])
	}

	filtered := (Page{Min: 50}).Tiers()
	if len(filtered) != 5 {
		t.Fatalf("Tiers(min=50) len = %d, want 5", len(filtered))
	}
	if filtered[0].Amount != 50 {
		t.Errorf("Tiers(min=50)[0].Amount = %d, want 50", filtered[0].Amount)
	}

	// min above the largest tier → empty.
	if got := (Page{Min: 2000}).Tiers(); len(got) != 0 {
		t.Errorf("Tiers(min=2000) len = %d, want 0", len(got))
	}
}

func TestFirstPaymentCode(t *testing.T) {
	if got, want := (Page{Methods: []PayMethod{{Code: "alipay"}, {Code: "weixin"}}}).FirstPaymentCode(), "alipay"; got != want {
		t.Errorf("FirstPaymentCode() = %q, want %q", got, want)
	}
	if got, want := (Page{}).FirstPaymentCode(), ""; got != want {
		t.Errorf("FirstPaymentCode() empty = %q, want %q", got, want)
	}
}

func TestChannelIcon(t *testing.T) {
	if got, want := (PayMethod{Code: "alipay"}).ChannelIcon(), "/theme/lulu/asset/images/pay/alipay.png"; got != want {
		t.Errorf("alipay ChannelIcon() = %q, want %q", got, want)
	}
	if got, want := (PayMethod{Code: "weixin"}).ChannelIcon(), "/theme/lulu/asset/images/pay/wechat.png"; got != want {
		t.Errorf("weixin ChannelIcon() = %q, want %q", got, want)
	}
	if got, want := (PayMethod{Code: "epay", Icon: "https://cdn.example.test/e.png"}).ChannelIcon(), "https://cdn.example.test/e.png"; got != want {
		t.Errorf("custom ChannelIcon() = %q, want %q", got, want)
	}
	if got, want := (PayMethod{Code: "epay"}).ChannelIcon(), ""; got != want {
		t.Errorf("unknown ChannelIcon() = %q, want empty", got)
	}
}

func TestFormatYuan(t *testing.T) {
	for in, want := range map[float64]string{
		100:   "100",
		1:     "1",
		150.5: "150.5",
		30:    "30",
		1.8:   "1.8",
	} {
		if got := formatYuan(in); got != want {
			t.Errorf("formatYuan(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestBuyJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","description":"站点简介","keywords":"充值,钱包","lang":"zh-Hans","pay_enabled":true,"is_login":true,"user_points":5000,"min":1,"scale":100,"pay_types":[{"code":"alipay","name":"支付宝"},{"code":"weixin","name":"微信"}],"card":{"enabled":true,"url":"https://card.example.test/buy"}}`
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

func TestBuyJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{PayEnabled: true}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	// "card" is a value struct (like read.Purchase) so it always serializes as
	// {"enabled":false}; only its optional "url" is omitted.
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"lang"`, `"user_points"`, `"min"`, `"scale"`, `"pay_types"`, `"url"`, `"icon"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
