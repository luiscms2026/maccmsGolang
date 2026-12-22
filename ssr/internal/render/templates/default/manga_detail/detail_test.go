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

// sampleManga returns a well-formed two-source manga for the positive cases.
func sampleManga() Manga {
	return Manga{
		ID:       1,
		Name:     "海贼王",
		Sub:      "第 1 卷",
		Pic:      "/pic/m1.jpg",
		TypeID:   12,
		TypeName: "漫画",
		Author:   "尾田荣一郎",
		Hits:     12345,
		Mtime:    "2025-12-01",
		Blurb:    "讲述路飞的海上冒险。<b>热血</b> 故事。",
		Classes:  []string{"热血", "冒险"},
		Tags:     []string{"少年", "热血"},
		ChapterSources: []ChapterSource{
			{SID: 1, Name: "第一话源", Chapters: []Chapter{
				{NID: 1, Name: "第1话"},
				{NID: 2, Name: "第2话"},
			}},
			{SID: 2, Name: "第二话源", Chapters: []Chapter{
				{NID: 1, Name: "第1话"},
			}},
		},
		PosterClass: "mac-poster--v",
	}
}

// TestRenderMangaDetailNoJSFirstScreen locks the default theme manga detail
// first screen: a standalone document whose title, description, keywords and
// canonical are server-rendered and escaped, with the v11 body class and
// data-detail-id, and no <script>.
func TestRenderMangaDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "默认站",
		Canonical: "https://example.test/manga/1",
		Lang:      "zh-Hans",
		Manga:     sampleManga(),
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<body class="manga-detail-csr-body" data-detail-id="1">`) {
		t.Errorf("v11 body class + data-detail-id missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>海贼王 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="讲述路飞的海上冒险。热血 故事。"`) {
		t.Errorf("description meta missing (blurb striptags):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="少年,热血">`) {
		t.Errorf("tags keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/1"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="manga_detail_page" class="content-detail-app mac-poster--v">`) {
		t.Errorf("v11 manga_detail_page root missing:\n%s", got)
	}
}

// TestRenderMangaDetailSeoAIKeywords locks the v11 double-keywords quirk: when
// seo_ai.keywords is set it renders an extra keywords meta alongside the tags
// keywords meta (manga/detail.twig has no `else`, reproduced faithfully).
func TestRenderMangaDetailSeoAIKeywords(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Title:    "海贼王 - 默认站",
		Keywords: "seo关键词",
		Manga: Manga{
			ID:   1,
			Name: "海贼王",
			Tags: []string{"少年", "热血"},
		},
	})

	if !strings.Contains(got, `<meta name="keywords" content="seo关键词">`) {
		t.Errorf("seo_ai keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="少年,热血">`) {
		t.Errorf("tags keywords meta missing:\n%s", got)
	}
	// v11 manga/detail.twig emits both keywords meta tags (no else).
	if strings.Count(got, `<meta name="keywords"`) != 2 {
		t.Errorf("want 2 keywords meta tags (v11 quirk), got %d:\n%s", strings.Count(got, `<meta name="keywords"`), got)
	}
}

// TestRenderMangaDetailAlternates locks the hreflang alternate links.
func TestRenderMangaDetailAlternates(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Manga:    Manga{ID: 1, Name: "海贼王"},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/manga/1"},
			{Lang: "en", Href: "/en/manga/1"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/manga/1">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga/1">`) {
		t.Errorf("non-default-language alternate missing:\n%s", got)
	}
}

// TestRenderMangaDetailHero locks the server-rendered hero: the lazyload cover
// with data-original, the 漫 placeholder (hidden when a pic is set), the
// chapter-count badge and the first-chapter hero link, no JavaScript.
func TestRenderMangaDetailHero(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Manga: sampleManga()})

	if !strings.Contains(got, `class="content-detail-hero-link js-manga-hero-link" href="/manga/1/1/1.html" title="海贼王"`) {
		t.Errorf("hero link (first chapter) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="content-detail-hero-img lazyload js-manga-hero-img" src="/theme/default/images/load.gif" data-original="/pic/m1.jpg" alt="海贼王"`) {
		t.Errorf("hero lazyload cover missing:\n%s", got)
	}
	if !strings.Contains(got, `class="content-detail-hero-placeholder js-manga-hero-placeholder" style="display:none"`) {
		t.Errorf("hero placeholder must be hidden when a pic is set:\n%s", got)
	}
	if !strings.Contains(got, `<span class="cd-badge cd-badge-count js-manga-chapter-badge">3<span data-lang="ui_65abb08852">话</span></span>`) {
		t.Errorf("chapter-count badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="content-detail-title js-manga-title">海贼王 <small>第 1 卷</small></h1>`) {
		t.Errorf("h1 title + subtitle missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hero first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMangaDetailTagChips locks the class+tag chip row: split on
// ,/，/、/space, trimmed and de-duplicated in first-occurrence order.
func TestRenderMangaDetailTagChips(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Manga: Manga{
			ID:      1,
			Name:    "海贼王",
			Classes: []string{"热血,冒险", "搞笑、校园"},
			Tags:    []string{"少年 热血", "治愈，日常"},
		},
	})

	want := []string{"热血", "冒险", "搞笑", "校园", "少年", "治愈", "日常"}
	var chips []string
	for _, w := range want {
		if !strings.Contains(got, `<span class="cd-tag">`+w+`</span>`) {
			t.Errorf("chip %q missing:\n%s", w, got)
		}
		chips = append(chips, `<span class="cd-tag">`+w+`</span>`)
	}
	// 热血 appears in classes and tags but must render once.
	if strings.Count(got, `<span class="cd-tag">热血</span>`) != 1 {
		t.Errorf("duplicate chip 热血 must render once:\n%s", got)
	}
}

// TestRenderMangaDetailMetaGrid locks the 类型/作者/阅读/时间 meta grid with
// the v11 data-lang keys and data-mac-hits hook.
func TestRenderMangaDetailMetaGrid(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Manga: sampleManga()})

	if !strings.Contains(got, `<span class="cdm-label" data-lang="string_show_leixing">类型</span><span class="cdm-val js-manga-type-name">漫画</span>`) {
		t.Errorf("类型 cell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="cdm-val js-manga-author">尾田荣一郎</span>`) {
		t.Errorf("作者 cell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="cdm-val js-manga-hits" data-mac-hits="hits">12345</span>`) {
		t.Errorf("阅读 cell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="cdm-val js-manga-date">2025-12-01</span>`) {
		t.Errorf("时间 cell missing:\n%s", got)
	}
	// 立即阅读 CTA renders because a first chapter exists.
	if !strings.Contains(got, `class="cdb-primary cdb-primary--icon js-manga-read-btn" href="/manga/1/1/1.html"`) {
		t.Errorf("立即阅读 CTA missing:\n%s", got)
	}
	// 加入收藏 is JS-driven but rendered inert with a no-op anchor.
	if !strings.Contains(got, `class="cdb-fav mac_ulog js-manga-fav cdb-fav--icon" data-type="2" data-mid="12" data-id="1" data-uid="" href="#"`) {
		t.Errorf("加入收藏 (inert) missing:\n%s", got)
	}
}

// TestRenderMangaDetailChapters locks the server-rendered 播放列表 TOC: the
// per-source marquee chunks, the tab row (first active), the per-source chapter
// lists (first show, rest hide) and the chapter links, no JavaScript.
func TestRenderMangaDetailChapters(t *testing.T) {
	got := render(t, DetailPage{SiteName: "默认站", Manga: sampleManga()})

	// Latest row links the last chapter (sid 2, nid 1) with its name and date.
	if !strings.Contains(got, `class="content-detail-row content-detail-row--boxed js-manga-row-latest" href="/manga/1/2/1.html"`) {
		t.Errorf("latest row link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="cdr-sub js-manga-latest-sub">第1话</div>`) {
		t.Errorf("latest row chapter name missing:\n%s", got)
	}
	// Marquee chunks carry source name + chapter count.
	if !strings.Contains(got, `<span class="player_infotip__name">第一话源</span>`) ||
		!strings.Contains(got, `共</span> 2 <span data-lang="ui_65abb08852">话</span>`) {
		t.Errorf("marquee source chunks missing:\n%s", got)
	}
	// Tabs: first active, second not; data-manga-cnt carried.
	if !strings.Contains(got, `<a href="#" class="active" data-manga-cnt="2">第一话源</a>`) {
		t.Errorf("first active tab missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="#" class="" data-manga-cnt="1">第二话源</a>`) {
		t.Errorf("second tab missing:\n%s", got)
	}
	// First source list is show, second is hide.
	if !strings.Contains(got, `<div class="play_list_box show">`) {
		t.Errorf("first source box must be show:\n%s", got)
	}
	if !strings.Contains(got, `<div class="play_list_box hide">`) {
		t.Errorf("second source box must be hide:\n%s", got)
	}
	// Chapter links use the factory default when no URL is pre-resolved.
	if !strings.Contains(got, `<li><a href="/manga/1/1/1.html" title="海贼王 第1话">第1话</a></li>`) {
		t.Errorf("chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="/manga/1/2/1.html" title="海贼王 第1话">第1话</a></li>`) {
		t.Errorf("second-source chapter link missing:\n%s", got)
	}
	// Neither source exceeds six chapters, so no expand button.
	if strings.Contains(got, "vod-playlist-expand") {
		t.Errorf("collapsible expand button must not render for ≤6 chapters:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("TOC first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMangaDetailCollapsible locks the collapsible wrapper + inert expand
// button for a source with more than six chapters (v11 `_chapters|length > 6`).
func TestRenderMangaDetailCollapsible(t *testing.T) {
	chapters := make([]Chapter, 7)
	for i := range chapters {
		chapters[i] = Chapter{NID: i + 1, Name: "第" + string(rune('0'+i+1)) + "话"}
	}
	got := render(t, DetailPage{
		SiteName: "默认站",
		Manga: Manga{
			ID:   1,
			Name: "海贼王",
			ChapterSources: []ChapterSource{{
				SID:      1,
				Name:     "第一话源",
				Chapters: chapters,
			}},
		},
	})

	if !strings.Contains(got, `class="playlist_notfull playlist_notfull--collapsible is-collapsed"`) {
		t.Errorf("collapsible wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="vod-playlist-expand js-vod-playlist-expand" aria-expanded="false">`) {
		t.Errorf("collapsible expand button missing:\n%s", got)
	}
}

// TestRenderMangaDetailAccessRestricted locks the restricted blurb: when
// access_restricted is set the intro renders the fixed notice instead of the
// blurb, with the v11 data-lang key and js-manga-intro-short hook.
func TestRenderMangaDetailAccessRestricted(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Manga: Manga{
			ID:               1,
			Name:             "受限漫画",
			Blurb:            "不应出现的简介",
			AccessRestricted: true,
		},
	})

	if !strings.Contains(got, `class="js-manga-intro-short">本作当前受限（会员组权限不足 / 需要密码 / 需要积分解锁），章节内容不可见。</span>`) {
		t.Errorf("restricted notice missing:\n%s", got)
	}
	// The intro span must carry the restricted notice, not the blurb. (The
	// blurb still feeds the meta description in v11, so it legitimately
	// appears there; only the intro span is gated.)
	if strings.Contains(got, `<span class="js-manga-intro-short">不应出现的简介</span>`) {
		t.Errorf("restricted intro span must not render the blurb:\n%s", got)
	}
}

// TestRenderMangaDetailXSSEscaping is the negative case: hostile input in the
// title, name, type name, blurb and chapter names must be escaped or stripped,
// never emitted as live markup or a script.
func TestRenderMangaDetailXSSEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: `站<script>alert(1)</script>`,
		Manga: Manga{
			ID:       1,
			Name:     `漫画<img src=x onerror=alert(2)>`,
			TypeName: `类型"><script>alert(3)</script>`,
			Author:   `作者"><script>alert(4)</script>`,
			Blurb:    `简介<b onmouseover=alert(5)>危险</b>`,
			Classes:  []string{`分类"><script>alert(6)</script>`},
			Tags:     []string{`标签"><script>alert(7)</script>`},
			ChapterSources: []ChapterSource{{
				SID:  1,
				Name: `源"><script>alert(8)</script>`,
				Chapters: []Chapter{
					{NID: 1, Name: `第1话<img src=x onerror=alert(9)>`},
				},
			}},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	// The template's own hero/icon <img> tags are legitimate; only a hostile
	// <img ...> payload emitted verbatim is a failure.
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile img markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "漫画&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("manga name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(3)&lt;/script&gt;") {
		t.Errorf("type name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第1话&lt;img src=x onerror=alert(9)&gt;") {
		t.Errorf("chapter name markup was not escaped:\n%s", got)
	}
	// The blurb is stripped of tags (filter_html), so the <b> wrapper is gone
	// but the inner text survives as plain text.
	if !strings.Contains(got, "简介危险") {
		t.Errorf("blurb must be stripped to plain text (简介危险):\n%s", got)
	}
}

// TestRenderMangaDetailEmptyState is the negative case: a manga with no
// chapters renders no badge count, no latest row, no TOC, no 立即阅读 CTA, and
// the hero falls back to a no-op anchor.
func TestRenderMangaDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{
		SiteName: "默认站",
		Manga: Manga{
			ID:   1,
			Name: "无章节漫画",
		},
	})

	if !strings.Contains(got, `<a class="content-detail-hero-link js-manga-hero-link" href="#" title="无章节漫画">`) {
		t.Errorf("empty hero link must fall back to #:\n%s", got)
	}
	if strings.Contains(got, "js-manga-read-btn") {
		t.Errorf("empty manga must not render 立即阅读:\n%s", got)
	}
	if strings.Contains(got, "manga-toc-panel") || strings.Contains(got, "js-manga-detail-rows") {
		t.Errorf("empty manga must not render the latest row / TOC:\n%s", got)
	}
	if strings.Contains(got, "js-manga-chapter-badge\">") && strings.Contains(got, "话") {
		t.Errorf("empty manga badge must not render a count:\n%s", got)
	}
	// The author placeholder is the v11 em-dash.
	if !strings.Contains(got, `<span class="cdm-val js-manga-author">—</span>`) {
		t.Errorf("empty author must render the em-dash placeholder:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMangaDetailLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderMangaDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		SiteName:  "默认站",
		Canonical: "https://example.test/manga/1?a=1&b=2",
		Manga: Manga{
			ID:   1,
			Name: "带参数",
			ChapterSources: []ChapterSource{{
				SID:  1,
				Name: "源",
				Chapters: []Chapter{
					{NID: 1, Name: "危险", URL: "javascript:alert(1)"},
					{NID: 2, Name: "带参数", URL: "/manga/1/1/2.html?x=1&y=2"},
				},
			}},
		},
	})

	if !strings.Contains(got, `href="https://example.test/manga/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1/1/2.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in chapter href not escaped:\n%s", got)
	}
}

// TestRenderMangaDetailTemplateName locks the lookup name: ParseFS names the
// template by its base name ("detail.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/default/html-manga-detail-twig/*.
func TestRenderMangaDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestChapterHref locks the chapter link fallback: the pre-resolved URL wins,
// otherwise the factory default /manga/{id}/{sid}/{nid}.html.
func TestChapterHref(t *testing.T) {
	cases := []struct {
		name string
		ch   Chapter
		id   int64
		sid  int
		want string
	}{
		{"explicit", Chapter{NID: 1, URL: "/manga/x/1/1.html"}, 5, 1, "/manga/x/1/1.html"},
		{"factory-fallback", Chapter{NID: 3}, 5, 2, "/manga/5/2/3.html"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ch.Href(tc.id, tc.sid); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTagChips locks the v11 chip derivation: classes then tags, split on
// ,/，/、/space, trimmed and de-duplicated in first-occurrence order.
func TestTagChips(t *testing.T) {
	m := Manga{
		Classes: []string{"热血,冒险", "搞笑、校园"},
		Tags:    []string{"少年 热血", "治愈，日常", "  "},
	}
	got := m.TagChips()
	want := []string{"热血", "冒险", "搞笑", "校园", "少年", "治愈", "日常"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TagChips() = %v, want %v", got, want)
	}
}

// TestMangaDerived locks the ep total, first/last chapter and the title/meta
// fallbacks.
func TestMangaDerived(t *testing.T) {
	m := sampleManga()
	if m.EpTotal() != 3 {
		t.Errorf("EpTotal() = %d, want 3", m.EpTotal())
	}
	if !m.HasChapters() || !m.HasFirstChapter() {
		t.Errorf("sample manga must have chapters")
	}
	if m.FirstHref() != "/manga/1/1/1.html" {
		t.Errorf("FirstHref() = %q, want /manga/1/1/1.html", m.FirstHref())
	}
	if m.LatestHref() != "/manga/1/2/1.html" {
		t.Errorf("LatestHref() = %q, want /manga/1/2/1.html", m.LatestHref())
	}
	if m.LatestName() != "第1话" {
		t.Errorf("LatestName() = %q, want 第1话", m.LatestName())
	}
	if m.TagsCSV() != "少年,热血" {
		t.Errorf("TagsCSV() = %q, want 少年,热血", m.TagsCSV())
	}
	if m.BlurbText() != "讲述路飞的海上冒险。热血 故事。" {
		t.Errorf("BlurbText() = %q", m.BlurbText())
	}
}

// TestTitleOrFallback locks the document title derivation: explicit Title wins,
// otherwise "{name} - {site}" then the site name alone.
func TestTitleOrFallback(t *testing.T) {
	if got := (DetailPage{SiteName: "默认站", Manga: Manga{Name: "海贼王"}}).TitleOr(); got != "海贼王 - 默认站" {
		t.Errorf("TitleOr() = %q, want 海贼王 - 默认站", got)
	}
	if got := (DetailPage{SiteName: "默认站", Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr(explicit) = %q, want 自定义", got)
	}
	if got := (DetailPage{}).TitleOr(); got != "" {
		t.Errorf("TitleOr(empty) = %q, want empty", got)
	}
}

// TestMetaDescriptionFallback locks the description derivation: explicit
// Description wins, else blurb stripped and truncated to 150 runes.
func TestMetaDescriptionFallback(t *testing.T) {
	long := strings.Repeat("字", 200)
	got := (DetailPage{Manga: Manga{Blurb: "<b>" + long + "</b>"}}).MetaDescription()
	if len([]rune(got)) != 150 {
		t.Errorf("MetaDescription(blurb) = %d runes, want 150 (v11 slice(0,150))", len([]rune(got)))
	}
	if got != strings.Repeat("字", 150) {
		t.Errorf("MetaDescription(blurb) content wrong: %q", got)
	}
	if got2 := (DetailPage{Description: "显式描述", Manga: Manga{Blurb: "简介"}}).MetaDescription(); got2 != "显式描述" {
		t.Errorf("MetaDescription(explicit) = %q, want 显式描述", got2)
	}
}

// TestPosterAndAuthorFallback locks the poster class default and the author
// em-dash placeholder.
func TestPosterAndAuthorFallback(t *testing.T) {
	if got := (Manga{}).PosterClassOr(); got != "mac-poster--v" {
		t.Errorf("PosterClassOr(empty) = %q, want mac-poster--v", got)
	}
	if got := (Manga{PosterClass: "mac-poster--h"}).PosterClassOr(); got != "mac-poster--h" {
		t.Errorf("PosterClassOr(explicit) = %q, want mac-poster--h", got)
	}
	if got := (Manga{}).AuthorOr(); got != "—" {
		t.Errorf("AuthorOr(empty) = %q, want —", got)
	}
	if got := (Manga{Author: "  "}).AuthorOr(); got != "—" {
		t.Errorf("AuthorOr(blank) = %q, want —", got)
	}
	if got := (Manga{Author: "尾田"}).AuthorOr(); got != "尾田" {
		t.Errorf("AuthorOr(explicit) = %q, want 尾田", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the manga detail must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := DetailPage{
		SiteName:    "默认站",
		Title:       "海贼王 - 默认站",
		Description: "讲述路飞的海上冒险。",
		Keywords:    "少年,热血",
		Canonical:   "https://example.test/manga/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/manga/1"}},
		Manga: Manga{
			ID:       1,
			Name:     "海贼王",
			Sub:      "第 1 卷",
			Pic:      "/pic/m1.jpg",
			TypeID:   12,
			TypeName: "漫画",
			Author:   "尾田荣一郎",
			Hits:     12345,
			Mtime:    "2025-12-01",
			Blurb:    "简介",
			Classes:  []string{"热血"},
			Tags:     []string{"少年"},
			ChapterSources: []ChapterSource{{
				SID:  1,
				Name: "第一话源",
				Chapters: []Chapter{
					{NID: 1, Name: "第1话", URL: "/manga/1/1/1.html"},
				},
			}},
			PosterClass: "mac-poster--v",
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
