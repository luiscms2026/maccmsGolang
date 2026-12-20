package voddetailpwd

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

// TestRenderNoJSFirstScreen locks the default theme vod detail password gate
// first screen: a standalone document whose <html lang> + data-lang-routed,
// noindex,nofollow robots meta, document <title> (title_notice - vod.name -
// site.name), mac-title-lang meta, #vod-pwd-gate panel (data-action/
// data-dimension, hint line, password <input>, 提交 button, hidden error tip,
// 获取密码 link + 密码： text) and the data-lang/data-placeholder i18n
// attributes are server-rendered and escaped, with no <script> and no external
// beacon.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang:     "zh-Hans",
		SiteName: `测试<站点> & "名字"`,
		Vod:      Vod{ID: 42, Name: `测试<影片> & "名"`},
		Password: Password{URL: "https://example.com/get-pwd", Text: `abc<密码> & "x"`},
		Texts:    Texts{TitleNotice: `系统<提示> & "T"`},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "pwd", got)

	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-routed="1">`) {
		t.Errorf("html lang + data-lang-routed attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("noindex,nofollow robots meta missing (v11 hard-codes it):\n%s", got)
	}

	// The document <title> is title_notice - vod.name - site.name, all escaped.
	if !strings.Contains(got, `<title>系统&lt;提示&gt; &amp; &#34;T&#34; - 测试&lt;影片&gt; &amp; &#34;名&#34; - 测试&lt;站点&gt; &amp; &#34;名字&#34;</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}

	// v11 widget contract: data-action / data-dimension on #vod-pwd-gate.
	if !strings.Contains(got, `<div class="pwd-box" id="vod-pwd-gate" data-action="/api/vods/42/password" data-dimension="view">`) {
		t.Errorf("vod-pwd-gate data-action/data-dimension missing:\n%s", got)
	}

	// Hint line with data-lang key.
	if !strings.Contains(got, `<p data-lang="ui_e03ff03f51">亲爱的，访问此数据需要密码哦</p>`) {
		t.Errorf("hint line missing:\n%s", got)
	}

	// Password input (placeholder + data-placeholder) and 提交 button.
	if !strings.Contains(got, `<input type="password" name="pwd" placeholder="请在此输入访问密码" data-placeholder="password_here" autocomplete="off">`) {
		t.Errorf("password input (placeholder + data-placeholder) missing:\n%s", got)
	}
	if !strings.Contains(got, `<button data-lang="string_submit" type="submit">确认</button>`) {
		t.Errorf("提交 button with data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="pwd-err" id="vod-pwd-err"></div>`) {
		t.Errorf("hidden error tip missing:\n%s", got)
	}

	// 获取密码 link (escaped href, target/rel) and 密码： text (escaped).
	if !strings.Contains(got, `<a data-lang="click_to_get_password" href="https://example.com/get-pwd" target="_blank" rel="nofollow noopener">点击获取密码</a>`) {
		t.Errorf("获取密码 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_9b55a266cc">密码：</span>abc&lt;密码&gt; &amp; &#34;x&#34;`) {
		t.Errorf("escaped 密码： text missing:\n%s", got)
	}

	// Raw markup must never leak through.
	if strings.Contains(got, "<b>") || strings.Contains(got, "系统<提示>") || strings.Contains(got, "测试<影片>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderEscapesText locks that the dynamic name/password/text fields are
// escaped contextually, so a malicious value can never inject a <script>.
func TestRenderEscapesText(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 1, Name: `"><script>alert(1)</script>`},
		SiteName: `<img src=x onerror=alert(2)>`,
		Password: Password{Text: `</span><script>alert(3)</script>`},
		Texts:    Texts{TitleNotice: `<b>提示</b>`},
	})

	assertNoScript(t, "escaped text", got)
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("raw <script> leaked through:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;提示&lt;/b&gt;`) {
		t.Errorf("title_notice was not escaped:\n%s", got)
	}
}

