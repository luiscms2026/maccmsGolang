package voddownerpwd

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

// TestRenderGateNoJSFirstScreen asserts the lulu vod downloader password gate
// first screen is a standalone HTML document whose title, SEO metadata, back
// bar and heading are served server-side, without any <script> dependency.
func TestRenderGateNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
		Canonical:   "/vod/downer/123/1/1",
		Robots:      "noindex",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/downer/123/1/1"}},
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
	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/vod/downer/123/1/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/downer/123/1/1">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">视频</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <影片>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderGateChevronBackBar locks the v11 back-bar shape: the back link
// points to "/" (v11 _generic/list.twig hardcodes the href) and renders the
// chevronL icon (size 18) with aria-label "返回" (v11 page_back), never the
// text label.
func TestRenderGateChevronBackBar(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back bar link missing or wrong aria-label:\n%s", got)
	}
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18"`) {
		t.Errorf("back bar chevron icon (18px) missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("back bar chevronL path missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
}

// TestRenderGateNoPasswordForm is the v11-fidelity counter-example: the lulu
// vod downloader password gate must NOT render a password input, a 获取密码
// link or the plaintext password hint, because
// theme/lulu/html/vod/downer_pwd.twig ignores the password context and falls
// through to the generic empty list shell (B02 按 v11 现状复现).
func TestRenderGateNoPasswordForm(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		EmptyText: "暂无内容",
	})

	if strings.Contains(got, "password") || strings.Contains(got, "type=\"password\"") {
		t.Errorf("lulu gate must not render a password input:\n%s", got)
	}
	if strings.Contains(got, "获取密码") || strings.Contains(got, "密码") {
		t.Errorf("lulu gate must not render a password hint/link:\n%s", got)
	}
	if strings.Contains(got, "<form") {
		t.Errorf("lulu gate must not render a form:\n%s", got)
	}
}

// TestRenderGateEscapesContent asserts the site name and page title are escaped
// contextually (XSS) — a title/site-name carrying angle brackets or ampersands
// must never emit raw markup or an inline script.
func TestRenderGateEscapesContent(t *testing.T) {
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

// TestRenderGateEmptyState locks the server-rendered empty gate: a missing
// items/data gate renders the heading plus the 暂无内容 placeholder, with no
// JavaScript.
func TestRenderGateEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<h1 class="k-page__title">视频</h1>`) {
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
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "该下载地址设置了访问密码"})

	if !strings.Contains(got, "该下载地址设置了访问密码") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderGateErrorState locks the error state: a non-empty Error replaces
// the heading + empty placeholder with a single escaped error notice.
func TestRenderGateErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Error: `门闸 <b>加载失败</b> & 请重试`})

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
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Videos"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
	if !strings.Contains(en, `<h1 class="k-page__title">Videos</h1>`) {
		t.Errorf("explicit page title missing:\n%s", en)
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
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "视频", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "视频", SiteName: "噜噜视频"}, "视频 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "视频 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "视频"}, "视频"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderGateMetadataOmitted locks the v11 lulu gate metadata shape: with no
// description/keywords/canonical/robots/alternates the corresponding tags are
// absent (the lulu stub never sets a robots meta).
func TestRenderGateMetadataOmitted(t *testing.T) {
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
	if !strings.Contains(got, "<title>视频 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu vod downloader password gate: field names, and that it
// round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "视频 - 噜噜视频",
		Description: "示例描述",
		Keywords:    "电影,剧集",
		Canonical:   "/vod/downer/123/1/1",
		Robots:      "noindex",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/downer/123/1/1"}},
		PageTitle:   "视频",
		EmptyText:   "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"canonical":"/vod/downer/123/1/1"`,
		`"alternates":[{"lang":"zh-Hans","href":"/vod/downer/123/1/1"}]`,
		`"page_title":"视频"`,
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
// includes templates/lulu/html-vod-downer_pwd-twig/*.
func TestTemplateName(t *testing.T) {
	if downerPwdTmpl.Lookup("downer_pwd.html") == nil {
		t.Errorf("Lookup(downer_pwd.html) is nil")
	}
}
