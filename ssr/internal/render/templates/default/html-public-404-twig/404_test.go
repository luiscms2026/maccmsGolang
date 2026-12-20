package public404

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

// TestRenderNoJSFirstScreen locks the default theme 404 first screen: a
// standalone document whose <title>, noindex robots meta, fail-tip and
// back-home link are server-rendered and escaped, with no <script> and no
// third-party analytics iframe.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang: "zh-Hans",
		Texts: Texts{
			NotFoundTitle: `页面<不存在> & "测试"`,
			NotFoundTip:   `真的很抱歉 <b>我们弄丢了</b> & "页面"`,
			BackHome:      `返回<首页> & "顶部"`,
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "404", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("noindex robots meta missing (v11 hard-codes noindex):\n%s", got)
	}

	const escTitle = "页面&lt;不存在&gt; &amp; &#34;测试&#34;"
	if !strings.Contains(got, "<title>"+escTitle+"</title>") {
		t.Errorf("escaped not-found title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<p class="fail-tip">真的很抱歉 &lt;b&gt;我们弄丢了&lt;/b&gt; &amp; &#34;页面&#34;</p>`) {
		t.Errorf("escaped fail-tip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="back-home" href="/" title="返回&lt;首页&gt; &amp; &#34;顶部&#34;">返回&lt;首页&gt; &amp; &#34;顶部&#34;</a>`) {
		t.Errorf("escaped back-home link (text + title attribute) missing:\n%s", got)
	}

	// The v11 structural shell is reproduced verbatim.
	if !strings.Contains(got, `<div class="fail-page">`) ||
		!strings.Contains(got, `<div class="fail-info">`) ||
		!strings.Contains(got, `<div class="fail-bg"></div>`) {
		t.Errorf("fail-page shell missing:\n%s", got)
	}
	// Raw markup must never leak through.
	if strings.Contains(got, "<b>") || strings.Contains(got, "页面<不存在>") {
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

// TestRenderEmptyState locks the server-rendered empty 404: a zero-valued Page
// renders the zh-Hans defaults (页面不存在 / 真的很抱歉，我们弄丢了页面.....
// / 返回首页) and the default <html lang>="zh-Hans", still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, "<title>页面不存在</title>") {
		t.Errorf("empty page must default the title to 页面不存在:\n%s", got)
	}
	if !strings.Contains(got, `<p class="fail-tip">真的很抱歉，我们弄丢了页面.....</p>`) {
		t.Errorf("empty page must default the tip to the zh-Hans web.page_404_tip:\n%s", got)
	}
	if !strings.Contains(got, `<a class="back-home" href="/" title="返回首页">返回首页</a>`) {
		t.Errorf("empty page must default the back-home link to 返回首页:\n%s", got)
	}
	assertNoScript(t, "empty 404", got)
}

// TestRenderLangFallback locks the LangValue fallback: an explicit Lang wins,
// otherwise zh-Hans.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{Lang: "en"})
	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("explicit lang must be honoured:\n%s", got)
	}
}

// TestFallbackMethods lock the render-side fallback helpers (LangValue, Title,
// Tip, BackHome): empty fields fall back to the zh-Hans defaults, non-empty
// fields pass through.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := (Page{}).Title(); got != "页面不存在" {
		t.Errorf("Title() = %q, want 页面不存在", got)
	}
	if got := (Page{}).Tip(); got != "真的很抱歉，我们弄丢了页面....." {
		t.Errorf("Tip() = %q, want zh-Hans web.page_404_tip", got)
	}
	if got := (Page{}).BackHome(); got != "返回首页" {
		t.Errorf("BackHome() = %q, want 返回首页", got)
	}

	p := Page{Texts: Texts{NotFoundTitle: "T", NotFoundTip: "I", BackHome: "B"}}
	if p.Title() != "T" || p.Tip() != "I" || p.BackHome() != "B" {
		t.Errorf("non-empty texts must pass through: %+v", p)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("404.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-public-404-twig/*.
func TestTemplateNames(t *testing.T) {
	if notFoundTmpl.Lookup("404.html") == nil {
		t.Errorf("Lookup(404.html) is nil")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the 404 page must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		Lang: "zh-Hans",
		Texts: Texts{
			NotFoundTitle: "页面不存在",
			NotFoundTip:   "真的很抱歉，我们弄丢了页面.....",
			BackHome:      "返回首页",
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

// TestTextsJSONKeys locks the Texts wire keys: they must match the v11
// StatusPageText::KEYS names (not_found_title / not_found_tip / back_home) so
// the integrator can map the page API payload directly.
func TestTextsJSONKeys(t *testing.T) {
	b, err := json.Marshal(Texts{NotFoundTitle: "t", NotFoundTip: "i", BackHome: "b"})
	if err != nil {
		t.Fatalf("marshal Texts: %v", err)
	}
	if string(b) != `{"not_found_title":"t","not_found_tip":"i","back_home":"b"}` {
		t.Errorf("Texts JSON keys diverge from v11 StatusPageText::KEYS:\n got: %s", b)
	}
}
