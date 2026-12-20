package publicjump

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

func boolPtr(b bool) *bool { return &b }

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

// TestRenderPopedomGate locks the VIP-gate branch (the only real caller,
// AssertsPopedom, sets is_popedom=true): the lulu-popedom-page shell, the
// lulu-gate--page status gate, the crownSolid badge + member-only eyebrow, the
// id="lulu-popedom-title" heading, the popedom hint and the full CTA row
// (primary /user/upgrade + /user/buy + guest /user/login + back link) are all
// server-rendered, correctly attributed and escaped.
func TestRenderPopedomGate(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜站",
		IsPopedom: true,
		IsGuest:   true,
		URL:       "/user/upgrade",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "jump", got)

	for _, want := range []string{
		`<html lang="zh-Hans">`,
		`<title>请开通会员查看本内容 - 噜噜站</title>`,
		`<section class="lulu-popedom-page" aria-labelledby="lulu-popedom-title">`,
		`<div class="lulu-gate lulu-gate--page" role="status">`,
		`<div class="lulu-gate__aura" aria-hidden="true"></div>`,
		`<span class="lulu-gate__icon lulu-gate__icon--vip" aria-hidden="true">`,
		`<span class="lulu-gate__eyebrow">会员专享</span>`,
		`<h1 class="lulu-gate__title" id="lulu-popedom-title">请开通会员查看本内容</h1>`,
		`<p class="lulu-gate__hint">开通或升级会员后即可解锁完整浏览与观看权限</p>`,
		`<a class="lulu-gate__cta-primary" href="/user/upgrade"><span>立即开通会员</span></a>`,
		`<div class="lulu-gate__sub-actions">`,
		`<a class="lulu-gate__cta-secondary" href="/user/buy">去充值</a>`,
		`<a class="lulu-gate__cta-secondary" href="/user/login">请先登录</a>`,
		`<a class="lulu-gate__back-link" href="javascript:history.back();">`,
		`<span>返回</span></a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("popedom gate markup missing %q:\n%s", want, got)
		}
	}

	// The crownSolid (size 30, stroke 0) and chevronL (size 14) inline SVGs are
	// reproduced verbatim from v11 widget/icon.twig.
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="30" height="30" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="0" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">`) {
		t.Errorf("crownSolid badge svg missing:\n%s", got)
	}
	if !strings.Contains(got, `<path fill="currentColor" stroke="none" d="M12 2.25 8.8 7.1 3.25 5 4.9 16.5h14.2l1.65-11.5-5.55 2.1L12 2.25z"/>`) {
		t.Errorf("crownSolid crown path missing:\n%s", got)
	}
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>`) {
		t.Errorf("chevronL back svg missing:\n%s", got)
	}
}

// TestRenderNoExternalBeacon locks the divergence: the v11 base shell's
// third-party analytics iframe and any external request are not reproduced, so
// the gate emits no iframe and no external analytics URL.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{IsPopedom: true})
	if strings.Contains(strings.ToLower(got), "<iframe") {
		t.Errorf("third-party analytics iframe must not be emitted:\n%s", got)
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") {
		t.Errorf("external analytics URL must not be emitted:\n%s", got)
	}
	assertNoScript(t, "jump beacon", got)
}

// TestRenderNoticeBranch locks the non-popedom branch (the defensive fallback
// v11 also encodes): with is_popedom=false and an explicit Title/Msg the
// heading is the title and the hint is the msg, with no member-only eyebrow.
func TestRenderNoticeBranch(t *testing.T) {
	got := render(t, Page{
		Title:   "访问受限",
		Msg:     "该内容需要登录后访问",
		IsGuest: true,
	})

	if !strings.Contains(got, `<title>访问受限</title>`) {
		t.Errorf("notice title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="lulu-gate__title" id="lulu-popedom-title">访问受限</h1>`) {
		t.Errorf("notice heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">该内容需要登录后访问</p>`) {
		t.Errorf("notice msg missing:\n%s", got)
	}
	if strings.Contains(got, `lulu-gate__eyebrow`) {
		t.Errorf("member-only eyebrow must not render in the notice branch:\n%s", got)
	}
	assertNoScript(t, "notice branch", got)
}

// TestRenderEmptyState locks the zero-value page: it renders the non-popedom
// notice fallback (title 提示, hint 会员专享), the default zh-Hans strings, the
// default /user/upgrade CTA and the always-present back link, without
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>提示</title>`) {
		t.Errorf("empty page must default the title stem to 提示:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="lulu-gate__title" id="lulu-popedom-title">提示</h1>`) {
		t.Errorf("empty page must render the 提示 heading:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">会员专享</p>`) {
		t.Errorf("empty page must render the 会员专享 hint:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-gate__cta-primary" href="/user/upgrade"><span>立即开通会员</span></a>`) {
		t.Errorf("empty page must render the default /user/upgrade CTA:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-gate__cta-secondary" href="/user/buy">去充值</a>`) {
		t.Errorf("empty page must render the /user/buy secondary CTA:\n%s", got)
	}
	if strings.Contains(got, `lulu-gate__eyebrow`) {
		t.Errorf("empty page must not render the member-only eyebrow:\n%s", got)
	}
	assertNoScript(t, "empty jump", got)
}

// TestRenderPayDisabledGuest locks the pay_enabled=false + guest branch: a
// single primary CTA to /user/login and no sub-actions row.
func TestRenderPayDisabledGuest(t *testing.T) {
	got := render(t, Page{
		IsPopedom:  true,
		PayEnabled: boolPtr(false),
		IsGuest:    true,
	})

	if !strings.Contains(got, `<a class="lulu-gate__cta-primary" href="/user/login">请先登录</a>`) {
		t.Errorf("pay-disabled guest must render the /user/login CTA:\n%s", got)
	}
	if strings.Contains(got, `lulu-gate__sub-actions`) {
		t.Errorf("pay-disabled guest must not render the sub-actions row:\n%s", got)
	}
	if strings.Contains(got, `href="/user/upgrade"`) {
		t.Errorf("pay-disabled guest must not render the /user/upgrade CTA:\n%s", got)
	}
	assertNoScript(t, "pay-disabled guest", got)
}

// TestRenderPayDisabledMember locks the pay_enabled=false + member branch: no
// primary CTA and no sub-actions row, only the back link.
func TestRenderPayDisabledMember(t *testing.T) {
	got := render(t, Page{
		IsPopedom:  true,
		PayEnabled: boolPtr(false),
		IsGuest:    false,
	})

	if strings.Contains(got, `lulu-gate__cta-primary`) || strings.Contains(got, `lulu-gate__sub-actions`) {
		t.Errorf("pay-disabled member must render no CTA row:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-gate__back-link" href="javascript:history.back();">`) {
		t.Errorf("back link must always render:\n%s", got)
	}
	assertNoScript(t, "pay-disabled member", got)
}

// TestRenderGuestDefaultPayEnabled locks the member (non-guest) view with
// pay_enabled defaulting to true: the sub-actions row omits the /user/login
// secondary CTA but keeps /user/buy.
func TestRenderGuestDefaultPayEnabled(t *testing.T) {
	got := render(t, Page{IsPopedom: true, IsGuest: false})

	if !strings.Contains(got, `<a class="lulu-gate__cta-secondary" href="/user/buy">去充值</a>`) {
		t.Errorf("member sub-actions must keep /user/buy:\n%s", got)
	}
	if strings.Contains(got, `<a class="lulu-gate__cta-secondary" href="/user/login">请先登录</a>`) {
		t.Errorf("member sub-actions must omit /user/login:\n%s", got)
	}
	assertNoScript(t, "member default pay", got)
}

// TestRenderEscaping locks the contextual escaping of every dynamic text field
// (title, msg, hint, texts, site name): raw markup must never leak through.
func TestRenderEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  `站<点> & "名"`,
		IsPopedom: true,
		Texts: Texts{
			PopedomVipTitle: `会员<专享> & "标题"`,
			PopedomVipHint:  `开通<会员> & "提示"`,
			PopedomVipCTA:   `立即<开通> & "按钮"`,
			CardVipOnly:     `专<享> & "眉"`,
			UnlockRecharge:  `去<充值> & "购"`,
			LoginRequired:   `请<登录> & "录"`,
			PageBack:        `返<回> & "退"`,
		},
	})

	if !strings.Contains(got, `<title>会员&lt;专享&gt; &amp; &#34;标题&#34; - 站&lt;点&gt; &amp; &#34;名&#34;</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-gate__eyebrow">专&lt;享&gt; &amp; &#34;眉&#34;</span>`) {
		t.Errorf("escaped eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="lulu-gate__title" id="lulu-popedom-title">会员&lt;专享&gt; &amp; &#34;标题&#34;</h1>`) {
		t.Errorf("escaped heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">开通&lt;会员&gt; &amp; &#34;提示&#34;</p>`) {
		t.Errorf("escaped hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>立即&lt;开通&gt; &amp; &#34;按钮&#34;</span>`) {
		t.Errorf("escaped primary CTA text missing:\n%s", got)
	}
	if !strings.Contains(got, `>去&lt;充值&gt; &amp; &#34;购&#34;</a>`) {
		t.Errorf("escaped /user/buy CTA text missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>返&lt;回&gt; &amp; &#34;退&#34;</span></a>`) {
		t.Errorf("escaped back-link text missing:\n%s", got)
	}
	// Raw markup must never leak through.
	if strings.Contains(got, "会员<专享>") || strings.Contains(got, "开通<会员>") || strings.Contains(got, "<b>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderNoticeEscaping locks the escaping of the non-popedom title/msg.
func TestRenderNoticeEscaping(t *testing.T) {
	got := render(t, Page{Title: `限<制> & "题"`, Msg: `消<息> & "文"`})
	if !strings.Contains(got, `<h1 class="lulu-gate__title" id="lulu-popedom-title">限&lt;制&gt; &amp; &#34;题&#34;</h1>`) {
		t.Errorf("escaped notice heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">消&lt;息&gt; &amp; &#34;文&#34;</p>`) {
		t.Errorf("escaped notice msg missing:\n%s", got)
	}
	if strings.Contains(got, "限<制>") || strings.Contains(got, "消<息>") {
		t.Errorf("notice raw markup was not escaped:\n%s", got)
	}
}

// TestRenderURLEscaping locks the CTA URL behaviour: a safe URL is passed
// through with contextual escaping (ampersand escaped), and an unsafe
// javascript: scheme is neutralized to #ZgotmplZ. The trusted literal back
// link stays verbatim.
func TestRenderURLEscaping(t *testing.T) {
	got := render(t, Page{IsPopedom: true, URL: "/user/upgrade?plan=vip&src=gate"})
	if !strings.Contains(got, `href="/user/upgrade?plan=vip&amp;src=gate"`) {
		t.Errorf("ampersand in CTA href not escaped:\n%s", got)
	}

	got = render(t, Page{IsPopedom: true, URL: "javascript:alert(1)"})
	if strings.Contains(got, "javascript:alert") {
		t.Errorf("unsafe URL scheme was emitted verbatim in the CTA:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe CTA URL scheme not neutralized:\n%s", got)
	}
	// The back link's fixed v11 literal is unaffected by URL-field escaping.
	if !strings.Contains(got, `href="javascript:history.back();"`) {
		t.Errorf("trusted literal back link missing after URL neutralization:\n%s", got)
	}
}

// TestRenderLangFallback locks the LangOr fallback: explicit Lang wins,
// otherwise zh-Hans.
func TestRenderLangFallback(t *testing.T) {
	if got := render(t, Page{Lang: "en"}); !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("explicit lang must be honoured:\n%s", got)
	}
	if got := render(t, Page{}); !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty lang must default to zh-Hans:\n%s", got)
	}
}

// TestRenderSEOHead locks the optional SEO head fields: description, keywords,
// canonical, robots and hreflang alternates render only when non-empty.
func TestRenderSEOHead(t *testing.T) {
	got := render(t, Page{
		Description: "会员门禁页",
		Keywords:    "会员,开通",
		Canonical:   "/vod/type/id/1.html",
		Robots:      "noindex",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/vod/type/id/1.html"}},
	})
	for _, want := range []string{
		`<meta name="description" content="会员门禁页">`,
		`<meta name="keywords" content="会员,开通">`,
		`<link rel="canonical" href="/vod/type/id/1.html">`,
		`<meta name="robots" content="noindex">`,
		`<link rel="alternate" hreflang="en" href="/en/vod/type/id/1.html">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SEO head missing %q:\n%s", want, got)
		}
	}

	// Empty page renders no robots meta (v11 lulu gate never overrides it).
	empty := render(t, Page{})
	if strings.Contains(empty, `<meta name="robots"`) {
		t.Errorf("empty page must not render a robots meta:\n%s", empty)
	}
}

// TestFallbackMethods locks the render-side fallback helpers: empty fields fall
// back to the zh-Hans defaults, non-empty fields pass through.
func TestFallbackMethods(t *testing.T) {
	z := Page{}
	if got := z.LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr() = %q, want zh-Hans", got)
	}
	if got := z.PageTitle(); got != "提示" {
		t.Errorf("PageTitle() = %q, want 提示", got)
	}
	if got := z.DocumentTitle(); got != "提示" {
		t.Errorf("DocumentTitle() = %q, want 提示", got)
	}
	if got := z.Hint(); got != "会员专享" {
		t.Errorf("Hint() = %q, want 会员专享", got)
	}
	if got := z.PayEnabledValue(); got != true {
		t.Errorf("PayEnabledValue() = %v, want true", got)
	}
	if got := z.CTAHref(); got != "/user/upgrade" {
		t.Errorf("CTAHref() = %q, want /user/upgrade", got)
	}
	if got := z.PopedomVipTitle(); got != "请开通会员查看本内容" {
		t.Errorf("PopedomVipTitle() = %q", got)
	}
	if got := z.PopedomVipHint(); got != "开通或升级会员后即可解锁完整浏览与观看权限" {
		t.Errorf("PopedomVipHint() = %q", got)
	}
	if got := z.PopedomVipCTA(); got != "立即开通会员" {
		t.Errorf("PopedomVipCTA() = %q", got)
	}
	if got := z.CardVipOnly(); got != "会员专享" {
		t.Errorf("CardVipOnly() = %q", got)
	}
	if got := z.PtNotice(); got != "提示" {
		t.Errorf("PtNotice() = %q", got)
	}
	if got := z.UnlockRecharge(); got != "去充值" {
		t.Errorf("UnlockRecharge() = %q", got)
	}
	if got := z.LoginRequired(); got != "请先登录" {
		t.Errorf("LoginRequired() = %q", got)
	}
	if got := z.PageBack(); got != "返回" {
		t.Errorf("PageBack() = %q", got)
	}

	// IsPopedom switches the heading/hint to the VIP texts.
	v := Page{IsPopedom: true, SiteName: "S"}
	if got := v.PageTitle(); got != "请开通会员查看本内容" {
		t.Errorf("popedom PageTitle() = %q", got)
	}
	if got := v.Hint(); got != "开通或升级会员后即可解锁完整浏览与观看权限" {
		t.Errorf("popedom Hint() = %q", got)
	}
	if got := v.DocumentTitle(); got != "请开通会员查看本内容 - S" {
		t.Errorf("popedom DocumentTitle() = %q", got)
	}

	// Non-popedom Title wins over pt_notice.
	if got := (Page{Title: "T"}).PageTitle(); got != "T" {
		t.Errorf("PageTitle() with Title = %q, want T", got)
	}
	// Non-popedom Msg wins over card_vip_only.
	if got := (Page{Msg: "M"}).Hint(); got != "M" {
		t.Errorf("Hint() with Msg = %q, want M", got)
	}
	// Explicit URL wins over the default CTA href.
	if got := (Page{URL: "/x"}).CTAHref(); got != "/x" {
		t.Errorf("CTAHref() with URL = %q, want /x", got)
	}
	// Explicit false pay_enabled wins.
	if got := (Page{PayEnabled: boolPtr(false)}).PayEnabledValue(); got != false {
		t.Errorf("PayEnabledValue() with false = %v, want false", got)
	}
	// Non-empty texts pass through.
	p := Page{Texts: Texts{
		PopedomVipTitle: "T", PopedomVipHint: "H", PopedomVipCTA: "C",
		CardVipOnly: "V", PtNotice: "N", UnlockRecharge: "U",
		LoginRequired: "L", PageBack: "B",
	}}
	if p.PopedomVipTitle() != "T" || p.PopedomVipHint() != "H" || p.PopedomVipCTA() != "C" ||
		p.CardVipOnly() != "V" || p.PtNotice() != "N" || p.UnlockRecharge() != "U" ||
		p.LoginRequired() != "L" || p.PageBack() != "B" {
		t.Errorf("non-empty texts must pass through: %+v", p)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("jump.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/lulu/html-public-jump-twig/*.
func TestTemplateNames(t *testing.T) {
	if jumpTmpl.Lookup("jump.html") == nil {
		t.Errorf("Lookup(jump.html) is nil")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:   "噜噜站",
		Lang:       "zh-Hans",
		Canonical:  "/vod/type/id/1.html",
		IsPopedom:  true,
		PayEnabled: boolPtr(true),
		IsGuest:    true,
		Title:      "访问受限",
		Msg:        "您没有权限访问此数据，请升级会员",
		URL:        "/user/upgrade",
		Texts: Texts{
			PopedomVipTitle: "请开通会员查看本内容",
			PopedomVipHint:  "开通或升级会员后即可解锁完整浏览与观看权限",
			PopedomVipCTA:   "立即开通会员",
			CardVipOnly:     "会员专享",
			PtNotice:        "提示",
			UnlockRecharge:  "去充值",
			LoginRequired:   "请先登录",
			PageBack:        "返回",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTextsJSONKeys locks the Texts wire keys: they must match the v11 i18n.twig
// macro keys (popedom_vip_title / popedom_vip_hint / popedom_vip_cta /
// card_vip_only / pt_notice / unlock_recharge / login_required / page_back) so
// the integrator can map the language pack directly.
func TestTextsJSONKeys(t *testing.T) {
	b, err := json.Marshal(Texts{
		PopedomVipTitle: "t", PopedomVipHint: "h", PopedomVipCTA: "c",
		CardVipOnly: "v", PtNotice: "n", UnlockRecharge: "u",
		LoginRequired: "l", PageBack: "b",
	})
	if err != nil {
		t.Fatalf("marshal Texts: %v", err)
	}
	const want = `{"popedom_vip_title":"t","popedom_vip_hint":"h","popedom_vip_cta":"c","card_vip_only":"v","pt_notice":"n","unlock_recharge":"u","login_required":"l","page_back":"b"}`
	if string(b) != want {
		t.Errorf("Texts JSON keys diverge from v11 i18n.twig keys:\n got: %s\nwant: %s", b, want)
	}
}
