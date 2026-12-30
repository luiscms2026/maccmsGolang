package art_detail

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

// TestRenderDocumentShell locks the kanju art detail document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the book page shell (k-page--book k-page--art).
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, DetailPage{Lang: "zh-Hant", Art: Art{Name: "文章"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--art">`) {
		t.Errorf("kanju book detail shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">文章</h1>`) {
		t.Errorf("article name h1 missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the first screen (back bar, title, blurb)
// is server-rendered and escaped, with no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const name = `合成 <文章> "标题" & 详情`
	got := render(t, DetailPage{
		Title: name,
		Art:   Art{Name: name, Blurb: "简介", Pages: []Chapter{{Page: 1, Title: "第一章"}}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;文章&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped article name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<文章>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">文章详情</span>`) {
		t.Errorf("page-bar title missing:\n%s", got)
	}
}

// TestRenderDocTitleFallback asserts the document title falls back to
// "{name} - {site.name}" when Title is empty, and to the page-bar title when
// the name is also empty (v11 `_title` is the name when non-empty, else the bar).
func TestRenderDocTitleFallback(t *testing.T) {
	t.Run("name-with-site", func(t *testing.T) {
		got := render(t, DetailPage{SiteName: "看剧站", Art: Art{Name: "文章名"}})
		if !strings.Contains(got, "<title>文章名 - 看剧站</title>") {
			t.Errorf("title fallback missing:\n%s", got)
		}
	})
	t.Run("empty-name-uses-bar-title", func(t *testing.T) {
		got := render(t, DetailPage{SiteName: "看剧站"})
		if !strings.Contains(got, "<title>文章详情 - 看剧站</title>") {
			t.Errorf("empty-name title fallback missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-detail__title">文章详情</h1>`) {
			t.Errorf("empty-name h1 fallback missing:\n%s", got)
		}
	})
}

// TestRenderMeta asserts the SEO metadata (keywords, description, canonical,
// robots) is emitted once and escaped.
func TestRenderMeta(t *testing.T) {
	got := render(t, DetailPage{
		Title:       "文章名",
		Description: "合成描述",
		Keywords:    "标签A,标签B",
		Canonical:   "https://example.test/art/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/art/1.html"}},
		Art:         Art{Name: "文章名"},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="标签A,标签B">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art/1.html">`) {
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

// TestRenderCoverAndBlurb asserts the 2/3 book cover renders with the article
// name as alt text and falls back to the placeholder poster, and the blurb
// renders as escaped plain text.
func TestRenderCoverAndBlurb(t *testing.T) {
	got := render(t, DetailPage{
		Art: Art{
			Name:  "文章名",
			Pic:   "https://example.test/cover.jpg",
			Blurb: "简介 <b>正文</b> & 更多",
		},
	})

	if !strings.Contains(got, `<div class="k-detail__cover" style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;">`) {
		t.Errorf("2/3 book cover shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/cover.jpg" alt="文章名" loading="lazy" decoding="async">`) {
		t.Errorf("cover img missing:\n%s", got)
	}
	if strings.Contains(got, "<b>正文</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">简介 &lt;b&gt;正文&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped blurb missing:\n%s", got)
	}

	noPic := render(t, DetailPage{Art: Art{Name: "无图"}})
	if !strings.Contains(noPic, `<img src="/theme/kanju/images/placeholder/poster-1.svg" alt="无图" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster missing when pic absent:\n%s", noPic)
	}
}

// TestRenderTags asserts the tag row renders each tag and caps at 6 (v11
// `_tags|slice(0, 6)`), using the Classes array first.
func TestRenderTags(t *testing.T) {
	got := render(t, DetailPage{
		Art: Art{Name: "文章名", Classes: []string{"悬疑", "剧情", "都市", "爱情", "校园", "古装", "武侠"}},
	})

	for _, tag := range []string{"悬疑", "剧情", "古装"} {
		if !strings.Contains(got, `<span>`+tag+`</span>`) {
			t.Errorf("tag %q not rendered:\n%s", tag, got)
		}
	}
	if !strings.Contains(got, `<p class="k-detail__tags">`) {
		t.Errorf("tag row missing:\n%s", got)
	}
	// The 7th tag (武侠) is beyond the 6-item cap.
	if strings.Contains(got, `<span>武侠</span>`) {
		t.Errorf("7th tag must not render (slice(0,6)):\n%s", got)
	}
}

// TestRenderTagsClassFallback asserts the comma-split Class fallback is used
// when Classes is empty.
func TestRenderTagsClassFallback(t *testing.T) {
	got := render(t, DetailPage{Art: Art{Name: "文章名", Class: "悬疑,剧情"}})
	if !strings.Contains(got, `<span>悬疑</span><span>剧情</span>`) {
		t.Errorf("class fallback tags not rendered:\n%s", got)
	}
}

// TestRenderReadStartAndTOC asserts the 开始阅读 CTA and the 目录 chapter list
// render with the fixed native read route /art/{id}/{page}, and the chapter
// title falls back to "第N章".
func TestRenderReadStartAndTOC(t *testing.T) {
	got := render(t, DetailPage{
		Art: Art{
			ID:   7,
			Name: "文章名",
			Pages: []Chapter{
				{Page: 1, Title: "第一章"},
				{Page: 2},
			},
		},
	})

	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/art/7/1">开始阅读</a>`) {
		t.Errorf("read-start CTA missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-sec__title">目录</h2>`) {
		t.Errorf("TOC title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-toc__item" href="/art/7/1">第一章</a>`) {
		t.Errorf("first chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-toc__item" href="/art/7/2">第2章</a>`) {
		t.Errorf("untitled chapter fallback label missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the server-rendered placeholders appear with no
// pages, no tags and no blurb, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPage{Art: Art{Name: "文章名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "k-reader__start") {
		t.Errorf("read-start CTA must be absent with no pages:\n%s", got)
	}
	if strings.Contains(got, "k-toc") {
		t.Errorf("TOC must be absent with no pages:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tag row must be absent with no tags:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("blurb line must be absent with no blurb:\n%s", got)
	}
	if strings.Contains(got, "相关结果") {
		t.Errorf("related section must be absent when empty:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/theme/kanju/images/placeholder/poster-1.svg" alt="文章名" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster missing in empty state:\n%s", got)
	}
}

// TestRenderRelated asserts the related card grid renders with the book card
// and the url_art fallback, and the section is absent when Related is empty.
func TestRenderRelated(t *testing.T) {
	got := render(t, DetailPage{
		Art: Art{Name: "文章名"},
		Related: []Item{
			{ID: 3, Name: "相关一", Year: 2026, Area: "大陆"},
			{ID: 4, Name: "相关二", Remarks: "完结", Href: "https://example.test/art/4.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/art/3.html">`) {
		t.Errorf("related card url_art fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">相关一</span>`) {
		t.Errorf("related card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2026 · 大陆</span>`) {
		t.Errorf("related card meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="https://example.test/art/4.html">`) {
		t.Errorf("related card Href override missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">完结</span>`) {
		t.Errorf("related card remarks badge missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Canonical: "https://example.test/?a=1&b=2",
		Art: Art{
			ID:   5,
			Name: "文章名",
			Pages: []Chapter{
				{Page: 1, Title: "第一章"},
			},
		},
		Related: []Item{{ID: 9, Name: "相关", Href: "javascript:alert(1)"}},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/5/1"`) {
		t.Errorf("chapter href missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju art detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "看剧站",
		Title:       "文章名 - 看剧站",
		Description: "简介",
		Keywords:    "标签A,标签B",
		Canonical:   "https://example.test/art/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/art/1.html"}, {Lang: "en", Href: "/en/art/1.html"}},
		Art: Art{
			ID:       1,
			Name:     "文章名",
			Sub:      "副标题",
			Pic:      "https://example.test/cover.jpg",
			PicThumb: "https://example.test/cover-t.jpg",
			Remarks:  "连载中",
			Blurb:    "简介正文",
			Classes:  []string{"悬疑", "剧情"},
			Pages: []Chapter{
				{Page: 1, Title: "第一章"},
				{Page: 2},
			},
		},
		Related: []Item{{ID: 2, Name: "相关文章", Year: 2026, Area: "大陆"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"alternates"`, `"art"`, `"name"`, `"sub"`, `"pic"`, `"pic_thumb"`,
		`"remarks"`, `"blurb"`, `"classes"`, `"pages"`, `"page"`, `"related"`,
		`"year"`, `"area"`,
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

// TestDetailPageJSONZeroShape asserts an empty model still carries the always-
// present art object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Art is a value struct, so a zero DetailPage still carries the (empty) art
	// object; strings/slices with omitempty are dropped.
	want := `{"art":{"id":0,"name":""}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestDetailPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/art_detail/*.html.
func TestDetailPageTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
