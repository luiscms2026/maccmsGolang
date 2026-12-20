package paymentweixin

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

// fullPage returns a populated payment page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName: "噜噜视频",
		Lang:     "zh-Hans",
		Payment: Payment{
			CodeURL:    "weixin://wxpay/bizpayurl?pr=ABC123xyz",
			TotalFee:   "10.00",
			OutTradeNo: "202612310001",
		},
	}
}

// TestRenderPaymentWeixinNoJSFirstScreen asserts the QR page is a standalone,
// JS-free first screen carrying the order summary, the QR placeholder and the
// two navigation links, with no canonical link (G08).
func TestRenderPaymentWeixinNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}

	if !strings.Contains(got, `<title>微信支付 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}

	// Order summary rows.
	if !strings.Contains(got, `<div class="pay-page__row"><span>订单编号</span><strong>202612310001</strong></div>`) {
		t.Errorf("order number row missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="pay-page__row"><span>订单金额</span><strong class="is-price">10.00 元</strong></div>`) {
		t.Errorf("order amount row missing:\n%s", got)
	}

	// QR placeholder with the code URL data attribute.
	if !strings.Contains(got, `data-code-url="weixin://wxpay/bizpayurl?pr=ABC123xyz"`) {
		t.Errorf("code-url data attribute missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<div id="weixin_qrcode" class="weixin-pay__qr" aria-label="微信支付二维码"></div>`) {
		t.Errorf("QR placeholder missing:\n%s", got)
	}

	// Copy and links.
	for _, want := range []string{
		"打开微信，扫码支付",
		"请使用微信扫描下方二维码完成支付",
		"支付完成后，金币将记入钱包。可在充值记录中核对订单状态。",
		`href="/user/buy"`,
		`href="/user/orders"`,
		"查看充值记录",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("copy/link %q missing:\n%s", want, got)
		}
	}

	// Page layout markers.
	if !strings.Contains(got, `class="vv-page-layout recharge-page weixin-pay" data-size="content" data-mac-payment-weixin`) {
		t.Errorf("page layout markers missing:\n%s", got)
	}
	// CSS links for the member/pay styles.
	if !strings.Contains(got, `href="/theme/lulu/asset/css/lulu-mine.css?v=1794762903"`) {
		t.Errorf("lulu-mine.css link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/theme/lulu/asset/css/lulu-user-pay.css?v=1794743000"`) {
		t.Errorf("lulu-user-pay.css link missing:\n%s", got)
	}
}

// TestRenderPaymentWeixinEmptyState asserts a zero-value payment envelope still
// renders a well-formed page without panicking: empty rows, empty data-code-url
// and an empty QR placeholder.
func TestRenderPaymentWeixinEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("empty-state output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<title>微信支付 - 噜噜视频</title>`) {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-code-url=""`) {
		t.Errorf("empty code URL must render an empty data-code-url attribute:\n%s", got)
	}
	if !strings.Contains(got, `<div class="pay-page__row"><span>订单编号</span><strong></strong></div>`) {
		t.Errorf("empty order number row missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="pay-page__row"><span>订单金额</span><strong class="is-price"> 元</strong></div>`) {
		t.Errorf("empty amount row missing:\n%s", got)
	}
}

// TestRenderPaymentWeixinEscaping asserts the payment envelope is contextually
// escaped: the code URL in the data attribute, the order code and amount in
// text context. Markup and attribute-breaking characters must never pass
// through raw.
func TestRenderPaymentWeixinEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 & "视频"`,
		Payment: Payment{
			CodeURL:    `weixin://wxpay/bizpayurl?pr=a&b="c"`,
			TotalFee:   `<b>10.00</b>`,
			OutTradeNo: `订单<script>alert(1)</script>`,
		},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("payment data injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>10.00</b>") {
		t.Errorf("amount markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;10.00&lt;/b&gt; 元`) {
		t.Errorf("amount was not text-escaped:\n%s", got)
	}
	if !strings.Contains(got, `订单&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("order code was not text-escaped:\n%s", got)
	}
	// The code URL is a data attribute: & must be attribute-escaped, and the
	// (invalid-in-URL) quote is URL-encoded. The weixin: scheme must survive.
	if !strings.Contains(got, `data-code-url="weixin://wxpay/bizpayurl?pr=a&amp;b=%22c%22"`) {
		t.Errorf("code URL was not attribute-escaped:\n%s", got)
	}
	if strings.Contains(got, `pr=a&b="c"`) {
		t.Errorf("code URL was emitted raw in attribute context:\n%s", got)
	}
	// SiteName in the <title> must be escaped too.
	if !strings.Contains(got, `<title>微信支付 - 噜噜 &amp; &#34;视频&#34;</title>`) {
		t.Errorf("escaped title missing:\n%s", got)
	}
}

// TestNoCanonicalAcrossStates asserts the render entry is structurally unable
// to emit a canonical link, including the empty state (G08).
func TestNoCanonicalAcrossStates(t *testing.T) {
	for name, got := range map[string]string{
		"full":  render(t, fullPage()),
		"empty": render(t, Page{SiteName: "噜噜视频"}),
	} {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s page emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestDocTitleFallback locks the document-title composition: an explicit Title
// wins, otherwise "微信支付 - {SiteName}", otherwise "微信支付".
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{SiteName: "噜噜视频"}, "微信支付 - 噜噜视频"},
		{"explicit", Page{SiteName: "噜噜视频", Title: "扫码支付"}, "扫码支付"},
		{"no-site", Page{}, "微信支付"},
	}
	for _, tc := range cases {
		if got := tc.p.DocTitle(); got != tc.want {
			t.Errorf("%s: DocTitle = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestLangAttrDefault locks the html lang fallback.
func TestLangAttrDefault(t *testing.T) {
	if got := (Page{}).LangAttr(); got != "zh-Hans" {
		t.Errorf("default LangAttr = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "en"}).LangAttr(); got != "en" {
		t.Errorf("explicit LangAttr = %q, want en", got)
	}
}

// TestPageJSONContract locks the wire shape of the payment envelope the
// internal page API must produce: exact field names, declaration order and
// omitempty behaviour.
func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","lang":"zh-Hans","payment":{"code_url":"weixin://wxpay/bizpayurl?pr=ABC123xyz","total_fee":"10.00","out_trade_no":"202612310001"}}`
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

// TestEmptyPageJSONOmitsPaymentFields asserts the zero-value envelope carries
// no payment sub-fields (they are optional and only present when the unwired
// gopay flow populated them).
func TestEmptyPageJSONOmitsPaymentFields(t *testing.T) {
	b, err := json.Marshal(Page{SiteName: "噜噜视频"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "code_url") || strings.Contains(string(b), "total_fee") || strings.Contains(string(b), "out_trade_no") {
		t.Errorf("empty payment must omit all sub-fields:\n%s", b)
	}
}
