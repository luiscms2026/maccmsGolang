package art_read

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderDocumentShell locks the kanju article reader document shell: a
// standalone HTML document with the active language, the mobile viewport meta
// and the reader shell (k-page k-reader).
func TestRenderDocumentShell(t *testing.T) {
	got := render(t, Page{
		Lang:     "zh-Hant",
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 2, PageCount: 5, Title: "第二章"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hant">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-reader">`) {
		t.Errorf("kanju reader shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第二章</h1>`) {
		t.Errorf("chapter title h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">文章名</span>`) {
		t.Errorf("article name in back bar missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the first screen (back bar, chapter title,
// body, navigation) is server-rendered and escaped, with no <script>
// dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const name = `合成 <文章> "标题" & 详情`
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: name},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Title: "第一章", Content: "<p>正文</p>"},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;文章&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escaped+`</span>`) {
		t.Errorf("escaped article name missing from back bar:\n%s", got)
	}
	if strings.Contains(got, "<文章>") {
		t.Errorf("raw article name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第一章</h1>`) {
		t.Errorf("chapter title h1 missing:\n%s", got)
	}
}

// TestRenderDocTitle asserts the document title is exactly
// "{chapter title} - {art name} - {site name}" (v11 title block).
func TestRenderDocTitle(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 3, PageCount: 5, Title: "第三章"},
	})
	if !strings.Contains(got, "<title>第三章 - 文章名 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
}

// TestRenderDocTitleChapterFallback asserts an empty chapter title falls back
// to "第{page}章" in both the <title> and the h1 (v11 read_chapter_n).
func TestRenderDocTitleChapterFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 4, PageCount: 5},
	})
	if !strings.Contains(got, "<title>第4章 - 文章名 - 看剧站</title>") {
		t.Errorf("fallback chapter title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第4章</h1>`) {
		t.Errorf("fallback chapter title missing from h1:\n%s", got)
	}
}

// TestRenderMeta asserts the SEO metadata: keywords from tags joined by comma,
// description from "{name} {chapter title}" (meta_text 150), canonical and
// hreflang alternates.
func TestRenderMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/art/7/2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/7/2"},
			{Lang: "en", Href: "/en/art/7/2"},
		},
		Art: Art{
			ID:   7,
			Name: "文章名",
			Tags: []string{"悬疑", "剧情"},
		},
		ReadPage: ReadPage{Page: 2, PageCount: 5, Title: "第二章"},
	})

	if !strings.Contains(got, `<meta name="keywords" content="悬疑,剧情">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="文章名 第二章">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/7/2">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art/7/2">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art/7/2">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderMetaNoTagsAndDescriptionCollapse asserts the keywords meta is
// omitted when there are no tags, and that meta_text collapses whitespace in
// the description.
func TestRenderMetaNoTagsAndDescriptionCollapse(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章  名"},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Title: "第 一 章"},
	})
	if strings.Contains(got, "keywords") {
		t.Errorf("keywords meta must be omitted with no tags:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="文章 名 第 一 章">`) {
		t.Errorf("whitespace-collapsed description missing:\n%s", got)
	}
}

// TestRenderMetaDescriptionTruncation asserts the description is truncated to
// 150 UTF-8 code points (v11 meta_text(150)).
func TestRenderMetaDescriptionTruncation(t *testing.T) {
	long := strings.Repeat("字", 200)
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: long},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Title: "第一章"},
	})

	want := strings.Repeat("字", 150)
	if !strings.Contains(got, `<meta name="description" content="`+want+`">`) {
		t.Errorf("description not truncated to 150 runes:\n%s", got)
	}
	if strings.Contains(got, `<meta name="description" content="`+long+`">`) {
		t.Errorf("description was not truncated:\n%s", got)
	}
}

