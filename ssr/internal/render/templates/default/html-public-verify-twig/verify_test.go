package publicverify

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

func assertCaptchaScript(t *testing.T, name, html string) {
	t.Helper()
	if !strings.Contains(html, "window.fetch('/api/captcha'") {
		t.Errorf("%s missing the captcha IIFE (fetch /api/captcha):\n%s", name, html)
	}
	// The only <script> must be the captcha IIFE; an attribute-injected script
	// must never appear.
	if strings.Contains(html, `"><script`) || strings.Contains(html, `<script>alert`) {
		t.Errorf("%s leaked an injected <script>:\n%s", name, html)
	}
}

// TestRenderNoJSFirstScreen locks the default theme verify-wall first screen:
// a standalone document whose <title>, noindex,nofollow robots meta, panel
// heading/subtext, 验证码 img/input/button, hidden error tip and the
// data-verify-type/data-verify-cookie + data-lang/data-alt/data-title/
// data-placeholder i18n attributes are server-rendered and escaped, with no
// <script> and no external beacon.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang:         "zh-Hans",
		SiteName:     `测试<站点> & "名字"`,
		VerifyType:   "search",
		VerifyCookie: "mac_verify_search",
		Texts: Texts{
			TitlePrefix:  `安全验证<自定义> & "标题"`,
			Heading:      `安全<验证> & "标题"`,
			Subtext:      `请输入<验证码> & "继续"`,
			CaptchaAlt:   `验证码<图> & "alt"`,
			CaptchaTitle: `看不清<换图> & "title"`,
			Placeholder:  `请输入<您的> & "验证码"`,
			SubmitLabel:  `提交<按钮> & "btn"`,
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertCaptchaScript(t, "verify", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("noindex,nofollow robots meta missing (v11 hard-codes it):\n%s", got)
	}

	// The document <title> is title_verify - site.name, both escaped.
	if !strings.Contains(got, `<title>安全验证&lt;自定义&gt; &amp; &#34;标题&#34; - 测试&lt;站点&gt; &amp; &#34;名字&#34;</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}

	// v11 VerifyWall::page() contract: data-verify-type / data-verify-cookie.
	if !strings.Contains(got, `data-verify-type="search"`) {
		t.Errorf("data-verify-type attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-verify-cookie="mac_verify_search"`) {
		t.Errorf("data-verify-cookie attribute missing:\n%s", got)
	}

	// Server-rendered heading/subtext with the data-lang i18n keys.
	if !strings.Contains(got, `<div class="msg_jump_tit" data-lang="string_safe_verify"><span data-lang="string_safe_verify">安全&lt;验证&gt; &amp; &#34;标题&#34;</span></div>`) {
		t.Errorf("escaped heading with data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="text" data-lang="string_safe_verify_sub"><span data-lang="string_safe_verify_sub">请输入&lt;验证码&gt; &amp; &#34;继续&#34;</span></div>`) {
		t.Errorf("escaped subtext with data-lang missing:\n%s", got)
	}

	// 验证码 img: no static src, escaped alt/title, i18n data-alt/data-title.
	if !strings.Contains(got, `<img id="verify_img" class="mac_verify_img" alt="验证码&lt;图&gt; &amp; &#34;alt&#34;" data-alt="user_yanzhengma" title="看不清&lt;换图&gt; &amp; &#34;title&#34;" data-title="string_pinglun_kan"`) {
		t.Errorf("escaped 验证码 img (alt/title + data-alt/data-title) missing:\n%s", got)
	}
	// The v11 img carries no src until the captcha is fetched client-side.
	if strings.Contains(got, `<img id="verify_img" src=`) {
		t.Errorf("验证码 img must not have a static src (v11 fills it via GET /api/captcha):\n%s", got)
	}

	// 验证码 input + 提交 button.
	if !strings.Contains(got, `<input type="text" id="verify_code" name="verify" class="mac_input" maxlength="10" autocomplete="off" placeholder="请输入&lt;您的&gt; &amp; &#34;验证码&#34;" data-placeholder="user_place_yanzm"`) {
		t.Errorf("escaped 验证码 input (placeholder + data-placeholder) missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit" id="verify_submit" class="mac_btn" data-lang="string_tj">提交&lt;按钮&gt; &amp; &#34;btn&#34;</button>`) {
		t.Errorf("escaped 提交 button with data-lang missing:\n%s", got)
	}

	// The form keeps v11's inert onsubmit guard (no executable fetch logic).
	if !strings.Contains(got, `<form id="verify_form" class="mac_verify_form" action="" onsubmit="return false">`) {
		t.Errorf("verify form shell (action + inert onsubmit) missing:\n%s", got)
	}
	// Hidden error tip stays server-rendered and hidden.
	if !strings.Contains(got, `<div id="verify_tip" class="mac_verify_tip" style="color:#e33;margin-top:8px;display:none"></div>`) {
		t.Errorf("hidden verify tip missing:\n%s", got)
	}

	// Raw markup must never leak through.
	if strings.Contains(got, "<b>") || strings.Contains(got, "安全<验证>") || strings.Contains(got, "测试<站点>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderEscapesTypeCookie locks that the dynamic data-verify-type and
// data-verify-cookie attributes escape the v11 verify payload, so a malicious
// type/cookie can never break out of the attribute and inject a <script>.
func TestRenderEscapesTypeCookie(t *testing.T) {
	got := render(t, Page{
		VerifyType:   `"><script>alert(1)</script>`,
		VerifyCookie: `x" onmouseover="alert(2)`,
	})

	assertCaptchaScript(t, "escaped type/cookie", got)
	if strings.Contains(got, `"><script>`) || strings.Contains(got, `<script>alert`) {
		t.Errorf("attribute injection leaked raw <script>:\n%s", got)
	}
	if !strings.Contains(got, `data-verify-type="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Errorf("data-verify-type was not escaped in place:\n%s", got)
	}
	if !strings.Contains(got, `data-verify-cookie="x&#34; onmouseover=&#34;alert(2)"`) {
		t.Errorf("data-verify-cookie was not escaped in place:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty verify wall: a
// zero-valued Page renders the zh-Hans defaults and the default <html
// lang>="zh-Hans", still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>安全验证 - </title>`) {
		t.Errorf("empty page must render the title_verify - site.name shape:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_safe_verify">安全验证</span>`) {
		t.Errorf("empty page must default the heading to 安全验证:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_safe_verify_sub">请输入下方验证码后继续访问</span>`) {
		t.Errorf("empty page must default the subtext:\n%s", got)
	}
	if !strings.Contains(got, `alt="验证码"`) {
		t.Errorf("empty page must default the 验证码 alt:\n%s", got)
	}
	if !strings.Contains(got, `title="看不清楚? 换一张！"`) {
		t.Errorf("empty page must default the 验证码 title:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="请输入您的验证码"`) {
		t.Errorf("empty page must default the placeholder:\n%s", got)
	}
	if !strings.Contains(got, `>提交</button>`) {
		t.Errorf("empty page must default the 提交 button:\n%s", got)
	}
	// Empty verify type falls back to CookiePrefix + "" = "mac_verify_".
	if !strings.Contains(got, `data-verify-cookie="mac_verify_"`) {
		t.Errorf("empty page must default data-verify-cookie to mac_verify_:\n%s", got)
	}
	assertCaptchaScript(t, "empty verify", got)
}

// TestRenderLangFallback locks the LangValue fallback: an explicit Lang wins,
// otherwise zh-Hans.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{Lang: "en"})
	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("explicit lang must be honoured:\n%s", got)
	}
}

// TestFallbackMethods lock the render-side fallback helpers: empty fields fall
// back to the zh-Hans defaults, non-empty fields pass through. The document
// title derives from TitlePrefix (title_verify), never the heading.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := (Page{}).DocTitle(); got != "安全验证 - " {
		t.Errorf("DocTitle() = %q, want 安全验证 - ", got)
	}
	if got := (Page{}).HeadingOr(); got != "安全验证" {
		t.Errorf("HeadingOr() = %q, want 安全验证", got)
	}
	if got := (Page{}).SubtextOr(); got != "请输入下方验证码后继续访问" {
		t.Errorf("SubtextOr() = %q", got)
	}
	if got := (Page{}).CaptchaAltOr(); got != "验证码" {
		t.Errorf("CaptchaAltOr() = %q, want 验证码", got)
	}
	if got := (Page{}).CaptchaTitleOr(); got != "看不清楚? 换一张！" {
		t.Errorf("CaptchaTitleOr() = %q", got)
	}
	if got := (Page{}).PlaceholderOr(); got != "请输入您的验证码" {
		t.Errorf("PlaceholderOr() = %q", got)
	}
	if got := (Page{}).SubmitLabelOr(); got != "提交" {
		t.Errorf("SubmitLabelOr() = %q, want 提交", got)
	}
	if got := (Page{}).CookieName(); got != "mac_verify_" {
		t.Errorf("CookieName() = %q, want mac_verify_", got)
	}

	p := Page{
		SiteName: "站点",
		Texts: Texts{
			TitlePrefix: "T", Heading: "H", Subtext: "S", CaptchaAlt: "A",
			CaptchaTitle: "C", Placeholder: "P", SubmitLabel: "L",
		},
	}
	if p.DocTitle() != "T - 站点" {
		t.Errorf("DocTitle() = %q, want T - 站点", p.DocTitle())
	}
	if p.HeadingOr() != "H" || p.SubtextOr() != "S" || p.CaptchaAltOr() != "A" ||
		p.CaptchaTitleOr() != "C" || p.PlaceholderOr() != "P" || p.SubmitLabelOr() != "L" {
		t.Errorf("non-empty texts must pass through: %+v", p)
	}

	// The title prefix is independent of the heading: a custom heading must
	// not leak into the document title (v11 title is title_verify only).
	got := render(t, Page{SiteName: "站点", Texts: Texts{Heading: "自定义标题"}})
	if !strings.Contains(got, `<title>安全验证 - 站点</title>`) {
		t.Errorf("title must use title_verify, not the heading:\n%s", got)
	}
}

// TestCookieNameDefault locks the v11 VerifyWall::COOKIE_PREFIX fallback: an
// explicit VerifyCookie wins, otherwise mac_verify_<type>.
func TestCookieNameDefault(t *testing.T) {
	if got := (Page{VerifyType: "show"}).CookieName(); got != "mac_verify_show" {
		t.Errorf("CookieName(show) = %q, want mac_verify_show", got)
	}
	if got := (Page{VerifyType: "search", VerifyCookie: "custom"}).CookieName(); got != "custom" {
		t.Errorf("CookieName(explicit) = %q, want custom", got)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("verify.html"), the value the shared renderer must dispatch to
// once the embed glob includes templates/default/html-public-verify-twig/*.
func TestTemplateNames(t *testing.T) {
	if verifyTmpl.Lookup("verify.html") == nil {
		t.Errorf("Lookup(verify.html) is nil")
	}
}

// TestRenderNoExternalBeacon locks the 差异单列 divergence: the v11
// global_iframe.twig third-party analytics iframe is intentionally not
// reproduced, so the first screen emits no iframe and no external URL.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{})
	if strings.Contains(strings.ToLower(got), "<iframe") {
		t.Errorf("third-party analytics iframe must not be emitted:\n%s", got)
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") {
		t.Errorf("external analytics URL must not be emitted:\n%s", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the verify wall must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:     "站点",
		Lang:         "zh-Hans",
		VerifyType:   "search",
		VerifyCookie: "mac_verify_search",
		Texts: Texts{
			TitlePrefix: "安全验证", Heading: "安全验证", Subtext: "请输入下方验证码后继续访问",
			CaptchaAlt: "验证码", CaptchaTitle: "看不清楚? 换一张！",
			Placeholder: "请输入您的验证码", SubmitLabel: "提交",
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

// TestTextsJSONKeys locks the Texts wire keys: they must match the v11 theme
// language-pack keys verbatim (title_verify / string_safe_verify /
// string_safe_verify_sub / user_yanzhengma / string_pinglun_kan /
// user_place_yanzm / string_tj) so the integrator can map a per-language text
// map directly.
func TestTextsJSONKeys(t *testing.T) {
	b, err := json.Marshal(Texts{
		TitlePrefix: "t", Heading: "h", Subtext: "s", CaptchaAlt: "a",
		CaptchaTitle: "c", Placeholder: "p", SubmitLabel: "l",
	})
	if err != nil {
		t.Fatalf("marshal Texts: %v", err)
	}
	want := `{"title_verify":"t","string_safe_verify":"h","string_safe_verify_sub":"s","user_yanzhengma":"a","string_pinglun_kan":"c","user_place_yanzm":"p","string_tj":"l"}`
	if string(b) != want {
		t.Errorf("Texts JSON keys diverge from v11 language-pack keys:\n got: %s\nwant: %s", b, want)
	}
}
