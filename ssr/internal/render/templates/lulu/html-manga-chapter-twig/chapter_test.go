package mangachapter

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
		SiteName:    "噜噜漫画",
		Description: "合成漫画简介",
		Keywords:    "热血,冒险",
		Canonical:   "https://example.test/manga/1/1/2.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Manga: Manga{
			ID:     1,
			Name:   "测试漫画",
			Pic:    "https://example.test/cover/1.jpg",
			Points: 100,
			ChapterSources: []ChapterSource{
				{SID: 1, Name: "来源一", Chapters: []ChapterRef{
					{NID: 1, Name: "第1话 开始"},
					{NID: 2, Name: "第2话 出发"},
					{NID: 3, Name: "第3话 决斗"},
				}},
				{SID: 2, Name: "来源二", Chapters: []ChapterRef{
					{NID: 1, Name: "话1"},
					{NID: 2, Name: "话2"},
				}},
			},
		},
		Chapter: Chapter{
			SID:        1,
			NID:        2,
			Name:       "第2话 出发",
			SourceName: "来源一",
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
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">第2话 出发</h1>`) {
		t.Errorf("chapter title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-novel-compact__btn is-back" href="/manga/1.html" aria-label="返回" title="返回">`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="novel-reader-page__img" src="https://example.test/manga/1/1.jpg" alt="第2话 出发 1" loading="lazy" decoding="async">`) {
		t.Errorf("first page image missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="lulu-novel-reader__bar" aria-label="阅读操作">`) {
		t.Errorf("reader bottom bar missing:\n%s", got)
	}
}

func TestRenderMangaChapterMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>第2话 出发 - 测试漫画 - 噜噜漫画</title>") {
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
	if strings.Contains(got, "lulu-gate") {
		t.Errorf("unrestricted chapter must not render the unlock gate:\n%s", got)
	}
}

