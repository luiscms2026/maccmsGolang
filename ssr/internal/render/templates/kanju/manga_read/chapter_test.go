package manga_read

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ChapterPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated chapter page for positive-path assertions.
func fullPage() ChapterPage {
	return ChapterPage{
		SiteName:    "看剧站",
		Description: "合成漫画简介",
		Keywords:    "热血,冒险",
		Canonical:   "https://example.test/manga/1/1/2.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Manga:       Manga{ID: 1, Name: "测试漫画", Points: 100},
		Chapter: Chapter{
			SID:  1,
			NID:  2,
			Name: "第2话 出发",
			Pages: []string{
				"https://example.test/manga/1/1.jpg",
				"https://example.test/manga/1/2.jpg",
			},
			Prev: &ChapterRef{NID: 1, Name: "第1话 开始"},
			Next: &ChapterRef{NID: 3, Name: "第3话 决斗"},
		},
	}
}

func TestRenderMangaChapterNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-reader k-reader--manga">`) {
		t.Errorf("kanju manga reader shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第2话 出发</h1>`) {
		t.Errorf("chapter title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">测试漫画</span>`) {
		t.Errorf("manga name missing from the back bar:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/manga/1.html" aria-label="返回">`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="k-reader__nav">`) {
		t.Errorf("reader bottom nav missing:\n%s", got)
	}
}

func TestRenderMangaChapterMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>第2话 出发 - 测试漫画 - 看剧站</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成漫画简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="热血,冒险">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/1/1/2.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}

	alt := render(t, ChapterPage{
		Alternates: []Alternate{{Lang: "en", Href: "/en/manga/1/1/2.html"}},
		Manga:      Manga{ID: 1, Name: "测试漫画"},
		Chapter:    Chapter{SID: 1, NID: 2},
	})
	if !strings.Contains(alt, `<link rel="alternate" hreflang="en" href="/en/manga/1/1/2.html">`) {
		t.Errorf("alternate link missing:\n%s", alt)
	}

	// v11 social_meta emits no og/twitter/json-ld for manga (manga is absent
	// from SocialMeta::KINDS); the chapter page must not render any.
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") || strings.Contains(got, "application/ld+json") {
		t.Errorf("manga chapter must not emit social cards / JSON-LD:\n%s", got)
	}
}

func TestRenderMangaChapterPages(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`src="https://example.test/manga/1/1.jpg" alt="第2话 出发 1"`,
		`src="https://example.test/manga/1/2.jpg" alt="第2话 出发 2"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page image %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<div class="k-reader__pages">`) {
		t.Errorf("pages container missing:\n%s", got)
	}
	if strings.Contains(got, "k-unlock") {
		t.Errorf("unrestricted chapter must not render the unlock gate:\n%s", got)
	}
}

func TestRenderMangaChapterRestrictedUnlockGate(t *testing.T) {
	p := fullPage()
	p.Chapter.Restricted = true
	p.Chapter.Pages = nil
	got := render(t, p)

	if strings.Contains(got, `class="k-reader__pages"`) {
		t.Errorf("restricted chapter must not render pages:\n%s", got)
	}
	for _, want := range []string{
		`data-k-unlock-gate data-mid="manga" data-dimension="view" data-id="1" data-sid="1" data-nid="2"`,
		`data-k-fail="解锁失败，请稍后重试"`,
		`<p class="k-unlock__title">这部分内容需要解锁后才能阅读</p>`,
		`<p class="k-unlock__hint">单次购买需 100 积分</p>`,
		`<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`,
		`<button type="button" class="k-btn" data-k-pay-open="points">去充值</button>`,
		`<button type="button" class="k-btn" data-k-pay-open="membership">升级会员</button>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("restricted unlock gate %q missing:\n%s", want, got)
		}
	}
}

