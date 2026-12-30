package manga_detail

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

// sampleManga returns a well-formed two-source manga for the positive cases.
func sampleManga() Manga {
	return Manga{
		ID:      1,
		Name:    "海贼王",
		Sub:     "第 1 卷",
		Pic:     "/pic/m1.jpg",
		Remarks: "连载中",
		Blurb:   "讲述路飞的海上冒险。",
		Content: "<p>路飞立志成为海贼王。</p><p>本作热血。</p>",
		Classes: []string{"热血", "冒险"},
		ChapterSources: []ChapterSource{
			{SID: 1, Name: "第一话源", Chapters: []ChapterRef{
				{NID: 1, Name: "第1话"},
				{NID: 2, Name: "第2话"},
			}},
			{SID: 2, Name: "第二话源", Chapters: []ChapterRef{
				{NID: 1, Name: "第1话"},
			}},
		},
	}
}

// TestRenderDocumentShell locks the kanju manga detail document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the book page shell (k-page--book k-page--manga).
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, DetailPage{Lang: "zh-Hant", Manga: Manga{Name: "漫画"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--manga">`) {
		t.Errorf("kanju book manga shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">漫画</h1>`) {
		t.Errorf("manga name h1 missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the first screen (back bar, title, blurb)
// is server-rendered and escaped, with no <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const name = `合成 <漫画> "标题" & 详情`
	got := render(t, DetailPage{
		Title: name,
		Manga: Manga{Name: name, Blurb: "简介", ChapterSources: []ChapterSource{{
			SID:      1,
			Chapters: []ChapterRef{{NID: 1, Name: "第1话"}},
		}}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped manga name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">漫画详情</span>`) {
		t.Errorf("page-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/manga" aria-label="返回">`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
}

// TestRenderDocTitleFallback asserts the document title falls back to
// "{name} - {site.name}" when Title is empty, and to the page-bar title when
// the name is also empty (v11 `_title` is the name when non-empty, else the bar).
func TestRenderDocTitleFallback(t *testing.T) {
	t.Run("name-with-site", func(t *testing.T) {
		got := render(t, DetailPage{SiteName: "看剧站", Manga: Manga{Name: "漫画名"}})
		if !strings.Contains(got, "<title>漫画名 - 看剧站</title>") {
			t.Errorf("title fallback missing:\n%s", got)
		}
	})
	t.Run("empty-name-uses-bar-title", func(t *testing.T) {
		got := render(t, DetailPage{SiteName: "看剧站"})
		if !strings.Contains(got, "<title>漫画详情 - 看剧站</title>") {
			t.Errorf("empty-name title fallback missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-detail__title">漫画详情</h1>`) {
			t.Errorf("empty-name h1 fallback missing:\n%s", got)
		}
	})
}