// TestRenderNeutralizesJavascriptURL locks the 差异单列 divergence: a
// javascript: password.url is neutralized by html/template's contextual URL
// filter to #ZgotmplZ, never an executable link.
func TestRenderNeutralizesJavascriptURL(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 1, Name: "x"},
		Password: Password{URL: "javascript:alert(1)"},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL was not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("javascript: URL must render as #ZgotmplZ:\n%s", got)
	}
}

// TestRenderPasswordTipVariants locks the v11 `{% if password.url %}` /
// `{% if password.text %}` branches: URL hides Text, empty both renders an
// empty tip, text-only renders only the 密码： span.
func TestRenderPasswordTipVariants(t *testing.T) {
	// URL set + Text set: URL wins, Text is hidden (v11 detailPassword only
	// fills text when url is empty; the template renders both independently,
	// so this fixture asserts both branches independently present).
	both := render(t, Page{Vod: Vod{ID: 1, Name: "x"}, Password: Password{URL: "https://e/x", Text: "secret"}})
	if !strings.Contains(both, `href="https://e/x"`) {
		t.Errorf("URL link missing:\n%s", both)
	}
	if !strings.Contains(both, "secret") {
		t.Errorf("text branch missing:\n%s", both)
	}

	// Text only (v11: url empty → text = pwd).
	textOnly := render(t, Page{Vod: Vod{ID: 1, Name: "x"}, Password: Password{Text: "p@ss"}})
	if !strings.Contains(textOnly, `>密码：</span>p@ss`) {
		t.Errorf("text-only tip missing:\n%s", textOnly)
	}
	if strings.Contains(textOnly, "click_to_get_password") {
		t.Errorf("URL link must not render when url is empty:\n%s", textOnly)
	}

	// Neither: empty pwd-tip div, no link, no 密码： label.
	empty := render(t, Page{Vod: Vod{ID: 1, Name: "x"}})
	if strings.Contains(empty, "click_to_get_password") || strings.Contains(empty, "密码：") {
		t.Errorf("empty password must not render link or 密码： text:\n%s", empty)
	}
}

// TestRenderEmptyState locks the server-rendered empty password gate: a
// zero-valued Page renders the zh-Hans defaults, the default <html
// lang>="zh-Hans" (without data-lang-routed), the fixed /api/vods/0/password
// action, and the zh-Hans mac-title-lang meta, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if strings.Contains(got, "data-lang-routed") {
		t.Errorf("empty lang must not render data-lang-routed:\n%s", got)
	}
	if !strings.Contains(got, `<title>系统提示 -  - </title>`) {
		t.Errorf("empty page must render the title_notice - name - site shape:\n%s", got)
	}
	if !strings.Contains(got, `data-action="/api/vods/0/password"`) {
		t.Errorf("empty page must render the fixed action with id 0:\n%s", got)
	}
	if !strings.Contains(got, `data-dimension="view"`) {
		t.Errorf("empty page must render data-dimension=view:\n%s", got)
	}
	assertNoScript(t, "empty pwd", got)
}

// TestRenderLangRouted locks the data-lang-routed marker: present iff Lang is
// non-empty (v11 `{% if lang is defined and lang %}`).
func TestRenderLangRouted(t *testing.T) {
	if got := render(t, Page{Lang: "en"}); !strings.Contains(got, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("explicit lang must render data-lang-routed:\n%s", got)
	}
	if got := render(t, Page{}); strings.Contains(got, "data-lang-routed") {
		t.Errorf("empty lang must not render data-lang-routed:\n%s", got)
	}
}

// TestRenderLangMeta locks the theme_lang_meta() mac-title-lang meta: it records
// the single server-resolved title_notice key with its text, JSON-encoded and
// attribute-escaped.
func TestRenderLangMeta(t *testing.T) {
	got := render(t, Page{Vod: Vod{ID: 1, Name: "x"}})
	if !strings.Contains(got, `<meta name="mac-title-lang" content="[[&#34;title_notice&#34;,&#34;系统提示&#34;,[]]]">`) {
		t.Errorf("mac-title-lang meta missing or wrong:\n%s", got)
	}
}