func TestRenderMangaChapterRestrictedUnlockGate(t *testing.T) {
	p := fullPage()
	p.Chapter.Restricted = true
	p.Chapter.Pages = nil
	got := render(t, p)

	if strings.Contains(got, `class="novel-reader-page__pages"`) {
		t.Errorf("restricted chapter must not render pages:\n%s", got)
	}
	for _, want := range []string{
		`data-k-unlock-gate data-mid="manga" data-dimension="view" data-id="1" data-sid="1" data-nid="2"`,
		`data-k-fail="解锁失败，请稍后重试"`,
		`data-k-pwd-fail="密码错误，请重试"`,
		`class="lulu-gate__icon lulu-gate__icon--points"`,
		`<p class="lulu-gate__title k-unlock__title">这部分内容需要解锁后才能阅读</p>`,
		`单次购买需 100 积分`,
		`<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`,
		`<a class="k-btn k-btn--outline" href="/user/buy">去充值</a>`,
		`<a class="k-btn k-btn--outline" href="/user/upgrade">升级会员</a>`,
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

	for _, want := range []string{
		`class="lulu-gate__icon lulu-gate__icon--vip"`,
		`会员专享`,
		`<a class="k-btn k-btn--primary" href="/user/upgrade">升级会员</a>`,
		`<a class="k-btn k-btn--outline" href="/user/buy">去充值</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("restricted vip-only gate %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "积分购买") {
		t.Errorf("zero-points gate must not render the buy button:\n%s", got)
	}
	if strings.Contains(got, "lulu-gate__icon--points") {
		t.Errorf("zero-points gate must use the vip icon tone:\n%s", got)
	}
}

func TestRenderMangaChapterPrevNext(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<a class="lulu-novel-reader__bar-item" href="/manga/1/1/1.html">上一章</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-novel-reader__bar-item" href="/manga/1/1/3.html">下一章</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}

	// First chapter (no prev) and last chapter (no next) render disabled spans.
	p := fullPage()
	p.Chapter.Prev = nil
	got = render(t, p)
	if strings.Contains(got, `>上一章</a>`) {
		t.Errorf("absent prev must not render a link:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">上一章</span>`) {
		t.Errorf("absent prev disabled span missing:\n%s", got)
	}

	p = fullPage()
	p.Chapter.Next = nil
	got = render(t, p)
	if strings.Contains(got, `>下一章</a>`) {
		t.Errorf("absent next must not render a link:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">下一章</span>`) {
		t.Errorf("absent next disabled span missing:\n%s", got)
	}
}

func TestRenderMangaChapterToc(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `3 / 3 话`) {
		t.Errorf("toc count missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-reader-toc__work" title="测试漫画">测试漫画</span>`) {
		t.Errorf("toc work missing:\n%s", got)
	}
	// Non-current chapters are links; the current chapter (nid=2) is a span.
	for _, link := range []string{`href="/manga/1/1/1.html"`, `href="/manga/1/1/3.html"`} {
		if !strings.Contains(got, link) {
			t.Errorf("toc link %q missing:\n%s", link, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-reader-toc__item is-current" aria-current="page">`) {
		t.Errorf("current toc item missing:\n%s", got)
	}
	if strings.Contains(got, `href="/manga/1/1/2.html"`) {
		t.Errorf("current toc item must be a span, not a link:\n%s", got)
	}
	// v11 zero-padding: loop.index below 10 renders 01..09.
	for _, pad := range []string{">01<", ">02<", ">03<"} {
		if !strings.Contains(got, pad) {
			t.Errorf("padded toc index %q missing:\n%s", pad, got)
		}
	}
	// Chapter titles are preserved.
	for _, name := range []string{"第1话 开始", "第2话 出发", "第3话 决斗"} {
		if !strings.Contains(got, name) {
			t.Errorf("toc chapter name %q missing:\n%s", name, got)
		}
	}
}

func TestRenderMangaChapterTocFallbackSource(t *testing.T) {
	// The current sid has no matching source → fall back to the first source.
	p := fullPage()
	p.Chapter.SID = 9 // no source with sid 9
	got := render(t, p)

	if !strings.Contains(got, `3 / 3 话`) {
		t.Errorf("toc must fall back to the first source when the sid is unmatched:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1/9/1.html"`) {
		t.Errorf("toc/prev/next must link into the current sid:\n%s", got)
	}
}

func TestRenderMangaChapterEscapes(t *testing.T) {
	const evil = `合成 <漫画> "标题" & 详情`
	got := render(t, ChapterPage{
		SiteName: "噜噜漫画",
		Manga: Manga{
			ID:   1,
			Name: evil,
			ChapterSources: []ChapterSource{
				{SID: 1, Chapters: []ChapterRef{{NID: 1, Name: evil}}},
			},
		},
		Chapter: Chapter{
			SID:   1,
			NID:   1,
			Name:  evil,
			Pages: []string{"https://example.test/a.jpg"},
		},
	})

	// h1 title is the chapter name, escaped.
	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"novel-reader-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped chapter name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// The compact bar book name is escaped text.
	if strings.Contains(got, `class="lulu-novel-compact__book"><漫画>`) {
		t.Errorf("raw markup in book name was not escaped:\n%s", got)
	}
	// The TOC name attribute carries the escaped chapter name.
	if !strings.Contains(got, `title="`+escaped+`"`) {
		t.Errorf("escaped toc name title attribute missing:\n%s", got)
	}
}

func TestRenderMangaChapterLinkEscaping(t *testing.T) {
	got := render(t, ChapterPage{
		SiteName:  "噜噜漫画",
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
		SiteName: "噜噜漫画",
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
	got := render(t, ChapterPage{})

	if !strings.Contains(got, "<title>第1章</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">第1章</h1>`) {
		t.Errorf("empty chapter h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="novel-reader-page__pages">`) {
		t.Errorf("empty pages div missing:\n%s", got)
	}
	if strings.Contains(got, "novel-reader-page__img") {
		t.Errorf("empty chapter must not render page images:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">上一章</span>`) {
		t.Errorf("empty prev disabled span missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">下一章</span>`) {
		t.Errorf("empty next disabled span missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无章节") {
		t.Errorf("empty toc placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `0 / 0 话`) {
		t.Errorf("empty toc count missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Back href falls back to /manga/0.html (v11 url_manga(_m.id) with id=0);
	// no hits counters render for id=0.
	if strings.Contains(got, `class="mac_hits hits"`) {
		t.Errorf("empty manga id must not render hits counters:\n%s", got)
	}
}

func TestMangaChapterHelpers(t *testing.T) {
	p := fullPage()

	if got, want := p.ChapterTitle(), "第2话 出发"; got != want {
		t.Errorf("ChapterTitle() = %q, want %q", got, want)
	}
	if got, want := p.Chapter.SIDOr(), 1; got != want {
		t.Errorf("SIDOr() = %d, want %d", got, want)
	}
	if got, want := p.Chapter.NIDOr(), 2; got != want {
		t.Errorf("NIDOr() = %d, want %d", got, want)
	}
	if got, want := p.ChapterCount(), 3; got != want {
		t.Errorf("ChapterCount() = %d, want %d", got, want)
	}
	if got, want := p.ChapterIndex(), 2; got != want {
		t.Errorf("ChapterIndex() = %d, want %d", got, want)
	}
	if got, want := p.PrevHref(), "/manga/1/1/1.html"; got != want {
		t.Errorf("PrevHref() = %q, want %q", got, want)
	}
	if got, want := p.NextHref(), "/manga/1/1/3.html"; got != want {
		t.Errorf("NextHref() = %q, want %q", got, want)
	}
	if got, want := p.ChapterHref(2, 5), "/manga/1/2/5.html"; got != want {
		t.Errorf("ChapterHref(2,5) = %q, want %q", got, want)
	}
	if got, want := p.Manga.Href(), "/manga/1.html"; got != want {
		t.Errorf("Manga.Href() = %q, want %q", got, want)
	}
	if !p.HasHits() {
		t.Errorf("positive id must report hits counters")
	}
	if p.HasRestricted() {
		t.Errorf("unrestricted chapter must not report restricted")
	}
	if !p.HasPages() {
		t.Errorf("chapter with pages must report pages")
	}
	if got, want := p.UnlockPoints(), 100; got != want {
		t.Errorf("UnlockPoints() = %d, want %d", got, want)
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
	if got, want := (ChapterPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画名"}, Chapter: Chapter{NID: 1, Name: "第1话"}}).DocTitle(), "第1话 - 漫画名 - 噜噜漫画"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if got, want := (ChapterPage{Manga: Manga{Name: "漫画名"}, Chapter: Chapter{NID: 1}}).DocTitle(), "第1章 - 漫画名"; got != want {
		t.Errorf("DocTitle() without site = %q, want %q", got, want)
	}
	if got, want := (ChapterPage{}).DocTitle(), "第1章"; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
}

func TestMangaChapterJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜漫画","description":"合成漫画简介","keywords":"热血,冒险","canonical":"https://example.test/manga/1/1/2.html","robots":"index,follow","lang":"zh-Hans","manga":{"id":1,"name":"测试漫画","pic":"https://example.test/cover/1.jpg","points":100,"chapter_sources":[{"sid":1,"name":"来源一","chapters":[{"nid":1,"name":"第1话 开始"},{"nid":2,"name":"第2话 出发"},{"nid":3,"name":"第3话 决斗"}]},{"sid":2,"name":"来源二","chapters":[{"nid":1,"name":"话1"},{"nid":2,"name":"话2"}]}]},"chapter":{"sid":1,"nid":2,"name":"第2话 出发","source_name":"来源一","pages":["https://example.test/manga/1/1.jpg","https://example.test/manga/1/2.jpg"],"prev":{"nid":1,"name":"第1话 开始"},"next":{"nid":3,"name":"第3话 决斗"}}}`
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
	p := ChapterPage{Manga: Manga{ID: 1, Name: "漫画名"}, Chapter: Chapter{NID: 1, Name: "第1话"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"points"`, `"chapter_sources"`, `"source_name"`, `"pages"`, `"restricted"`, `"prev"`, `"next"`, `"pic"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