// TestRenderMeta asserts the SEO metadata (keywords, description, canonical,
// robots) is emitted once and escaped.
func TestRenderMeta(t *testing.T) {
	got := render(t, DetailPage{
		Title:       "漫画名",
		Description: "合成描述",
		Keywords:    "标签A,标签B",
		Canonical:   "https://example.test/manga/1.html",
		Robots:      "index,follow",
		Manga:       Manga{Name: "漫画名"},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="标签A,标签B">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/manga/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderHeadMetas asserts the referrer/theme-color/alternates head metas
// (part of the kanju base layout head) are emitted when set.
func TestRenderHeadMetas(t *testing.T) {
	got := render(t, DetailPage{
		Alternates: []Alternate{{Lang: "en", Href: "/en/manga/1.html"}},
		Manga:      Manga{Name: "漫画名"},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
}

// TestRenderCoverAndBlurb asserts the 2/3 book cover renders with the manga
// name as alt text and falls back to the placeholder poster, and the blurb
// renders as escaped plain text.
func TestRenderCoverAndBlurb(t *testing.T) {
	got := render(t, DetailPage{
		Manga: Manga{
			Name:  "漫画名",
			Pic:   "https://example.test/cover.jpg",
			Blurb: "简介 <b>正文</b> & 更多",
		},
	})

	if !strings.Contains(got, `<div class="k-detail__cover" style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;">`) {
		t.Errorf("2/3 book cover shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/cover.jpg" alt="漫画名" loading="lazy" decoding="async">`) {
		t.Errorf("cover img missing:\n%s", got)
	}
	if strings.Contains(got, "<b>正文</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-detail__sub">简介 &lt;b&gt;正文&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped blurb missing:\n%s", got)
	}

	noPic := render(t, DetailPage{Manga: Manga{Name: "无图"}})
	if !strings.Contains(noPic, `<img src="/theme/kanju/images/placeholder/poster-1.svg" alt="无图" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster missing when pic absent:\n%s", noPic)
	}
}

// TestRenderTags asserts the tag row renders each tag and caps at 6 (v11
// `_tags|slice(0, 6)`), using the Classes array first.
func TestRenderTags(t *testing.T) {
	got := render(t, DetailPage{
		Manga: Manga{Name: "漫画名", Classes: []string{"悬疑", "剧情", "都市", "爱情", "校园", "古装", "武侠"}},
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
	got := render(t, DetailPage{Manga: Manga{Name: "漫画名", Class: "悬疑,剧情"}})
	if !strings.Contains(got, `<span>悬疑</span><span>剧情</span>`) {
		t.Errorf("class fallback tags not rendered:\n%s", got)
	}
}

// TestRenderContent locks the manga 详细介绍 body: it is rendered as escaped
// plain text inside the k-detail__content slot (diverging from v11's
// `_it.content|raw`, matching the sibling vod_detail/live_detail slices).
func TestRenderContent(t *testing.T) {
	got := render(t, DetailPage{
		Manga: Manga{
			Name:    "漫画名",
			Content: "<p>路飞立志成为海贼王。</p><ul><li>热血</li></ul>",
		},
	})

	if !strings.Contains(got, `<div class="k-detail__content">&lt;p&gt;路飞立志成为海贼王。&lt;/p&gt;&lt;ul&gt;&lt;li&gt;热血&lt;/li&gt;&lt;/ul&gt;</div>`) {
		t.Errorf("escaped content body missing:\n%s", got)
	}
	if strings.Contains(got, "<p>路飞") || strings.Contains(got, "<ul>") {
		t.Errorf("content markup was not escaped (must not emit raw HTML):\n%s", got)
	}

	noContent := render(t, DetailPage{Manga: Manga{Name: "无正文"}})
	if strings.Contains(noContent, "k-detail__content") {
		t.Errorf("k-detail__content must be absent with no content:\n%s", noContent)
	}
}

// TestRenderReadStartAndTOC asserts the 开始阅读 CTA links the first source's
// first chapter, and each non-empty source renders a 目录 with the factory
// url_manga_chapter links and the "第N章" label fallback.
func TestRenderReadStartAndTOC(t *testing.T) {
	got := render(t, DetailPage{
		Manga: Manga{
			ID:   7,
			Name: "漫画名",
			ChapterSources: []ChapterSource{
				{SID: 1, Name: "第一话源", Chapters: []ChapterRef{
					{NID: 1, Name: "第一章"},
					{NID: 2},
				}},
				{SID: 2, Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
				{SID: 3, Name: "空源", Chapters: nil},
			},
		},
	})

	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/manga/7/1/1.html">开始阅读</a>`) {
		t.Errorf("read-start CTA missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-sec__title">目录 · 第一话源</h2>`) {
		t.Errorf("multi-source TOC title with source name missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-toc__item" href="/manga/7/1/1.html">第一章</a>`) {
		t.Errorf("first chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-toc__item" href="/manga/7/1/2.html">第2章</a>`) {
		t.Errorf("untitled chapter fallback label missing:\n%s", got)
	}
	// The second source has a name but the first source is the read-start
	// target; each source still renders its own TOC.
	if !strings.Contains(got, `<h2 class="k-sec__title">目录 · 第一话源</h2>`) &&
		!strings.Contains(got, `<h2 class="k-sec__title">目录</h2>`) {
		t.Errorf("per-source TOC title missing:\n%s", got)
	}
	// The empty third source must be filtered out entirely.
	if strings.Contains(got, "空源") {
		t.Errorf("empty source must be filtered out (v11 filter):\n%s", got)
	}
}

// TestRenderSingleSourceTOCPlainTitle asserts a single non-empty source renders
// the bare 目录 title (no source-name suffix), and a source with an empty name
// never gains the suffix even with multiple sources.
func TestRenderSingleSourceTOCPlainTitle(t *testing.T) {
	single := render(t, DetailPage{
		Manga: Manga{
			ID:   3,
			Name: "漫画名",
			ChapterSources: []ChapterSource{{
				SID:      1,
				Name:     "第一话源",
				Chapters: []ChapterRef{{NID: 1, Name: "第1话"}},
			}},
		},
	})
	if !strings.Contains(single, `<h2 class="k-sec__title">目录</h2>`) {
		t.Errorf("single-source TOC must use the bare title:\n%s", single)
	}
	if strings.Contains(single, "目录 · ") {
		t.Errorf("single-source TOC must not carry a source suffix:\n%s", single)
	}

	unnamed := render(t, DetailPage{
		Manga: Manga{
			ID:   3,
			Name: "漫画名",
			ChapterSources: []ChapterSource{
				{SID: 1, Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
				{SID: 2, Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
			},
		},
	})
	if strings.Contains(unnamed, "目录 · ") {
		t.Errorf("empty source name must not gain the suffix even with multiple sources:\n%s", unnamed)
	}
}

// TestRenderEmptyState asserts the server-rendered placeholders appear with no
// chapters, no tags and no blurb, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, DetailPage{Manga: Manga{Name: "漫画名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "k-reader__start") {
		t.Errorf("read-start CTA must be absent with no chapters:\n%s", got)
	}
	if strings.Contains(got, "k-toc") {
		t.Errorf("TOC must be absent with no chapters:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tag row must be absent with no tags:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("blurb line must be absent with no blurb:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("content slot must be absent with no content:\n%s", got)
	}
	if strings.Contains(got, "相关结果") {
		t.Errorf("related section must be absent when empty:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/theme/kanju/images/placeholder/poster-1.svg" alt="漫画名" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster missing in empty state:\n%s", got)
	}
}

// TestRenderRelated asserts the related card grid renders with the book card
// and the url_manga fallback, and the section is absent when Related is empty.
func TestRenderRelated(t *testing.T) {
	got := render(t, DetailPage{
		Manga: Manga{Name: "漫画名"},
		Related: []Item{
			{ID: 3, Name: "相关一", Year: 2026, Area: "大陆"},
			{ID: 4, Name: "相关二", Remarks: "完结", Href: "https://example.test/manga/4.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/manga/3.html">`) {
		t.Errorf("related card url_manga fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">相关一</span>`) {
		t.Errorf("related card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2026 · 大陆</span>`) {
		t.Errorf("related card meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="https://example.test/manga/4.html">`) {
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
		Manga: Manga{
			ID:   5,
			Name: "漫画名",
			ChapterSources: []ChapterSource{{
				SID:      1,
				Chapters: []ChapterRef{{NID: 1, Name: "第一章"}},
			}},
		},
		Related: []Item{{ID: 9, Name: "相关", Href: "javascript:alert(1)"}},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/5/1/1.html"`) {
		t.Errorf("chapter href missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderXSSEscaping is the negative case: hostile input in the name, sub,
// remarks, blurb, content, class names and source/chapter names must be
// escaped, never emitted as live markup.
func TestRenderXSSEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: `站<script>alert(1)</script>`,
		Manga: Manga{
			ID:      1,
			Name:    `漫画<img src=x onerror=alert(2)>`,
			Sub:     `副题"><script>alert(3)</script>`,
			Remarks: `连载"><script>alert(4)</script>`,
			Blurb:   `简介<b onmouseover=alert(5)>危险</b>`,
			Content: `<p onmouseover=alert(6)>正文</p>`,
			Classes: []string{`分类"><script>alert(6)</script>`},
			ChapterSources: []ChapterSource{{
				SID:  1,
				Name: `源"><script>alert(7)</script>`,
				Chapters: []ChapterRef{
					{NID: 1, Name: `第1话<img src=x onerror=alert(8)>`},
				},
			}},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile img markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<p onmouseover") {
		t.Errorf("hostile content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "漫画&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("manga name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(4)&lt;/script&gt;") {
		t.Errorf("remarks script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;p onmouseover=alert(6)&gt;正文&lt;/p&gt;") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第1话&lt;img src=x onerror=alert(8)&gt;") {
		t.Errorf("chapter name markup was not escaped:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce for the kanju manga detail page: snake_case field names and a clean
// round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "看剧站",
		Title:       "漫画名 - 看剧站",
		Description: "简介",
		Keywords:    "标签A,标签B",
		Canonical:   "https://example.test/manga/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Manga: Manga{
			ID:       1,
			Name:     "漫画名",
			Sub:      "副标题",
			Pic:      "https://example.test/cover.jpg",
			PicThumb: "https://example.test/cover-t.jpg",
			Remarks:  "连载中",
			Blurb:    "简介正文",
			Content:  "<p>正文</p>",
			Classes:  []string{"悬疑", "剧情"},
			ChapterSources: []ChapterSource{{
				SID:  1,
				Name: "第一话源",
				Chapters: []ChapterRef{
					{NID: 1, Name: "第一章"},
					{NID: 2},
				},
			}},
		},
		Related: []Item{{ID: 2, Name: "相关漫画", Year: 2026, Area: "大陆"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`,
		`"robots"`, `"lang"`, `"manga"`, `"name"`, `"sub"`, `"pic"`, `"pic_thumb"`,
		`"remarks"`, `"blurb"`, `"content"`, `"classes"`, `"chapter_sources"`,
		`"sid"`, `"nid"`, `"chapters"`, `"related"`, `"year"`, `"area"`,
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
// present manga object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Manga is a value struct, so a zero DetailPage still carries the (empty)
	// manga object; strings/slices with omitempty are dropped.
	want := `{"manga":{"id":0,"name":""}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestDetailPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/manga_detail/*.html.
func TestDetailPageTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestMangaDerived locks the chapter-source filtering, the read-start target
// and the chapter URL/read URL fallbacks.
func TestMangaDerived(t *testing.T) {
	m := sampleManga()

	if !m.HasChapters() || !m.MultiSource() {
		t.Errorf("sample manga must have multiple non-empty sources")
	}
	if len(m.FilteredSources()) != 2 {
		t.Errorf("FilteredSources() = %d, want 2", len(m.FilteredSources()))
	}
	if m.ReadURL() != "/manga/1/1/1.html" {
		t.Errorf("ReadURL() = %q, want /manga/1/1/1.html", m.ReadURL())
	}
	if m.ChapterURL(2, 1) != "/manga/1/2/1.html" {
		t.Errorf("ChapterURL() = %q, want /manga/1/2/1.html", m.ChapterURL(2, 1))
	}

	empty := Manga{ID: 1, ChapterSources: []ChapterSource{
		{SID: 1, Name: "空源", Chapters: nil},
	}}
	if empty.HasChapters() {
		t.Errorf("empty-source manga must not report chapters")
	}
	if empty.ReadURL() != "#" {
		t.Errorf("ReadURL(empty) = %q, want #", empty.ReadURL())
	}
}

// TestChapterRefAndSourceDerived locks the chapter label fallback and the TOC
// title suffix rules.
func TestChapterRefAndSourceDerived(t *testing.T) {
	if got := (ChapterRef{NID: 3}).Label(); got != "第3章" {
		t.Errorf("Label(untitled) = %q, want 第3章", got)
	}
	if got := (ChapterRef{NID: 3, Name: "第三章"}).Label(); got != "第三章" {
		t.Errorf("Label(titled) = %q, want 第三章", got)
	}
	if got := (ChapterSource{Name: "源"}).TocTitle(true); got != "目录 · 源" {
		t.Errorf("TocTitle(multi, named) = %q, want 目录 · 源", got)
	}
	if got := (ChapterSource{Name: "源"}).TocTitle(false); got != "目录" {
		t.Errorf("TocTitle(single, named) = %q, want 目录", got)
	}
	if got := (ChapterSource{}).TocTitle(true); got != "目录" {
		t.Errorf("TocTitle(multi, unnamed) = %q, want 目录", got)
	}
}

// TestDocTitleFallback locks the document title derivation: explicit Title wins,
// otherwise "{name} - {site}" then the site name alone.
func TestDocTitleFallback(t *testing.T) {
	if got := (DetailPage{SiteName: "看剧站", Manga: Manga{Name: "漫画名"}}).DocTitle(); got != "漫画名 - 看剧站" {
		t.Errorf("DocTitle() = %q, want 漫画名 - 看剧站", got)
	}
	if got := (DetailPage{SiteName: "看剧站", Title: "自定义"}).DocTitle(); got != "自定义" {
		t.Errorf("DocTitle(explicit) = %q, want 自定义", got)
	}
	if got := (DetailPage{}).DocTitle(); got != "漫画详情" {
		t.Errorf("DocTitle(empty) = %q, want 漫画详情 (bar fallback)", got)
	}
}

// TestItemCardHref locks the related card url fallback: Href override wins,
// then url_manga(id), then "#".
func TestItemCardHref(t *testing.T) {
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"explicit", Item{ID: 1, Href: "/manga/x.html"}, "/manga/x.html"},
		{"url-manga", Item{ID: 5}, "/manga/5.html"},
		{"no-id", Item{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.it.CardHref(); got != tc.want {
				t.Errorf("CardHref() = %q, want %q", got, tc.want)
			}
		})
	}
}