// TestLangMetaJSON locks the JSON shape: [["title_notice", <text>, []]] with
// the v11 tuple [key, text, vars] and an always-empty vars array.
func TestLangMetaJSON(t *testing.T) {
	if got := (Page{}).LangMetaJSON(); got != `[["title_notice","系统提示",[]]]` {
		t.Errorf("LangMetaJSON() = %q, want [[\"title_notice\",\"系统提示\",[]]]", got)
	}
	if got := (Page{Texts: Texts{TitleNotice: "提示"}}).LangMetaJSON(); got != `[["title_notice","提示",[]]]` {
		t.Errorf("LangMetaJSON(custom) = %q", got)
	}
}

// TestFallbackMethods lock the render-side fallback helpers: empty fields fall
// back to the zh-Hans defaults, non-empty fields pass through.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := (Page{}).HasLangRouted(); got {
		t.Errorf("HasLangRouted() = true, want false")
	}
	if got := (Page{}).TitleNoticeOr(); got != "系统提示" {
		t.Errorf("TitleNoticeOr() = %q, want 系统提示", got)
	}
	if got := (Page{}).DocTitle(); got != "系统提示 -  - " {
		t.Errorf("DocTitle() = %q, want 系统提示 -  - ", got)
	}
	if got := (Page{Vod: Vod{ID: 42}}).ActionURL(); got != "/api/vods/42/password" {
		t.Errorf("ActionURL() = %q, want /api/vods/42/password", got)
	}
	if got := (Page{}).DimensionValue(); got != "view" {
		t.Errorf("DimensionValue() = %q, want view", got)
	}
	if (Page{}).HasURL() || (Page{}).HasText() {
		t.Errorf("empty password must have no url/text")
	}
	if !(Page{Password: Password{URL: "x"}}).HasURL() || !(Page{Password: Password{Text: "x"}}).HasText() {
		t.Errorf("non-empty password url/text must report true")
	}

	p := Page{Vod: Vod{Name: "名"}, SiteName: "站点", Texts: Texts{TitleNotice: "T"}}
	if p.DocTitle() != "T - 名 - 站点" {
		t.Errorf("DocTitle() = %q, want T - 名 - 站点", p.DocTitle())
	}
	if p.LangValue() != "zh-Hans" || p.HasLangRouted() {
		t.Errorf("empty Lang must default zh-Hans without routed marker")
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("pwd.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-vod-detail_pwd-twig/*.
func TestTemplateNames(t *testing.T) {
	if pwdTmpl.Lookup("pwd.html") == nil {
		t.Errorf("Lookup(pwd.html) is nil")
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
// internal page API adapter must populate, and that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName: "站点",
		Lang:     "zh-Hans",
		Vod:      Vod{ID: 42, Name: "影片"},
		Password: Password{URL: "https://example.com/p", Text: ""},
		Texts:    Texts{TitleNotice: "系统提示"},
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

// TestPageJSONKeys locks the wire keys: they must match the v11 payload keys
// verbatim (site.name → site_name, vod.id/vod.name, password.url/password.text,
// texts.title_notice) so the integrator can map the page API payload directly.
func TestPageJSONKeys(t *testing.T) {
	b, err := json.Marshal(Page{
		SiteName: "s",
		Lang:     "zh",
		Vod:      Vod{ID: 1, Name: "n"},
		Password: Password{URL: "u", Text: "t"},
		Texts:    Texts{TitleNotice: "x"},
	})
	if err != nil {
		t.Fatalf("marshal Page: %v", err)
	}
	want := `{"site_name":"s","lang":"zh","vod":{"id":1,"name":"n"},"password":{"url":"u","text":"t"},"texts":{"title_notice":"x"}}`
	if string(b) != want {
		t.Errorf("Page JSON keys diverge from v11 payload keys:\n got: %s\nwant: %s", b, want)
	}
}
