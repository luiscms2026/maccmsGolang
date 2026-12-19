package vod_copyright

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the lulu theme vod copyright template for p and returns
// the HTML.
func render(t *testing.T, p CopyrightPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderDocumentShell locks the lulu theme document shell: a standalone
// HTML document with the default language, the lulu viewport meta and the
// k-page body class (v11 _generic/detail.twig `k-page`).
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page"`) {
		t.Errorf("k-page body class missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the page is a standalone document whose
// title and heading are server-rendered into <title>/<h1>, escaped, and whose
// first screen has no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, CopyrightPage{
		SiteName: `合成 <站> "名" & 详情`,
		Title:    `视频 <详情> "标题" & 转义`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const title = `视频 &lt;详情&gt; &#34;标题&#34; &amp; 转义`
	if !strings.Contains(got, "<title>"+title+"</title>") {
		t.Errorf("escaped document title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<详情>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("bar heading missing from <h1>:\n%s", got)
	}
}

// TestRenderBarShell asserts the k-page bar renders the JavaScript-free back
// link to the site root (v11 lulu `_generic/detail.twig` `href="/"`) and the
// i18n page title "视频详情" (pt_vod_detail, zh-Hans).
func TestRenderBarShell(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站"})

	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">‹</a>`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "javascript:") {
		t.Errorf("back link must not depend on javascript:\n%s", got)
	}
}

// TestRenderEmptyShell locks the v11 lulu copyright body: an empty generic
// detail shell — placeholder cover plus the "视频详情" heading, with no
// year/area/remarks/tags/blurb/content and no related list (because the
// generic shell's `_it` is empty for the copyright controller).
func TestRenderEmptyShell(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站"})

	if !strings.Contains(got, `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="视频详情"`) {
		t.Errorf("placeholder poster alt missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("detail heading missing:\n%s", got)
	}
	// The lulu copyright page must NOT render the video name or the
	// copyright notice/jump (faithful to v11; the default theme does, lulu
	// does not).
	if strings.Contains(got, "k-detail__sub") || strings.Contains(got, "k-detail__tags") ||
		strings.Contains(got, "k-detail__content") || strings.Contains(got, "k-lcard__tag") ||
		strings.Contains(got, "k-sec") {
		t.Errorf("lulu copyright page must render the empty detail shell only:\n%s", got)
	}
}

// TestRenderDocTitleFallback asserts the document title falls back to
// "视频详情 - {site_name}" / "视频详情" when Title is empty (v11 title block).
func TestRenderDocTitleFallback(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站"})
	if !strings.Contains(got, "<title>视频详情 - 噜噜站</title>") {
		t.Errorf("title fallback with site name missing:\n%s", got)
	}

	got = render(t, CopyrightPage{})
	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("title fallback without site name missing:\n%s", got)
	}

	if got := (CopyrightPage{}).DocTitle(); got != "视频详情" {
		t.Errorf("DocTitle() empty = %q, want %q", got, "视频详情")
	}
}

// TestRenderMeta asserts the SEO metadata (description, keywords, canonical,
// robots) is emitted exactly once and escaped.
func TestRenderMeta(t *testing.T) {
	got := render(t, CopyrightPage{
		SiteName:    "噜噜站",
		Description: "合成描述",
		Keywords:    "合成,关键词",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "noindex,nofollow",
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="合成,关键词">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderCanonicalFallback locks the v11 `page.canonical = '/vod/' . id`
// fallback: an empty Canonical with a positive VodID renders /vod/{id}.
func TestRenderCanonicalFallback(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站", VodID: 42})
	if !strings.Contains(got, `<link rel="canonical" href="/vod/42">`) {
		t.Errorf("canonical /vod/{id} fallback missing:\n%s", got)
	}

	if got := (CopyrightPage{}).CanonicalValue(); got != "" {
		t.Errorf("CanonicalValue() zero = %q, want %q", got, "")
	}
	if got := (CopyrightPage{VodID: 7}).CanonicalValue(); got != "/vod/7" {
		t.Errorf("CanonicalValue(VodID=7) = %q, want %q", got, "/vod/7")
	}
	if got := (CopyrightPage{VodID: 7, Canonical: "https://example.test/vod/7.html"}).CanonicalValue(); got != "https://example.test/vod/7.html" {
		t.Errorf("explicit Canonical must win over VodID, got %q", got)
	}
}

// TestRenderXSSEscaping locks the negative case: site name, description,
// keywords and canonical are context-escaped, and unsafe URL schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestRenderXSSEscaping(t *testing.T) {
	got := render(t, CopyrightPage{
		SiteName:    `合成 <script>alert(1)</script> "站" & 名`,
		Description: `描述 <b>加粗</b> "引号" & 更多`,
		Keywords:    `标签 <i>斜体</i>`,
		Canonical:   "https://example.test/?a=1&b=2",
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("site name script tag was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "合成 &lt;script&gt;alert(1)&lt;/script&gt; &#34;站&#34; &amp; 名") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<b>加粗</b>") {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="描述 &lt;b&gt;加粗&lt;/b&gt; &#34;引号&#34; &amp; 更多"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if strings.Contains(got, "<i>斜体</i>") {
		t.Errorf("keywords markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `content="标签 &lt;i&gt;斜体&lt;/i&gt;"`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}

	// Unsafe scheme in canonical: html/template neutralizes it.
	got = render(t, CopyrightPage{SiteName: "噜噜站", Canonical: "javascript:alert(1)"})
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe canonical URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe canonical URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderEmptyState asserts the negative case: a zero model (missing
// data) still renders a valid, JavaScript-free empty shell without panicking.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, CopyrightPage{})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("empty-state placeholder poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("empty-state heading missing:\n%s", got)
	}
	if strings.Contains(got, `<link rel="canonical"`) {
		t.Errorf("empty-state must not emit a canonical link:\n%s", got)
	}
	if strings.Contains(got, `<meta name="description"`) {
		t.Errorf("empty-state must not emit a description meta:\n%s", got)
	}
}

// TestRenderLangOverride asserts the <html lang> honors an explicit Lang.
func TestRenderLangOverride(t *testing.T) {
	got := render(t, CopyrightPage{SiteName: "噜噜站", Lang: "zh-Hant"})
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("explicit lang missing:\n%s", got)
	}
}

// TestCopyrightPageJSONContract locks the wire shape the internal page API
// must produce for the lulu vod copyright page: snake_case field names and a
// clean round-trip.
func TestCopyrightPageJSONContract(t *testing.T) {
	p := CopyrightPage{
		SiteName:    "噜噜站",
		Title:       "视频详情 - 噜噜站",
		Description: "简介",
		Keywords:    "标签,剧情",
		Canonical:   "https://example.test/vod/1.html",
		Robots:      "noindex,nofollow",
		Lang:        "zh-Hans",
		VodID:       1,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"vod_id"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back CopyrightPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestCopyrightPageJSONZeroShape asserts an empty model marshals to "{}" (all
// fields omitempty) so the wire shape is stable and minimal.
func TestCopyrightPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(CopyrightPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != "{}" {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", string(b), "{}")
	}
}

// TestCopyrightPageTemplateName locks the lookup name: ParseFS names the
// template by its base name ("copyright.html"), the exact value the internal
// page API must return in page.Model.Template once the render embed glob
// includes templates/lulu/vod_copyright/*.html.
func TestCopyrightPageTemplateName(t *testing.T) {
	if copyrightTmpl.Name() != "copyright.html" {
		t.Errorf("template base name = %q, want %q", copyrightTmpl.Name(), "copyright.html")
	}
	if copyrightTmpl.Lookup("copyright.html") == nil {
		t.Errorf("Lookup(%q) is nil", "copyright.html")
	}
}
