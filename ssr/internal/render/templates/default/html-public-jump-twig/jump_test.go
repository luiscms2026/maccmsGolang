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

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

// TestRenderNoJSFirstScreen locks the default theme jump first screen: a
// standalone document whose <title>, noindex robots meta, notice heading,
// message line and redirect line are server-rendered and escaped, with no
// <script> and no third-party analytics iframe.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang:  "zh-Hans",
		Title: `页面<不存在> & "测试"`,
		Texts: Texts{
			JumpTitle: `系统<提示> & "跳转"`,
			JumpDear:  `亲爱<的> & "用户"`,
			JumpAuto:  `页面<自动> & "跳"`,
			JumpLink:  `跳<转> & "链"`,
			JumpWait:  `等待<时间> & "秒"`,
		},
		Msg:  `内容<不见了> & "提示"`,
		URL:  `/user/upgrade`,
		Wait: 3,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "jump", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("noindex robots meta missing (v11 hard-codes noindex):\n%s", got)
	}

	const escTitle = "页面&lt;不存在&gt; &amp; &#34;测试&#34;"
	if !strings.Contains(got, "<title>"+escTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h4 class="weui_msg_title">系统&lt;提示&gt; &amp; &#34;跳转&#34;</h4>`) {
		t.Errorf("escaped notice heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>亲爱&lt;的&gt; &amp; &#34;用户&#34;</span> 内容&lt;不见了&gt; &amp; &#34;提示&#34;`) {
		t.Errorf("escaped dear + msg line missing:\n%s", got)
	}
	if !strings.Contains(got, `<a id="href" href="/user/upgrade">跳&lt;转&gt; &amp; &#34;链&#34;</a>`) {
		t.Errorf("escaped redirect link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>等待&lt;时间&gt; &amp; &#34;秒&#34;</span> <b id="wait">3</b>`) {
		t.Errorf("escaped wait label + countdown missing:\n%s", got)
	}

	// The v11 structural shell is reproduced verbatim.
	if !strings.Contains(got, `<div class="jump-wrap">`) ||
		!strings.Contains(got, `<div class="weui_msg_jump">`) ||
		!strings.Contains(got, `<div class="weui_icon">`) ||
		!strings.Contains(got, `<div class="jump-bg"></div>`) ||
		!strings.Contains(got, `<div class="weui_text">`) {
		t.Errorf("jump shell missing:\n%s", got)
	}
	// Raw markup must never leak through.
	if strings.Contains(got, "<b>") || strings.Contains(got, "页面<不存在>") || strings.Contains(got, "内容<不见了>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderNoExternalBeacon locks the 差异单列 divergence: the v11
// global_iframe.twig third-party analytics iframe is intentionally not
// reproduced, so the first screen emits no iframe, no external URL and no
// analytics beacon.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{})
	if strings.Contains(strings.ToLower(got), "<iframe") {
		t.Errorf("third-party analytics iframe must not be emitted:\n%s", got)
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") {
		t.Errorf("external analytics URL must not be emitted:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty jump: a zero-valued Page
// renders the zh-Hans defaults (系统提示... / 亲爱的： / 页面自动 / 跳转 /
// 等待时间： with wait 3) and the default <html lang>="zh-Hans", still without
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, "<title>系统提示...</title>") {
		t.Errorf("empty page must default the title to 系统提示...:\n%s", got)
	}
	if !strings.Contains(got, `<h4 class="weui_msg_title">系统提示...</h4>`) {
		t.Errorf("empty page must default the heading to 系统提示...:\n%s", got)
	}
	if !strings.Contains(got, `<span>亲爱的：</span> `) {
		t.Errorf("empty page must default the dear prefix to 亲爱的：:\n%s", got)
	}
	if !strings.Contains(got, `<span>页面自动</span> <a id="href" href="">跳转</a> <span>等待时间：</span> <b id="wait">3</b>`) {
		t.Errorf("empty page must render the redirect line with the zh-Hans defaults:\n%s", got)
	}
	assertNoScript(t, "empty jump", got)
}

// TestRenderURLEscaping locks the redirect-link URL behaviour: a safe URL is
// passed through with contextual escaping, and an unsafe javascript: scheme is
// neutralized to #ZgotmplZ (never emitted executable).
func TestRenderURLEscaping(t *testing.T) {
	got := render(t, Page{URL: "/user/upgrade?x=1&y=2"})
	if !strings.Contains(got, `href="/user/upgrade?x=1&amp;y=2"`) {
		t.Errorf("ampersand in redirect href not escaped:\n%s", got)
	}

	got = render(t, Page{URL: "javascript:history.back(-1);"})
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderWaitValue locks the countdown number: an explicit positive Wait
// wins, a zero-valued Wait falls back to 3 (v11 NotFoundPageService wait).
func TestRenderWaitValue(t *testing.T) {
	if got := render(t, Page{Wait: 5}); !strings.Contains(got, `<b id="wait">5</b>`) {
		t.Errorf("explicit wait must be honoured:\n%s", got)
	}
	if got := render(t, Page{Wait: 0}); !strings.Contains(got, `<b id="wait">3</b>`) {
		t.Errorf("zero wait must fall back to 3:\n%s", got)
	}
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
// back to the zh-Hans defaults, non-empty fields pass through.
func TestFallbackMethods(t *testing.T) {
	z := Page{}
	if got := z.LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := z.DocTitle(); got != "系统提示..." {
		t.Errorf("DocTitle() = %q, want 系统提示...", got)
	}
	if got := z.JumpTitle(); got != "系统提示..." {
		t.Errorf("JumpTitle() = %q, want 系统提示...", got)
	}
	if got := z.JumpDear(); got != "亲爱的：" {
		t.Errorf("JumpDear() = %q, want 亲爱的：", got)
	}
	if got := z.JumpAuto(); got != "页面自动" {
		t.Errorf("JumpAuto() = %q, want 页面自动", got)
	}
	if got := z.JumpLink(); got != "跳转" {
		t.Errorf("JumpLink() = %q, want 跳转", got)
	}
	if got := z.JumpWaitLabel(); got != "等待时间：" {
		t.Errorf("JumpWaitLabel() = %q, want 等待时间：", got)
	}
	if got := z.WaitValue(); got != 3 {
		t.Errorf("WaitValue() = %d, want 3", got)
	}

	// DocTitle prefers the explicit Title over texts.jump_title.
	if got := (Page{Title: "T"}).DocTitle(); got != "T" {
		t.Errorf("DocTitle() with Title = %q, want T", got)
	}
	// Without Title, DocTitle falls back to texts.jump_title.
	if got := (Page{Texts: Texts{JumpTitle: "J"}}).DocTitle(); got != "J" {
		t.Errorf("DocTitle() with Texts.JumpTitle = %q, want J", got)
	}
	// Non-empty texts pass through.
	p := Page{Texts: Texts{JumpTitle: "T", JumpDear: "D", JumpAuto: "A", JumpLink: "L", JumpWait: "W"}, Wait: 7}
	if p.JumpTitle() != "T" || p.JumpDear() != "D" || p.JumpAuto() != "A" || p.JumpLink() != "L" || p.JumpWaitLabel() != "W" {
		t.Errorf("non-empty texts must pass through: %+v", p)
	}
	if p.WaitValue() != 7 {
		t.Errorf("WaitValue() = %d, want 7", p.WaitValue())
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("jump.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-public-jump-twig/*.
func TestTemplateNames(t *testing.T) {
	if jumpTmpl.Lookup("jump.html") == nil {
		t.Errorf("Lookup(jump.html) is nil")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the jump page must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		Lang:  "zh-Hans",
		Title: "页面不存在",
		Texts: Texts{
			JumpTitle: "系统提示...",
			JumpDear:  "亲爱的：",
			JumpAuto:  "页面自动",
			JumpLink:  "跳转",
			JumpWait:  "等待时间：",
		},
		Msg:  "页面不存在",
		URL:  "/user/upgrade",
		Wait: 3,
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

// TestTextsJSONKeys locks the Texts wire keys: they must match the v11
// StatusPageText::KEYS names (jump_title / jump_dear / jump_auto / jump_link /
// jump_wait) so the integrator can map the page API payload directly.
func TestTextsJSONKeys(t *testing.T) {
	b, err := json.Marshal(Texts{JumpTitle: "t", JumpDear: "d", JumpAuto: "a", JumpLink: "l", JumpWait: "w"})
	if err != nil {
		t.Fatalf("marshal Texts: %v", err)
	}
	if string(b) != `{"jump_title":"t","jump_dear":"d","jump_auto":"a","jump_link":"l","jump_wait":"w"}` {
		t.Errorf("Texts JSON keys diverge from v11 StatusPageText::KEYS:\n got: %s", b)
	}
}
