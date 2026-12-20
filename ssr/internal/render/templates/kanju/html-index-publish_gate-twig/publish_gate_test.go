package publishgate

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

// TestRenderGateNoJSFirstScreen asserts the kanju publish-gate first screen is
// a standalone HTML document whose title, SEO metadata, back bar and heading
// are served server-side, without any <script> dependency. It also locks the
// kanju theme color (#111214 from base.twig) and the gate canonical + alternates.
func TestRenderGateNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       `合成 <首页> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
		Canonical:   "/",
		Robots:      "noindex",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/"}},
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
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("kanju theme color missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	const escaped = "合成 &lt;首页&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/">`) {
		t.Errorf("gate canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">首页</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <首页>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderGateEscapesContent asserts the site name and page title are
// escaped contextually (XSS) — a title/site-name carrying angle brackets or
// ampersands must never emit raw markup or an inline script.
func TestRenderGateEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧<script>alert(1)</script>站",
		PageTitle: `<img src=x onerror=alert(1)>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("page title with <img> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "看剧&lt;script&gt;alert(1)&lt;/script&gt;站") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped page title missing from the heading:\n%s", got)
	}
}

// TestRenderGateEmptyState locks the server-rendered empty gate: a missing
// items/data gate renders the heading plus the 暂无内容 placeholder, with no
// JavaScript.
func TestRenderGateEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<h1 class="k-page__title">首页</h1>`) {
		t.Errorf("empty gate heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-gate placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty gate must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderGateEmptyTextOverride locks the custom empty text winning over the
// default.
func TestRenderGateEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", EmptyText: "门闸未配置入口"})

	if !strings.Contains(got, "门闸未配置入口") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderGateErrorState locks the error state: a non-empty Error replaces
// the heading + empty placeholder with a single escaped error notice.
func TestRenderGateErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Error: `门闸 <b>加载失败</b> & 请重试`})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">门闸 &lt;b&gt;加载失败&lt;/b&gt; &amp; 请重试</div>`) {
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

// TestRenderGateLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderGateLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Kanju", Lang: "en", PageTitle: "Home"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestDocumentTitle locks the <title> composition rule (v11 list.twig title
// block: "{page_title} - {site.name}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "首页", SiteName: "看剧站"}, "自定义标题"},
		{"composed", Page{PageTitle: "首页", SiteName: "看剧站"}, "首页 - 看剧站"},
		{"default-page-title", Page{SiteName: "看剧站"}, "首页 - 看剧站"},
		{"no-site-name", Page{PageTitle: "首页"}, "首页"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderGateMetadataOmitted locks the v11 kanju gate metadata shape: with
// no description/keywords/canonical/robots/alternates the corresponding tags
// are absent (the kanju stub never sets a robots meta).
func TestRenderGateMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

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
	if !strings.Contains(got, "<title>首页 - 看剧站</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the kanju publish gate: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "首页 - 看剧站",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Canonical:   "/",
		Robots:      "noindex",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/"}},
		PageTitle:   "首页",
		EmptyText:   "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"canonical":"/"`,
		`"alternates":[{"lang":"zh-Hans","href":"/"}]`,
		`"page_title":"首页"`,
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
// includes templates/kanju/html-index-publish_gate-twig/*.
func TestTemplateName(t *testing.T) {
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(index.html) is nil")
	}
}

// TestRenderGateIgnoresGateData locks the v11 kanju stub faithfulness: the
// enter link, group card grid, legacy links and permanent address the server
// passes into the theme context are NOT rendered (the lulu/kanju gate templates
// ignore them and fall through to the empty generic list shell). This is a
// negative test asserting that a gate with data still renders the placeholder,
// not a 进入本站 action, group cards or an address list.
func TestRenderGateIgnoresGateData(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "/",
	})

	// The render model has no gate fields at all, so any gate data supplied by
	// the caller can only leak through SiteName/Title/Canonical etc. Here we
	// assert the placeholder shell is what renders: no enter action, no address
	// list, no group heading, no permanent address.
	for _, absent := range []string{"https://", "进入本站", "可用地址", "域名组", "永久地址", "/site-publish/enter"} {
		if strings.Contains(got, absent) {
			t.Errorf("gate data leaked into the placeholder shell (%q):\n%s", absent, got)
		}
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("placeholder empty state missing:\n%s", got)
	}
}