// TestRenderReaderBody asserts the chapter body is rendered verbatim as trusted
// HTML (v11 content|content_img_url|raw) with the "page / page_count" progress
// line.
func TestRenderReaderBody(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{
			Page:      2,
			PageCount: 5,
			Title:     "第二章",
			Content:   `<p>正文 <em>重点</em> &amp; 更多</p><img src="/upload/a.jpg" alt="图">`,
		},
	})

	if !strings.Contains(got, `<p class="k-reader__meta">2 / 5</p>`) {
		t.Errorf("progress line missing:\n%s", got)
	}
	// Raw HTML must pass through verbatim (template.HTML), not be escaped.
	if !strings.Contains(got, `<div class="k-detail__content k-reader__content"><p>正文 <em>重点</em> &amp; 更多</p><img src="/upload/a.jpg" alt="图"></div>`) {
		t.Errorf("chapter body HTML not emitted verbatim:\n%s", got)
	}
}

// TestRenderNote asserts the chapter note renders as escaped plain text only
// when non-empty, and is absent when empty.
func TestRenderNote(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Note: `备注 <b>内容</b> & 更多`},
	})

	if !strings.Contains(got, `<p class="k-reader__note">备注 &lt;b&gt;内容&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped note missing:\n%s", got)
	}
	if strings.Contains(got, "<b>内容</b>") {
		t.Errorf("note markup was not escaped:\n%s", got)
	}

	noNote := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Content: "<p>正文</p>"},
	})
	if strings.Contains(noNote, "k-reader__note") {
		t.Errorf("note must be absent when empty:\n%s", noNote)
	}
}

// TestRenderUnlockGate asserts the restricted chapter renders the unlock gate
// with the article mid/dimension/id/sid/nid and the point-price hint + buy
// button only when points > 0.
func TestRenderUnlockGate(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art: Art{
			ID:   7,
			Name: "文章名",
			Purchase: Purchase{
				Points: 100,
			},
		},
		ReadPage: ReadPage{Page: 2, PageCount: 5, Title: "第二章", Restricted: true},
	})

	if !strings.Contains(got, `<div class="k-unlock" data-k-unlock-gate data-mid="art" data-dimension="view" data-id="7" data-sid="2" data-nid="0" data-k-fail="解锁失败，请稍后重试">`) {
		t.Errorf("unlock gate shell/data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-unlock__title">这部分内容需要解锁后才能阅读</p>`) {
		t.Errorf("unlock title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-unlock__hint">单次购买需 100 积分</p>`) {
		t.Errorf("unlock points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`) {
		t.Errorf("unlock buy button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn" data-k-pay-open="points">去充值</button>`) {
		t.Errorf("recharge button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn" data-k-pay-open="membership">升级会员</button>`) {
		t.Errorf("upgrade button missing:\n%s", got)
	}
}

// TestRenderUnlockGateFree asserts a free restricted chapter (points == 0)
// renders the gate without the point-price hint and buy button (v11
// `_points > 0` guard).
func TestRenderUnlockGateFree(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Restricted: true},
	})

	if !strings.Contains(got, `data-k-unlock-gate`) {
		t.Errorf("unlock gate missing:\n%s", got)
	}
	if strings.Contains(got, "k-unlock__hint") {
		t.Errorf("points hint must be absent when free:\n%s", got)
	}
	if strings.Contains(got, "data-k-unlock>") {
		t.Errorf("buy button must be absent when free:\n%s", got)
	}
}

// TestRenderRestrictedHidesContent asserts a restricted chapter never renders
// the raw content or note (they are blanked by v11 ArtPublicService and the
// gate replaces them).
func TestRenderRestrictedHidesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art: Art{
			ID:   7,
			Name: "文章名",
			Purchase: Purchase{
				Points: 50,
			},
		},
		ReadPage: ReadPage{
			Page:       1,
			PageCount:  3,
			Restricted: true,
			Content:    "不应出现",
			Note:       "也不应出现",
		},
	})

	if strings.Contains(got, "k-reader__content") {
		t.Errorf("content must not render when restricted:\n%s", got)
	}
	if strings.Contains(got, "k-reader__note") {
		t.Errorf("note must not render when restricted:\n%s", got)
	}
	if strings.Contains(got, "不应出现") {
		t.Errorf("restricted content/note leaked:\n%s", got)
	}
}

