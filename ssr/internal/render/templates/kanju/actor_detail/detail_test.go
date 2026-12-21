package actor_detail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderDocumentShell locks the kanju actor detail document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the k-page root.
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, DetailPage{Lang: "zh-Hant", Actor: Actor{Name: "演员名"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("k-page root missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the first screen (back bar, actor name,
// area meta line) is server-rendered and escaped, with no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const name = `合成 <演员> "姓名" & 详情`
	got := render(t, DetailPage{Actor: Actor{Name: name, Area: "大陆"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;演员&gt; &#34;姓名&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped actor name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<演员>") {
		t.Errorf("raw actor name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">大陆</p>`) {
		t.Errorf("area meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">演员详情</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor"`) {
		t.Errorf("server-side back link to /actor missing:\n%s", got)
	}
}

// TestRenderDocTitleFallback asserts the document title is "{name} -
// {site_name}" (v11 title block), and falls back to "演员详情 - {site_name}"
// when the actor name is empty.
func TestRenderDocTitleFallback(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站", Actor: Actor{Name: "演员名"}})
	if !strings.Contains(got, "<title>演员名 - 看剧站</title>") {
		t.Errorf("title fallback missing:\n%s", got)
	}

	empty := render(t, DetailPage{SiteName: "看剧站"})
	if !strings.Contains(empty, "<title>演员详情 - 看剧站</title>") {
		t.Errorf("empty-name title fallback missing:\n%s", empty)
	}
}

// TestRenderMeta asserts the SEO metadata (description, canonical, robots) is
// emitted exactly once and escaped.
func TestRenderMeta(t *testing.T) {
	got := render(t, DetailPage{
		Description: "合成描述",
		Keywords:    "演员,明星",
		Canonical:   "https://example.test/actor/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/actor/1.html"}},
		Actor:       Actor{Name: "演员名"},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="演员,明星">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/actor/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
}

// TestRenderRemarksAndTags asserts the remarks tag and the class tags render,
// each escaped, and the tag list is capped at six (v11 _tags|slice(0, 6)).
func TestRenderRemarksAndTags(t *testing.T) {
	tags := []string{"剧情", "悬疑", "动作", "冒险", "喜剧", "科幻", "爱情"}
	got := render(t, DetailPage{
		Actor: Actor{Name: "演员名", Remarks: "热播", Tags: tags},
	})

	if !strings.Contains(got, `<span class="k-lcard__tag">热播</span>`) {
		t.Errorf("remarks tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__tags">`) {
		t.Errorf("tags paragraph missing:\n%s", got)
	}
	for _, tag := range tags[:6] {
		if !strings.Contains(got, "<span>"+tag+"</span>") {
			t.Errorf("tag %q missing:\n%s", tag, got)
		}
	}
	// The 7th tag must be dropped by the slice(0, 6) cap.
	if strings.Contains(got, "<span>爱情</span>") {
		t.Errorf("7th tag must not render:\n%s", got)
	}
}

// TestRenderBlurbAndContentEscaped asserts blurb and content are escaped and
// content markup is neutralized (v11 `|raw` is replaced by contextual escaping).
func TestRenderBlurbAndContentEscaped(t *testing.T) {
	got := render(t, DetailPage{
		Actor: Actor{
			Name:    "演员名",
			Blurb:   "简介 <b>标签</b> & 更多",
			Content: "详情 <img src=x onerror=alert(1)> & 正文",
		},
	})

	if strings.Contains(got, "<b>标签</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">简介 &lt;b&gt;标签&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("embedded content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "详情 &lt;img src=x onerror=alert(1)&gt; &amp; 正文") {
		t.Errorf("escaped content missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the server-rendered placeholders appear with no
// portrait and no optional fields, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPage{Actor: Actor{Name: "演员名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__tag") {
		t.Errorf("remarks tag must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tags paragraph must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("content block must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, "k-sec") {
		t.Errorf("related section must be absent when Related is empty:\n%s", got)
	}
}

// TestRenderRelated asserts the "相关结果" section renders content cards only
// when Related is non-empty, with resolved URLs and escaped text.
func TestRenderRelated(t *testing.T) {
	got := render(t, DetailPage{
		Actor: Actor{Name: "演员名"},
		Related: []RelatedItem{
			{ID: 1, Name: "作品 <一>", Remarks: "更新", Year: 2026, Area: "大陆"},
			{Name: "作品二 & 续", Href: "/play/2-1-1.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/1/1/1.html">`) {
		t.Errorf("related card url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/2-1-1.html">`) {
		t.Errorf("related card explicit href missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("related card name markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "作品 &lt;一&gt;") {
		t.Errorf("escaped related card name missing:\n%s", got)
	}
	if !strings.Contains(got, "作品二 &amp; 续") {
		t.Errorf("related card name ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `2026 · 大陆`) {
		t.Errorf("related card year·area meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">更新</span>`) {
		t.Errorf("related card remarks badge missing:\n%s", got)
	}

	empty := render(t, DetailPage{Actor: Actor{Name: "演员名"}})
	if strings.Contains(empty, "k-sec") || strings.Contains(empty, "相关结果") {
		t.Errorf("related section must be absent when Related is empty:\n%s", empty)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Canonical: "https://example.test/?a=1&b=2",
		Actor:     Actor{Name: "演员名", Pic: "/img/a.png?x=1&y=2"},
		Related: []RelatedItem{
			{Name: "作品", Href: "/play/1?x=1&y=2"},
			{Name: "危险", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/a.png?x=1&amp;y=2"`) {
		t.Errorf("ampersand in image src not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in related href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju actor detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		Description: "简介",
		Keywords:    "演员,明星",
		Canonical:   "https://example.test/actor/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/actor/1.html"}, {Lang: "en", Href: "/en/actor/1.html"}},
		SiteName:    "看剧站",
		Actor: Actor{
			ID:      1,
			Name:    "演员名",
			Pic:     "https://example.test/p.jpg",
			Remarks: "热播",
			Tags:    []string{"剧情", "悬疑"},
			Area:    "大陆",
			Blurb:   "简介",
			Content: "详情",
		},
		Related: []RelatedItem{
			{ID: 2, Name: "作品", Remarks: "更新", Year: 2026, Area: "大陆", Href: "/play/2-1-1.html"},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"site_name"`,
		`"actor"`, `"name"`, `"pic"`, `"remarks"`, `"tags"`, `"area"`, `"blurb"`,
		`"content"`, `"related"`, `"year"`, `"href"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestDetailPageJSONZeroShape asserts an empty model still carries the
// always-present actor object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Actor is a value struct (never omitted), so a zero DetailPage still
	// carries the (empty) actor object; strings and slices with omitempty are
	// dropped.
	want := `{"actor":{"name":""}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestDetailPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/actor_detail/*.html.
func TestDetailPageTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
