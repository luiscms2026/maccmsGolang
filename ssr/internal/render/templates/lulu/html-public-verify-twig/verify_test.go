package verify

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

// TestRenderVerifyNoJSFirstScreen asserts the lulu verify-wall first screen is
// a standalone HTML document whose title, SEO metadata, back bar and heading
// are served server-side, without any <script> dependency. It also locks the
// canonical + alternates that survive the base layout (from page.canonical /
// page.alternates).
func TestRenderVerifyNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <提示> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
		Canonical:   "/vod/search",
		Robots:      "noindex",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/search"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	const escaped = "合成 &lt;提示&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/vod/search">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/search">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">提示</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <提示>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderVerifyEscapesContent asserts the site name and page title are
// escaped contextually (XSS) — a title/site-name carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderVerifyEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜<script>alert(1)</script>视频",
		PageTitle: `<img src=x onerror=alert(1)>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the heading:\n%s", got)
	}
}

// TestRenderVerifyEmptyState locks the server-rendered empty verify page: a
// missing items/data verify page renders the heading plus the 暂无内容
// placeholder, with no JavaScript.
func TestRenderVerifyEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<h1 class="k-page__title">提示</h1>`) {
		t.Errorf("empty verify heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-verify placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty verify must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderVerifyEmptyTextOverride locks the custom empty text winning over
// the default.
func TestRenderVerifyEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "验证后可继续访问"})

	if !strings.Contains(got, "验证后可继续访问") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderVerifyErrorState locks the error state: a non-empty Error replaces
// the heading + empty placeholder with a single escaped error notice.
func TestRenderVerifyErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `验证 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">验证 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
		t.Errorf("escaped error notice missing:\n%s", got)
	}
	if strings.Contains(got, "<b>加载失败</b>") {
		t.Errorf("error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, `<h1 class="k-page__title">`) {
		t.Errorf("error state must replace the heading:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("error state must not render the empty placeholder:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("error state must still render the back bar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderVerifyLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderVerifyLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Notice"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestDocumentTitle locks the <title> composition rule (v11 list.twig title
// block: "{page_title} - {_doc_site}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "提示", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "提示", SiteName: "噜噜视频"}, "提示 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "提示 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "提示"}, "提示"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderVerifyMetadataOmitted locks the v11 lulu verify metadata shape:
// with no description/keywords/canonical/robots/alternates the corresponding
// tags are absent (the lulu stub never sets a robots meta).
func TestRenderVerifyMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent when the field is empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>提示 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu verify page: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "提示 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Canonical:   "/vod/search",
		Robots:      "noindex",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/search"}},
		PageTitle:   "提示",
		EmptyText:   "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"canonical":"/vod/search"`,
		`"alternates":[{"lang":"zh-Hans","href":"/vod/search"}]`,
		`"page_title":"提示"`,
		`"empty_text":"暂无内容"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-public-verify-twig/*.
func TestTemplateName(t *testing.T) {
	if verifyTmpl.Lookup("verify.html") == nil {
		t.Errorf("Lookup(verify.html) is nil")
	}
}

// TestRenderVerifyIgnoresVerifyData locks the v11 lulu stub faithfulness: the
// verify type, pass-token cookie and trace id the server passes into the theme
// context (VerifyWall::page) are NOT rendered — the lulu/kanju verify templates
// ignore them and fall through to the empty generic list shell (only the
// default theme renders a real captcha form). This is a negative test asserting
// that a verify page with data still renders the placeholder, not a captcha
// form or a /api/verify/check submitter.
func TestRenderVerifyIgnoresVerifyData(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "/vod/search",
	})

	// The render model has no verify fields at all, so any verify data supplied
	// by the caller can only leak through SiteName/Title/Canonical etc. Here
	// we assert the placeholder shell is what renders: no captcha form, no
	// verify type/cookie data attributes, no verify-check submitter.
	for _, absent := range []string{
		"data-verify-type", "data-verify-cookie", "mac_verify_",
		"/api/verify/check", "/api/captcha", "验证码", "captcha",
		"<form", "trace_id", "X-Verify-Token",
	} {
		if strings.Contains(strings.ToLower(got), strings.ToLower(absent)) {
			t.Errorf("verify data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}