// TestRenderNav asserts the prev/contents/next navigation: real links when the
// neighbours exist, disabled spans at the first/last chapter, and the 目录 link
// targeting the article detail page.
func TestRenderNav(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 2, PageCount: 3, Prev: intPtr(1), Next: intPtr(3)},
	})

	if !strings.Contains(got, `<a class="k-btn" href="/art/7/1">上一章</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn" href="/art/7.html">目录</a>`) {
		t.Errorf("toc link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/art/7/3">下一章</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
}

// TestRenderNavBounds asserts the first chapter renders a disabled 上一章 span
// and the last chapter a disabled 下一章 span (v11 `_p.prev|default(null)` /
// `_p.next|default(null)`).
func TestRenderNavBounds(t *testing.T) {
	first := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 1, PageCount: 3, Next: intPtr(2)},
	})
	if !strings.Contains(first, `<span class="k-btn" aria-disabled="true">上一章</span>`) {
		t.Errorf("disabled prev span missing at first chapter:\n%s", first)
	}
	if strings.Contains(first, `>上一章</a>`) {
		t.Errorf("first chapter must not render a real prev link:\n%s", first)
	}

	last := render(t, Page{
		SiteName: "看剧站",
		Art:      Art{ID: 7, Name: "文章名"},
		ReadPage: ReadPage{Page: 3, PageCount: 3, Prev: intPtr(2)},
	})
	if !strings.Contains(last, `<span class="k-btn" aria-disabled="true">下一章</span>`) {
		t.Errorf("disabled next span missing at last chapter:\n%s", last)
	}
	if !strings.Contains(last, `<a class="k-btn" href="/art/7/2">上一章</a>`) {
		t.Errorf("prev link missing at last chapter:\n%s", last)
	}
}