func TestRenderMangaChapterRestrictedVipOnly(t *testing.T) {
	p := fullPage()
	p.Manga.Points = 0
	p.Chapter.Restricted = true
	p.Chapter.Pages = nil
	got := render(t, p)

	// kanju unlock_gate.twig always renders the 去充值 / 升级会员 buttons and
	// only drops the buy button + hint when points == 0 (no "会员专享" variant).
	for _, want := range []string{
		`<button type="button" class="k-btn" data-k-pay-open="points">去充值</button>`,
		`<button type="button" class="k-btn" data-k-pay-open="membership">升级会员</button>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("restricted vip-only gate %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "积分购买") {
		t.Errorf("zero-points gate must not render the buy button:\n%s", got)
	}
	if strings.Contains(got, "k-unlock__hint") {
		t.Errorf("zero-points gate must not render the points hint:\n%s", got)
	}
}

func TestRenderMangaChapterPrevNext(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<a class="k-btn" href="/manga/1/1/1.html">上一话</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/manga/1/1/3.html">下一话</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn" href="/manga/1.html">目录</a>`) {
		t.Errorf("toc (detail) link missing:\n%s", got)
	}

	// First chapter (no prev) and last chapter (no next) render disabled spans.
	p := fullPage()
	p.Chapter.Prev = nil
	got = render(t, p)
	if strings.Contains(got, `>上一话</a>`) {
		t.Errorf("absent prev must not render a link:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">上一话</span>`) {
		t.Errorf("absent prev disabled span missing:\n%s", got)
	}

	p = fullPage()
	p.Chapter.Next = nil
	got = render(t, p)
	if strings.Contains(got, `>下一话</a>`) {
		t.Errorf("absent next must not render a link:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">下一话</span>`) {
		t.Errorf("absent next disabled span missing:\n%s", got)
	}
}

func TestRenderMangaChapterNoCounters(t *testing.T) {
	// kanju chapter.twig renders no hidden hits/history counters (unlike the
	// default and lulu themes).
	got := render(t, fullPage())

	for _, marker := range []string{"mac_hits", "mac_ulog_set", "mac_guest_history"} {
		if strings.Contains(got, marker) {
			t.Errorf("kanju chapter page must not render %q counters:\n%s", marker, got)
		}
	}
}

func TestRenderMangaChapterEscapes(t *testing.T) {
	const evil = `合成 <漫画> "标题" & 详情`
	got := render(t, ChapterPage{
		SiteName: "看剧站",
		Manga:    Manga{ID: 1, Name: evil},
		Chapter: Chapter{
			SID:   1,
			NID:   1,
			Name:  evil,
			Pages: []string{"https://example.test/a.jpg"},
		},
	})

	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-reader__title\">"+escaped+"</h1>") {
		t.Errorf("escaped chapter name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// The back bar book name is escaped text.
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escaped+`</span>`) {
		t.Errorf("escaped manga name missing from the back bar:\n%s", got)
	}
	// The page image alt attribute carries the escaped chapter title.
	if !strings.Contains(got, `alt="`+escaped+` 1"`) {
		t.Errorf("escaped page alt text missing:\n%s", got)
	}
}

func TestRenderMangaChapterLinkEscaping(t *testing.T) {
	got := render(t, ChapterPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/manga/1/1/2.html?a=1&b=2",
		Manga:     Manga{ID: 1, Name: "漫画"},
		Chapter: Chapter{
			SID:   1,
			NID:   2,
			Name:  "第2话",
			Pages: []string{"https://example.test/manga/1/1.jpg?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/manga/1/1/2.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/manga/1/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in page image src not escaped:\n%s", got)
	}
}

func TestRenderMangaChapterUnsafeScheme(t *testing.T) {
	got := render(t, ChapterPage{
		SiteName: "看剧站",
		Manga:    Manga{ID: 1, Name: "漫画"},
		Chapter: Chapter{
			SID:   1,
			NID:   1,
			Name:  "第1话",
			Pages: []string{"javascript:alert(1)"},
		},
	})

	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in a URL attribute:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderMangaChapterEmptyState(t *testing.T) {
	got := render(t, ChapterPage{SiteName: "看剧站", Manga: Manga{ID: 1, Name: "漫画"}, Chapter: Chapter{SID: 1, NID: 1}})

	if !strings.Contains(got, "<title>第1章 - 漫画 - 看剧站</title>") {
		t.Errorf("empty chapter title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第1章</h1>`) {
		t.Errorf("empty chapter h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-reader__pages">`) {
		t.Errorf("empty pages div missing:\n%s", got)
	}
	if strings.Contains(got, "k-reader__img") {
		t.Errorf("empty chapter must not render page images:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">上一话</span>`) {
		t.Errorf("empty prev disabled span missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">下一话</span>`) {
		t.Errorf("empty next disabled span missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn" href="/manga/1.html">目录</a>`) {
		t.Errorf("empty toc link missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestMangaChapterHelpers(t *testing.T) {
	p := fullPage()

	if got, want := p.ChapterTitle(), "第2话 出发"; got != want {
		t.Errorf("ChapterTitle() = %q, want %q", got, want)
	}
	if got, want := p.Chapter.NIDOr(), int64(2); got != want {
		t.Errorf("NIDOr() = %d, want %d", got, want)
	}
	if got, want := p.MangaHref(), "/manga/1.html"; got != want {
		t.Errorf("MangaHref() = %q, want %q", got, want)
	}
	if got, want := p.ChapterHref(5), "/manga/1/1/5.html"; got != want {
		t.Errorf("ChapterHref(5) = %q, want %q", got, want)
	}
	if got, want := p.PrevHref(), "/manga/1/1/1.html"; got != want {
		t.Errorf("PrevHref() = %q, want %q", got, want)
	}
	if got, want := p.NextHref(), "/manga/1/1/3.html"; got != want {
		t.Errorf("NextHref() = %q, want %q", got, want)
	}
	if p.HasRestricted() {
		t.Errorf("unrestricted chapter must not report restricted")
	}
	if !p.HasPages() {
		t.Errorf("chapter with pages must report pages")
	}
	if got, want := p.UnlockPoints(), int64(100); got != want {
		t.Errorf("UnlockPoints() = %d, want %d", got, want)
	}
	if got, want := p.LangOr(), "zh-Hans"; got != want {
		t.Errorf("LangOr() = %q, want %q", got, want)
	}

	// Chapter title fallback (v11 T.t('read_chapter_n') 第{n}章).
	if got, want := (Chapter{}).Title(), "第1章"; got != want {
		t.Errorf("Chapter{}.Title() = %q, want %q", got, want)
	}
	if got, want := (Chapter{NID: 7}).Title(), "第7章"; got != want {
		t.Errorf("Chapter{NID:7}.Title() = %q, want %q", got, want)
	}
	if got, want := (Chapter{NID: 7, Name: "序章"}).Title(), "序章"; got != want {
		t.Errorf("Chapter{序章}.Title() = %q, want %q", got, want)
	}
}

func TestDocTitleFallback(t *testing.T) {
	// The kanju title block always emits the three parts joined by " - ".
	if got, want := (ChapterPage{SiteName: "看剧站", Manga: Manga{Name: "漫画名"}, Chapter: Chapter{NID: 1, Name: "第1话"}}).DocTitle(), "第1话 - 漫画名 - 看剧站"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if got, want := (ChapterPage{Manga: Manga{Name: "漫画名"}, Chapter: Chapter{NID: 1}}).DocTitle(), "第1章 - 漫画名 - "; got != want {
		t.Errorf("DocTitle() without site = %q, want %q", got, want)
	}
	if got, want := (ChapterPage{}).DocTitle(), "第1章 -  - "; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
}

func TestMangaChapterJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","description":"合成漫画简介","keywords":"热血,冒险","canonical":"https://example.test/manga/1/1/2.html","robots":"index,follow","lang":"zh-Hans","manga":{"id":1,"name":"测试漫画","points":100},"chapter":{"sid":1,"nid":2,"name":"第2话 出发","pages":["https://example.test/manga/1/1.jpg","https://example.test/manga/1/2.jpg"],"prev":{"nid":1,"name":"第1话 开始"},"next":{"nid":3,"name":"第3话 决斗"}}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ChapterPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestMangaChapterJSONOmittedWhenEmpty(t *testing.T) {
	p := ChapterPage{Manga: Manga{ID: 1, Name: "漫画名"}, Chapter: Chapter{SID: 1, NID: 1, Name: "第1话"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"points"`, `"pages"`, `"restricted"`, `"prev"`, `"next"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}

// TestMangaChapterTemplateName locks the lookup name: ParseFS names the
// template by its base name ("chapter.html"), the exact value the internal
// page API must return in page.Model.Template once the render embed glob
// includes templates/kanju/manga_read/*.html.
func TestMangaChapterTemplateName(t *testing.T) {
	if chapterTmpl.Name() != "chapter.html" {
		t.Errorf("template base name = %q, want %q", chapterTmpl.Name(), "chapter.html")
	}
	if chapterTmpl.Lookup("chapter.html") == nil {
		t.Errorf("Lookup(%q) is nil", "chapter.html")
	}
}
