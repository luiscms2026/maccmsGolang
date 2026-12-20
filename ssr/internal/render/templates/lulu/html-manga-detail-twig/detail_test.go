package mangadetail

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

// fullPage returns a populated manga detail page for positive-path assertions.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:    "噜噜漫画",
		Title:       "测试漫画 - 噜噜漫画",
		Description: "合成漫画简介",
		Keywords:    "热血,冒险",
		Canonical:   "https://example.test/manga/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		BackHref:    "/manga",
		Manga: Manga{
			ID:        1,
			Name:      "测试漫画",
			Pic:       "https://example.test/cover/1.jpg",
			PicThumb:  "https://example.test/thumb/1.jpg",
			Remarks:   "连载中",
			Blurb:     "这是一个测试漫画的简介",
			Author:    "测试作者",
			Writer:    "测试作者2",
			Hits:      456,
			UpdatedAt: "2025-02-02 12:00:00",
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
		PopupAds: []AdItem{{URL: "https://ad.test/1", Label: "弹窗广告", Image: "https://ad.test/1.jpg"}},
	}
}

func TestRenderMangaDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<h1>测试漫画</h1>") {
		t.Errorf("manga name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<a class="novel-detail-page__primary-action" href="/manga/1/1/1.html">开始阅读</a>`) {
		t.Errorf("read action link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-novel-compact__btn is-back" href="/manga"`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="返回上一层"`) {
		t.Errorf("back button aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-detail-page__eyebrow">漫画详情</p>`) {
		t.Errorf("manga eyebrow missing:\n%s", got)
	}
}

func TestRenderMangaDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>测试漫画 - 噜噜漫画</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成漫画简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="热血,冒险">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}

	// v11 social_meta emits no og/twitter/json-ld for manga (manga is absent
	// from SocialMeta::KINDS); the detail page must not render any.
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") || strings.Contains(got, "application/ld+json") {
		t.Errorf("manga detail must not emit social cards / JSON-LD:\n%s", got)
	}
}

func TestRenderMangaDetailMetadataRows(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<dt>作者</dt>") {
		t.Errorf("author row missing:\n%s", got)
	}
	if !strings.Contains(got, `<dd title="测试作者">测试作者</dd>`) {
		t.Errorf("author value missing:\n%s", got)
	}
	if !strings.Contains(got, "<dt>最新章节</dt>") {
		t.Errorf("latest chapter row missing:\n%s", got)
	}
	if !strings.Contains(got, "第3话 决斗") {
		t.Errorf("latest chapter title missing:\n%s", got)
	}
	if !strings.Contains(got, "<dt>更新时间</dt>") {
		t.Errorf("updated-at row missing:\n%s", got)
	}
	if !strings.Contains(got, "2025-02-02 12:00:00") {
		t.Errorf("updated-at value missing:\n%s", got)
	}
	if !strings.Contains(got, "<dt>浏览</dt>") {
		t.Errorf("hits row missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-hits-mid="12"`) {
		t.Errorf("hits data-mac-hits-mid must be 12 (manga mid):\n%s", got)
	}
	if !strings.Contains(got, `data-mac-hits-id="1">456<`) {
		t.Errorf("hits value or data-mac-hits-id missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>漫画</span>`) {
		t.Errorf("漫画 badge missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>连载中</span>") {
		t.Errorf("remarks badge missing:\n%s", got)
	}

	// Author / latest / updated rows are omitted when absent.
	empty := render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画"}})
	for _, row := range []string{"<dt>作者</dt>", "<dt>最新章节</dt>", "<dt>更新时间</dt>"} {
		if strings.Contains(empty, row) {
			t.Errorf("absent %s row must not render:\n%s", row, empty)
		}
	}
	// The 浏览 row is unconditional.
	if !strings.Contains(empty, "<dt>浏览</dt>") {
		t.Errorf("hits row must always render:\n%s", empty)
	}
}

func TestRenderMangaDetailAuthorWriterFallback(t *testing.T) {
	got := render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画", Writer: "作者B"}})
	if !strings.Contains(got, `<dd title="作者B">作者B</dd>`) {
		t.Errorf("writer fallback for author missing:\n%s", got)
	}
}

func TestRenderMangaDetailIntroFallback(t *testing.T) {
	// blurb empty → content used.
	got := render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画", Content: "正文简介"}})
	if !strings.Contains(got, "正文简介") {
		t.Errorf("content fallback for intro missing:\n%s", got)
	}
	if strings.Contains(got, `class="novel-detail-page__intro is-empty"`) {
		t.Errorf("intro must not be marked empty when content is present:\n%s", got)
	}

	// both empty → 暂无简介 + is-empty.
	got = render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画"}})
	if !strings.Contains(got, "暂无简介") {
		t.Errorf("empty intro placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-detail-page__intro is-empty"`) {
		t.Errorf("empty intro is-empty class missing:\n%s", got)
	}
}

func TestRenderMangaDetailDirectory(t *testing.T) {
	got := render(t, fullPage())

	// Two sources with chapters → one directory section per source, titled by
	// source name (v11 `_srcs|length > 1 and src.name != ''`).
	if !strings.Contains(got, `<h2 id="manga-dir-title-1" class="vv-section-layout__title">来源一</h2>`) {
		t.Errorf("first source directory title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="manga-dir-title-2" class="vv-section-layout__title">来源二</h2>`) {
		t.Errorf("second source directory title missing:\n%s", got)
	}
	if !strings.Contains(got, "3 / 3 话") {
		t.Errorf("first source chapter count missing:\n%s", got)
	}
	if !strings.Contains(got, "2 / 2 话") {
		t.Errorf("second source chapter count missing:\n%s", got)
	}
	// Chapter links carry the source sid.
	for _, link := range []string{`href="/manga/1/1/1.html"`, `href="/manga/1/1/3.html"`, `href="/manga/1/2/1.html"`, `href="/manga/1/2/2.html"`} {
		if !strings.Contains(got, link) {
			t.Errorf("chapter link %q missing:\n%s", link, got)
		}
	}
	// Zero-padding by loop.index below 10.
	for _, pad := range []string{">01<", ">02<", ">03<"} {
		if !strings.Contains(got, pad) {
			t.Errorf("padded chapter index %q missing:\n%s", pad, got)
		}
	}
	// Chapter names are preserved.
	for _, name := range []string{"第1话 开始", "第2话 出发", "第3话 决斗", "话1", "话2"} {
		if !strings.Contains(got, name) {
			t.Errorf("chapter name %q missing:\n%s", name, got)
		}
	}
}

func TestRenderMangaDetailDirectorySingleSource(t *testing.T) {
	p := fullPage()
	p.Manga.ChapterSources = []ChapterSource{
		{SID: 1, Chapters: []ChapterRef{
			{NID: 1, Name: "第1话"},
			{NID: 2, Name: "第2话"},
		}},
	}
	got := render(t, p)

	// Single source → "全部章节" title (v11 `_srcs|length > 1` guard).
	if !strings.Contains(got, `>全部章节</h2>`) {
		t.Errorf("single-source directory title must be 全部章节:\n%s", got)
	}
	if !strings.Contains(got, "2 / 2 话") {
		t.Errorf("single-source chapter count missing:\n%s", got)
	}
	// Read action links the first source's first chapter.
	if !strings.Contains(got, `<a class="novel-detail-page__primary-action" href="/manga/1/1/1.html">开始阅读</a>`) {
		t.Errorf("read action must link the first source's first chapter:\n%s", got)
	}
}

func TestRenderMangaDetailDirectoryUnnamedSource(t *testing.T) {
	p := fullPage()
	p.Manga.ChapterSources = []ChapterSource{
		{SID: 1, Name: "来源一", Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
		{SID: 2, Name: "", Chapters: []ChapterRef{{NID: 1, Name: "话1"}}},
	}
	got := render(t, p)

	// Named source keeps its name; the unnamed source falls back to 全部章节.
	if !strings.Contains(got, `>来源一</h2>`) {
		t.Errorf("named source title missing:\n%s", got)
	}
	if !strings.Contains(got, `>全部章节</h2>`) {
		t.Errorf("unnamed source must fall back to 全部章节:\n%s", got)
	}
}

func TestRenderMangaDetailEmptySourcesFiltered(t *testing.T) {
	// A source with no chapters is filtered out of the directory and does not
	// count toward the "start reading" source (v11 `|filter` + `|first`).
	p := fullPage()
	p.Manga.ChapterSources = []ChapterSource{
		{SID: 9, Chapters: nil},
		{SID: 3, Name: "有效来源", Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
	}
	got := render(t, p)

	if strings.Contains(got, "sid 9") || strings.Contains(got, `href="/manga/1/9/`) {
		t.Errorf("empty source must be filtered out of the directory:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="manga-dir-title-1" class="vv-section-layout__title">全部章节</h2>`) {
		t.Errorf("filtered directory title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="novel-detail-page__primary-action" href="/manga/1/3/1.html">开始阅读</a>`) {
		t.Errorf("read action must use the first non-empty source:\n%s", got)
	}
}

func TestRenderMangaDetailEscapes(t *testing.T) {
	const evil = `合成 <漫画> "标题" & 详情`
	got := render(t, DetailPage{
		SiteName: "噜噜漫画",
		Manga: Manga{
			Name:    evil,
			Remarks: "备注 <u>下划线</u>",
			Blurb:   "简介 <b>加粗</b>",
			Author:  "作者 <i>斜体</i>",
			ChapterSources: []ChapterSource{
				{SID: 1, Chapters: []ChapterRef{{NID: 1, Name: "章节 <i>斜体</i>"}}},
			},
		},
	})

	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1>"+escaped+"</h1>") {
		t.Errorf("escaped manga name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>加粗</b>") {
		t.Errorf("blurb markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &lt;b&gt;加粗&lt;/b&gt;") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "作者 <i>斜体</i>") {
		t.Errorf("author markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "章节 <i>斜体</i>") {
		t.Errorf("chapter name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "章节 &lt;i&gt;斜体&lt;/i&gt;") {
		t.Errorf("escaped chapter name missing:\n%s", got)
	}
}

func TestRenderMangaDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "噜噜漫画",
		Canonical: "https://example.test/manga/1.html?a=1&b=2",
		Manga: Manga{
			ID:   1,
			Name: "漫画",
			Pic:  "https://example.test/cover/1.jpg?x=1&y=2",
			ChapterSources: []ChapterSource{
				{SID: 1, Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
			},
		},
		PopupAds: []AdItem{{Label: "广告", Image: "https://ad.test/i.jpg?a=1&b=2", URL: "https://ad.test/c?a=1&b=2"}},
	})

	if !strings.Contains(got, `href="https://example.test/manga/1.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/cover/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in cover src not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://ad.test/c?a=1&amp;b=2"`) {
		t.Errorf("ampersand in popup ad href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://ad.test/i.jpg?a=1&amp;b=2"`) {
		t.Errorf("ampersand in popup ad image src not escaped:\n%s", got)
	}
}

func TestRenderMangaDetailUnsafeScheme(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜漫画",
		Manga: Manga{
			ID:   1,
			Name: "漫画",
			Pic:  "javascript:alert(1)",
			ChapterSources: []ChapterSource{
				{SID: 1, Chapters: []ChapterRef{{NID: 1, Name: "第1话"}}},
			},
		},
		PopupAds: []AdItem{{Label: "广告", Image: "javascript:alert(2)", URL: "javascript:alert(3)"}},
	})

	if strings.Contains(got, `src="javascript:`) || strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in a URL attribute:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderMangaDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{})

	if !strings.Contains(got, "<title>漫画详情</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1>未命名漫画</h1>") {
		t.Errorf("empty manga h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("empty cover placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无简介") {
		t.Errorf("empty intro placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无章节") {
		t.Errorf("empty directory placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `<a class="novel-detail-page__primary-action"`) {
		t.Errorf("empty manga must render a disabled read action, not a link:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-detail-page__primary-action is-disabled" aria-disabled="true">开始阅读</span>`) {
		t.Errorf("disabled read action missing:\n%s", got)
	}
	// Empty directory renders the bare section without a header/title.
	if strings.Contains(got, "vv-section-layout__title") {
		t.Errorf("empty directory must not render a section title:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Back href falls back to /manga (v11 back_href default).
	if !strings.Contains(got, `class="lulu-novel-compact__btn is-back" href="/manga"`) {
		t.Errorf("empty back href must fall back to /manga:\n%s", got)
	}
}

func TestRenderMangaDetailNopicDetection(t *testing.T) {
	cases := []struct {
		name  string
		manga Manga
	}{
		{"db placeholder", Manga{Name: "漫画", Pic: "[db:123]"}},
		{"nopic name", Manga{Name: "漫画", Pic: "https://x/nopic.jpg"}},
		{"no_pic name", Manga{Name: "漫画", Pic: "https://x/no_pic.jpg"}},
		{"nopic prefix", Manga{Name: "漫画", Pic: "https://x/nopic.1.jpg"}},
		{"no_pic prefix", Manga{Name: "漫画", Pic: "https://x/no_pic.1.jpg"}},
		{"empty pic", Manga{Name: "漫画"}},
	}
	for _, c := range cases {
		if got := c.manga.Cover(); got != "" {
			t.Errorf("%s: Cover() = %q, want empty (placeholder)", c.name, got)
		}
	}

	if got, want := (Manga{Name: "漫画", Pic: "https://x/real.jpg"}).Cover(), "https://x/real.jpg"; got != want {
		t.Errorf("valid pic Cover() = %q, want %q", got, want)
	}
	if got, want := (Manga{Name: "漫画", PicThumb: "https://x/thumb.jpg"}).Cover(), "https://x/thumb.jpg"; got != want {
		t.Errorf("pic_thumb fallback Cover() = %q, want %q", got, want)
	}

	got := render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画", Pic: "https://x/nopic.jpg"}})
	if !strings.Contains(got, "暂无封面") {
		t.Errorf("nopic cover must render the placeholder:\n%s", got)
	}
	if strings.Contains(got, "nopic.jpg") {
		t.Errorf("nopic cover must not be emitted as an image src:\n%s", got)
	}
}

func TestRenderMangaDetailPopAd(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "噜噜漫画",
		Manga:    Manga{Name: "漫画"},
		PopupAds: []AdItem{
			{Label: "无图弹窗"},
			{Label: "弹窗一", Image: "https://ad.test/pop.jpg", URL: "https://ad.test/click"},
		},
	})

	if strings.Contains(got, "无图弹窗") {
		t.Errorf("image-less popup ad must be filtered out:\n%s", got)
	}
	if !strings.Contains(got, "弹窗一") {
		t.Errorf("image-bearing popup ad must render:\n%s", got)
	}
	if !strings.Contains(got, "data-k-novel-popup-ad") {
		t.Errorf("popup ad slot marker missing:\n%s", got)
	}

	noAd := render(t, DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画"}})
	if strings.Contains(noAd, "data-k-novel-popup-ad") {
		t.Errorf("absent popup ad must render no popup section:\n%s", noAd)
	}
}

func TestMangaDetailHelpers(t *testing.T) {
	m := Manga{
		ID:     7,
		Name:   "漫画",
		Blurb:  "简介",
		Author: "作者",
		ChapterSources: []ChapterSource{
			{SID: 2, Name: "来源", Chapters: []ChapterRef{{NID: 3, Name: "第3话"}, {NID: 4, Name: "第4话"}}},
			{SID: 9, Chapters: nil},
		},
	}

	if got, want := m.Sources(), []ChapterSource{
		{SID: 2, Name: "来源", Chapters: []ChapterRef{{NID: 3, Name: "第3话"}, {NID: 4, Name: "第4话"}}},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("Sources() = %+v, want %+v", got, want)
	}
	if !m.HasChapters() {
		t.Errorf("manga with a non-empty source must report chapters")
	}
	if got, want := m.LatestTitle(), "第4话"; got != want {
		t.Errorf("LatestTitle() = %q, want %q", got, want)
	}
	if got, want := m.ReadHref(), "/manga/7/2/3.html"; got != want {
		t.Errorf("ReadHref() = %q, want %q", got, want)
	}
	if got, want := m.ChapterHref(2, 5), "/manga/7/2/5.html"; got != want {
		t.Errorf("ChapterHref(2,5) = %q, want %q", got, want)
	}
	if got, want := m.Intro(), "简介"; got != want {
		t.Errorf("Intro() = %q, want %q", got, want)
	}
	if got, want := m.AuthorName(), "作者"; got != want {
		t.Errorf("AuthorName() = %q, want %q", got, want)
	}
	if got, want := m.DisplayName(), "漫画"; got != want {
		t.Errorf("DisplayName() = %q, want %q", got, want)
	}

	// Intro content fallback / Author writer fallback.
	if got, want := (Manga{Content: "正文"}).Intro(), "正文"; got != want {
		t.Errorf("Intro() content fallback = %q, want %q", got, want)
	}
	if got, want := (Manga{Writer: "笔名"}).AuthorName(), "笔名"; got != want {
		t.Errorf("AuthorName() writer fallback = %q, want %q", got, want)
	}
	if got, want := (Manga{}).DisplayName(), "未命名漫画"; got != want {
		t.Errorf("DisplayName() empty = %q, want %q", got, want)
	}

	empty := Manga{}
	if empty.HasChapters() {
		t.Errorf("empty manga must not report chapters")
	}
	if empty.ReadHref() != "" {
		t.Errorf("empty ReadHref() = %q, want empty", empty.ReadHref())
	}
	if got := empty.LatestTitle(); got != "" {
		t.Errorf("empty LatestTitle() = %q, want empty", got)
	}

	// Chapter number fallback (v11 ch.nid|default(loop.index)).
	if got, want := (ChapterRef{}).Number(4), 4; got != want {
		t.Errorf("ChapterRef{}.Number(4) = %d, want %d", got, want)
	}
	if got, want := (ChapterRef{NID: 9}).Number(1), 9; got != want {
		t.Errorf("ChapterRef{9}.Number(1) = %d, want %d", got, want)
	}

	// Chapter title fallback (v11 T.t('read_chapter_n') 第{n}章).
	if got, want := (ChapterRef{}).Title(5), "第5章"; got != want {
		t.Errorf("ChapterRef{}.Title(5) = %q, want %q", got, want)
	}
	if got, want := (ChapterRef{Name: "序章"}).Title(1), "序章"; got != want {
		t.Errorf("ChapterRef{序章}.Title(1) = %q, want %q", got, want)
	}

	// Directory title resolution.
	multi := Manga{ChapterSources: []ChapterSource{
		{SID: 1, Name: "来源一", Chapters: []ChapterRef{{NID: 1}}},
		{SID: 2, Name: "", Chapters: []ChapterRef{{NID: 1}}},
	}}
	if got, want := multi.DirectoryTitle(ChapterSource{SID: 1, Name: "来源一"}), "来源一"; got != want {
		t.Errorf("DirectoryTitle(named) = %q, want %q", got, want)
	}
	if got, want := multi.DirectoryTitle(ChapterSource{SID: 2, Name: ""}), "全部章节"; got != want {
		t.Errorf("DirectoryTitle(unnamed) = %q, want %q", got, want)
	}
	single := Manga{ChapterSources: []ChapterSource{
		{SID: 1, Name: "来源一", Chapters: []ChapterRef{{NID: 1}}},
	}}
	if got, want := single.DirectoryTitle(ChapterSource{SID: 1, Name: "来源一"}), "全部章节"; got != want {
		t.Errorf("DirectoryTitle(single) = %q, want %q", got, want)
	}
}

func TestDocTitleFallback(t *testing.T) {
	if got, want := (DetailPage{SiteName: "噜噜漫画", Manga: Manga{Name: "漫画名"}}).DocTitle(), "漫画名 - 噜噜漫画"; got != want {
		t.Errorf("DocTitle() fallback = %q, want %q", got, want)
	}
	if got, want := (DetailPage{}).DocTitle(), "漫画详情"; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
	if got, want := (DetailPage{SiteName: "噜噜漫画"}).DocTitle(), "漫画详情 - 噜噜漫画"; got != want {
		t.Errorf("DocTitle() empty name = %q, want %q", got, want)
	}
	if got, want := (DetailPage{Manga: Manga{Name: "漫画名"}}).DocTitle(), "漫画名"; got != want {
		t.Errorf("DocTitle() without site = %q, want %q", got, want)
	}
	if got, want := (DetailPage{Title: "自定义标题", Manga: Manga{Name: "漫画名"}}).DocTitle(), "自定义标题"; got != want {
		t.Errorf("DocTitle() explicit = %q, want %q", got, want)
	}
}

func TestMangaDetailJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜漫画","title":"测试漫画 - 噜噜漫画","description":"合成漫画简介","keywords":"热血,冒险","canonical":"https://example.test/manga/1.html","robots":"index,follow","lang":"zh-Hans","back_href":"/manga","manga":{"id":1,"name":"测试漫画","pic":"https://example.test/cover/1.jpg","pic_thumb":"https://example.test/thumb/1.jpg","remarks":"连载中","blurb":"这是一个测试漫画的简介","author":"测试作者","writer":"测试作者2","hits":456,"updated_at":"2025-02-02 12:00:00","chapter_sources":[{"sid":1,"name":"来源一","chapters":[{"nid":1,"name":"第1话 开始"},{"nid":2,"name":"第2话 出发"},{"nid":3,"name":"第3话 决斗"}]},{"sid":2,"name":"来源二","chapters":[{"nid":1,"name":"话1"},{"nid":2,"name":"话2"}]}]},"popup_ads":[{"url":"https://ad.test/1","label":"弹窗广告","image":"https://ad.test/1.jpg"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestMangaDetailJSONOmittedWhenEmpty(t *testing.T) {
	p := DetailPage{Manga: Manga{ID: 1, Name: "漫画名"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"back_href"`, `"pic"`, `"pic_thumb"`, `"remarks"`, `"blurb"`, `"content"`, `"author"`, `"writer"`, `"hits"`, `"updated_at"`, `"chapter_sources"`, `"popup_ads"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