// TestRenderEmptyState asserts the server-rendered defaults with an empty
// reader: page 1 / 1, the "第1章" title fallback, no note, no nav links and no
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Art: Art{ID: 7, Name: "文章名"}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-reader__meta">1 / 1</p>`) {
		t.Errorf("default progress line missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第1章</h1>`) {
		t.Errorf("default chapter title missing:\n%s", got)
	}
	if strings.Contains(got, "k-reader__note") {
		t.Errorf("note must be absent when empty:\n%s", got)
	}
	// No prev/next when the chapter has no neighbours.
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">上一章</span>`) {
		t.Errorf("disabled prev span missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">下一章</span>`) {
		t.Errorf("disabled next span missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/art/7/2?a=1&b=2",
		Art:       Art{ID: 7, Name: "文章名"},
		ReadPage:  ReadPage{Page: 2, PageCount: 3, Prev: intPtr(1), Next: intPtr(3)},
	})

	if !strings.Contains(got, `href="https://example.test/art/7/2?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/7/1"`) {
		t.Errorf("prev href missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/7/3"`) {
		t.Errorf("next href missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderCanonicalNeutralized asserts an unsafe canonical scheme is
// neutralized by html/template's URL sanitizer.
func TestRenderCanonicalNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "javascript:alert(1)",
		Art:       Art{ID: 7, Name: "文章名"},
		ReadPage:  ReadPage{Page: 1, PageCount: 3},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe canonical scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe canonical scheme not neutralized:\n%s", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang) are applied when
// fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Art: Art{ID: 7, Name: "文章名"}})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// snake_case field names, the `art`/`read_page` nesting, the `purchase.points`
// price and the nullable prev/next, with a clean round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "看剧站",
		Lang:      "zh-Hans",
		Canonical: "/art/7/2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/7/2"},
			{Lang: "en", Href: "/en/art/7/2"},
		},
		Art: Art{
			ID:   7,
			Name: "文章名",
			Tags: []string{"悬疑", "剧情"},
			Purchase: Purchase{
				Points: 100,
			},
		},
		ReadPage: ReadPage{
			Page:       2,
			PageCount:  5,
			Title:      "第二章",
			Note:       "备注",
			Content:    "<p>正文</p>",
			Restricted: false,
			Prev:       intPtr(1),
			Next:       intPtr(3),
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"lang"`, `"canonical"`, `"alternates"`,
		`"art"`, `"id"`, `"name"`, `"tags"`, `"purchase"`, `"points"`,
		`"read_page"`, `"page"`, `"page_count"`, `"title"`, `"note"`,
		`"content"`, `"restricted"`, `"prev"`, `"next"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONNullablePrevNext asserts prev/next serialize as JSON null at the
// first/last chapter (v11 `null`), not as 0 or omitted.
func TestPageJSONNullablePrevNext(t *testing.T) {
	b, err := json.Marshal(Page{Art: Art{ID: 7, Name: "文章名"}, ReadPage: ReadPage{Page: 1, PageCount: 3}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"prev":null`) {
		t.Errorf("prev must serialize as null:\n%s", s)
	}
	if !strings.Contains(s, `"next":null`) {
		t.Errorf("next must serialize as null:\n%s", s)
	}
}

// TestPageJSONZeroShape asserts an empty model still carries the always-present
// art and read_page objects (never omitted) so the wire shape is stable.
func TestPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"art":{"id":0,"name":"","purchase":{"points":0}},"read_page":{"page":0,"page_count":0,"restricted":false,"prev":null,"next":null}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageHelpers locks the fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (Page{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (ReadPage{Page: 0}).PageOr(); got != 1 {
		t.Errorf("PageOr empty = %d, want 1", got)
	}
	if got := (ReadPage{Page: 4}).PageOr(); got != 4 {
		t.Errorf("PageOr override = %d, want 4", got)
	}
	if got := (ReadPage{PageCount: 0}).PageCountOr(); got != 1 {
		t.Errorf("PageCountOr empty = %d, want 1", got)
	}
	if got := (ReadPage{Page: 2}).TitleOr(); got != "第2章" {
		t.Errorf("TitleOr empty = %q, want 第2章", got)
	}
	if got := (ReadPage{Page: 2, Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (Page{Art: Art{ID: 7}}).ArtURL(); got != "/art/7.html" {
		t.Errorf("ArtURL = %q, want /art/7.html", got)
	}
	if got := ChapterURL(7, 3); got != "/art/7/3" {
		t.Errorf("ChapterURL = %q, want /art/7/3", got)
	}
	if got := (Page{Art: Art{Name: "文章名", Tags: []string{"a", "b"}}}).Keywords(); got != "a,b" {
		t.Errorf("Keywords = %q, want a,b", got)
	}
	if got := (Page{Art: Art{Name: "文章名"}, ReadPage: ReadPage{Page: 2}}).MetaDescription(); got != "文章名 第2章" {
		t.Errorf("MetaDescription = %q, want 文章名 第2章", got)
	}
	if got := (Page{Art: Art{Name: "文章名", Purchase: Purchase{Points: 100}}}).UnlockPointsText(); got != "单次购买需 100 积分" {
		t.Errorf("UnlockPointsText = %q, want 单次购买需 100 积分", got)
	}
	if got := (Page{}).UnlockPointsText(); got != "" {
		t.Errorf("UnlockPointsText free = %q, want empty", got)
	}
	if got := (Page{SiteName: "站", Art: Art{Name: "文"}, ReadPage: ReadPage{Page: 1}}).DocTitle(); got != "第1章 - 文 - 站" {
		t.Errorf("DocTitle = %q, want 第1章 - 文 - 站", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("read.html"), the name the shared renderer must dispatch on
// once it learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if readTmpl.Name() != "read.html" {
		t.Errorf("template base name = %q, want %q", readTmpl.Name(), "read.html")
	}
	if readTmpl.Lookup("read.html") == nil {
		t.Errorf("Lookup(%q) is nil", "read.html")
	}
}
