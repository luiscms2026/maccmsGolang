package mangachapter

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

func fullPage() Page {
	return Page{
		SiteName:    "默认站",
		Canonical:   "https://example.test/manga/1/2/3.html",
		Robots:      "index,follow",
		Lang:        "",
		DefaultLang: "zh-Hans",
		Manga: Manga{
			ID:        1,
			Name:      "示例 <漫画> & 第",
			Pic:       "https://cdn.test/pic/1.jpg",
			DetailURL: "/manga/1.html",
			ChapterSources: []ChapterSource{
				{Sid: 1, Name: "来源甲", Chapters: []CatalogChapter{
					{Nid: 1, Name: "第1话", URL: "/manga/1/1/1.html"},
					{Nid: 2, Name: "第2话", URL: "/manga/1/1/2.html"},
					{Nid: 3, Name: "第3话", URL: "/manga/1/1/3.html"},
				}},
				{Sid: 2, Name: "来源乙", Chapters: []CatalogChapter{
					{Nid: 1, Name: "别话"},
				}},
			},
		},
		Chapter: Chapter{
			Sid:        1,
			Nid:        2,
			SourceName: "来源甲",
			Name:       `第2话 <x> & "引"`,
			Pages:      []string{"https://cdn.test/p/1.jpg?a=1&b=2", "https://cdn.test/p/2.jpg"},
			Prev:       &ChapterRef{Nid: 1, Name: "第1话"},
			Next:       &ChapterRef{Nid: 3, Name: "第3话"},
		},
	}
}

// TestRenderChapterNoJSFirstScreen locks the document shell: a standalone HTML
// document whose title/canonical are served server-side, escaped, with no
// <script> dependency and the v11 page-manga-play body class.
func TestRenderChapterNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-manga-play">`) {
		t.Errorf("v11 page-manga-play body class missing:\n%s", got)
	}
	if !strings.Contains(got, `id="manga_play_page"`) {
		t.Errorf("manga_play_page container id missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/1/2/3.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderChapterDocumentTitle locks the v11 title block
// `manga.name - chapter.name - site.name`, the explicit Title override and the
// fallback chain when the manga/chapter names are missing.
func TestRenderChapterDocumentTitle(t *testing.T) {
	got := render(t, fullPage())
	want := "示例 &lt;漫画&gt; &amp; 第 - 第2话 &lt;x&gt; &amp; &#34;引&#34; - 默认站"
	if !strings.Contains(got, "<title>"+want+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}

	explicit := render(t, Page{SiteName: "默认站", Title: "显式 <标题>"})
	if !strings.Contains(explicit, "<title>显式 &lt;标题&gt;</title>") {
		t.Errorf("explicit title override not used:\n%s", explicit)
	}

	noChapter := render(t, Page{SiteName: "默认站", Manga: Manga{Name: "只有漫画"}})
	if !strings.Contains(noChapter, "<title>只有漫画 - 默认站</title>") {
		t.Errorf("manga-only title fallback missing:\n%s", noChapter)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(bare, "<title>漫画 - 默认站</title>") {
		t.Errorf("bare title fallback = %q, want %q", bare, "漫画 - 默认站")
	}
}

// TestRenderChapterMetaDescription locks the v11 meta block
// `manga.name chapter.name 在线阅读` and the explicit Description override.
func TestRenderChapterMetaDescription(t *testing.T) {
	got := render(t, fullPage())
	want := `content="示例 &lt;漫画&gt; &amp; 第 第2话 &lt;x&gt; &amp; &#34;引&#34; 在线阅读"`
	if !strings.Contains(got, `<meta name="description" `+want) {
		t.Errorf("escaped meta description missing:\n%s", got)
	}

	explicit := render(t, Page{SiteName: "默认站", Description: "显式 <描述>"})
	if !strings.Contains(explicit, `<meta name="description" content="显式 &lt;描述&gt;">`) {
		t.Errorf("explicit description override not used:\n%s", explicit)
	}
}

// TestRenderChapterLangVariant locks the language-prefixed route: the
// data-lang-routed marker and the hreflang alternates, without JavaScript.
func TestRenderChapterLangVariant(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Lang:        "en",
		DefaultLang: "zh-Hans",
		Canonical:   "https://example.test/en/manga/1/2/3.html",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/manga/1/2/3.html"},
			{Lang: "en", Href: "https://example.test/en/manga/1/2/3.html"},
		},
	})

	if !strings.Contains(got, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-prefixed <html lang> or data-lang-routed marker missing:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="alternate" hreflang="zh-Hans" href="https://example.test/manga/1/2/3.html">`,
		`<link rel="alternate" hreflang="en" href="https://example.test/en/manga/1/2/3.html">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("alternate missing:\n  want: %s\n%s", want, got)
		}
	}

	withDefault := render(t, Page{SiteName: "默认站", DefaultLang: "zh-Hans"})
	if !strings.Contains(withDefault, `<html lang="zh-Hans">`) {
		t.Errorf("DefaultLang fallback missing:\n%s", withDefault)
	}
	if strings.Contains(withDefault, `data-lang-routed`) {
		t.Errorf("data-lang-routed must be absent without an active lang:\n%s", withDefault)
	}
}

// TestRenderChapterTopBar locks the reader top bar: the back link (detail URL),
// the chapter title, the 共 N 话 episode count and the inert share hook, all
// escaped and without JavaScript.
func TestRenderChapterTopBar(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<header class="manga-reader-top">`) {
		t.Errorf("reader top bar missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1.html"`) || !strings.Contains(got, `id="mangaBackBtn"`) {
		t.Errorf("back-to-detail link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-title="art_read_back_detail"`) {
		t.Errorf("back data-title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="title">第2话 &lt;x&gt; &amp; &#34;引&#34;</div>`) {
		t.Errorf("escaped chapter title missing:\n%s", got)
	}
	if !strings.Contains(got, "示例 &lt;漫画&gt; &amp; 第 <span data-lang=\"ui_6326051add\">· 共</span>3<span data-lang=\"ui_65abb08852\">话</span>") {
		t.Errorf("episode count line missing:\n%s", got)
	}
	if !strings.Contains(got, `class="share-btn open-share"`) || !strings.Contains(got, `data-share-rid="1"`) {
		t.Errorf("share hook missing:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("javascript: URL must not be emitted in the share hook:\n%s", got)
	}
}

// TestRenderChapterCatalog locks the 目录 catalog panel: it renders only the
// current source's chapters, marks the active chapter, and links every chapter
// through url_manga_chapter with escaped names.
func TestRenderChapterCatalog(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<aside class="manga-catalog" id="mangaCatalog" aria-hidden="true">`) {
		t.Errorf("catalog panel missing:\n%s", got)
	}
	if !strings.Contains(got, `class="manga-catalog-panel" role="dialog"`) {
		t.Errorf("catalog dialog role missing:\n%s", got)
	}
	// Only the current source (sid=1) chapters render; 来源乙's 别话 must not.
	if strings.Contains(got, "别话") {
		t.Errorf("catalog must render only the current source's chapters:\n%s", got)
	}
	for _, want := range []string{
		`href="/manga/1/1/1.html"`,
		`href="/manga/1/1/2.html"`,
		`href="/manga/1/1/3.html"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("catalog chapter link missing:\n  want: %s\n%s", want, got)
		}
	}
	if !strings.Contains(got, `class="manga-catalog-item active"`) {
		t.Errorf("active chapter marker missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="c-no">2</span>`) {
		t.Errorf("catalog chapter number missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_now" class="c-now">当前</span>`) {
		t.Errorf("current-chapter 当前 marker missing:\n%s", got)
	}
}

// TestRenderChapterPages locks the reader body image loop: each page renders
// with the lazyload placeholder src, the resolved data-original URL, the
// 1-based alt text and the escaped data-lang-vars JSON, without JavaScript.
func TestRenderChapterPages(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="manga-reader-body">`) {
		t.Errorf("reader body missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="lazyload"`) {
		t.Errorf("lazyload image missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/default/images/load.gif"`) {
		t.Errorf("default lazyload placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-original="https://cdn.test/p/1.jpg?a=1&amp;b=2"`) {
		t.Errorf("escaped page URL missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="第2话 &lt;x&gt; &amp; &#34;引&#34; 第 1 页"`) {
		t.Errorf("1-based page alt missing:\n%s", got)
	}
	if !strings.Contains(got, `data-alt="manga_page_alt"`) {
		t.Errorf("page data-alt missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang-vars="`) {
		t.Errorf("page data-lang-vars missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="manga-page">`) {
		t.Errorf("manga-page wrapper missing:\n%s", got)
	}
	if strings.Contains(got, `<div class="manga-empty-tip">`) {
		t.Errorf("empty tip must not render when pages exist:\n%s", got)
	}
}

// TestRenderChapterEmptyTip locks the 本话暂无图片 empty state when the chapter
// is unrestricted but has no pages.
func TestRenderChapterEmptyTip(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Manga:    Manga{ID: 1, Name: "空话漫画"},
		Chapter:  Chapter{Sid: 1, Nid: 2, Name: "空话"},
	})

	if !strings.Contains(got, `<div class="manga-empty-tip"><span data-lang="manga_empty_tip">本话暂无图片</span></div>`) {
		t.Errorf("empty tip missing:\n%s", got)
	}
	if strings.Contains(got, `<img class="lazyload"`) {
		t.Errorf("no page images must render when pages are empty:\n%s", got)
	}
}

// TestRenderChapterRestrictedGate locks the membership gate: when the chapter
// is restricted the reader renders the gate instead of images, carrying the
// v11 data attributes; a priced chapter adds the 确认购买 action, a free-lock
// chapter renders the membership-only hint.
func TestRenderChapterRestrictedGate(t *testing.T) {
	buy := render(t, Page{
		SiteName: "默认站",
		Manga:    Manga{ID: 1, Name: "收费漫画", Purchase: Purchase{Points: 10}},
		Chapter:  Chapter{Sid: 1, Nid: 2, Name: "第2话", Restricted: true, Pages: []string{"x.jpg"}},
	})

	if !strings.Contains(buy, `<div class="manga-popedom-gate">`) {
		t.Errorf("restricted gate wrapper missing:\n%s", buy)
	}
	for _, want := range []string{
		`data-need-points="10"`,
		`data-buy-enabled="1"`,
		`data-unlock-mid="manga"`,
		`data-unlock-dimension="view"`,
		`data-unlock-id="1"`,
		`data-unlock-sid="1"`,
		`data-unlock-nid="2"`,
		`这部分内容需要会员才能观看哦～`,
		`可选选择金币单次购买（</span>10<span data-lang="ui_903f2a1a00">金币）</span>`,
		`或升级会员畅看全站内容`,
		`href="/user/index"`,
		`确认购买`,
		`href="/user/upgrade"`,
		`升级会员`,
	} {
		if !strings.Contains(buy, want) {
			t.Errorf("priced gate missing:\n  want: %s\n%s", want, buy)
		}
	}
	if strings.Contains(buy, `<img class="lazyload"`) {
		t.Errorf("restricted chapter must not render page images:\n%s", buy)
	}

	free := render(t, Page{
		SiteName: "默认站",
		Manga:    Manga{ID: 1, Name: "会员漫画"},
		Chapter:  Chapter{Sid: 1, Nid: 2, Name: "第2话", Restricted: true},
	})
	if !strings.Contains(free, `data-buy-enabled="0"`) {
		t.Errorf("free-lock gate data-buy-enabled missing:\n%s", free)
	}
	if !strings.Contains(free, `本内容需会员观看，请升级会员后即可观看`) {
		t.Errorf("free-lock membership-only hint missing:\n%s", free)
	}
	if strings.Contains(free, `确认购买`) {
		t.Errorf("free-lock gate must not render the buy action:\n%s", free)
	}
}

// TestRenderChapterBottomBar locks the 详情/上一章/下一章/收藏/目录 bottom bar:
// prev/next render as links with real URLs when present and as disabled spans
// at the chapter boundaries.
func TestRenderChapterBottomBar(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<nav class="manga-reader-bar">`) {
		t.Errorf("bottom bar missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="art_read_detail">详情</span>`) {
		t.Errorf("detail item missing:\n%s", got)
	}
	// Prev/next present -> primary links with the v11 default URL template.
	if !strings.Contains(got, `href="/manga/1/1/1.html"`) {
		t.Errorf("prev chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1/1/3.html"`) {
		t.Errorf("next chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="art_read_prev_chapter">上一章</span>`) {
		t.Errorf("prev chapter label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="art_read_next_chapter">下一章</span>`) {
		t.Errorf("next chapter label missing:\n%s", got)
	}
	if strings.Contains(got, `class="bar-item primary disabled"`) {
		t.Errorf("disabled prev/next spans must not appear when both are present:\n%s", got)
	}
	if !strings.Contains(got, `data-id="1" data-type="manga"`) {
		t.Errorf("fav hook missing:\n%s", got)
	}
	if !strings.Contains(got, `id="catalogToggleBar"`) {
		t.Errorf("catalog toggle missing:\n%s", got)
	}

	boundary := render(t, Page{
		SiteName: "默认站",
		Manga:    Manga{ID: 1, Name: "边界漫画"},
		Chapter:  Chapter{Sid: 1, Nid: 1, Name: "第1话"},
	})
	if !strings.Contains(boundary, `<span class="bar-item primary disabled">`) {
		t.Errorf("disabled boundary spans missing:\n%s", boundary)
	}
	if strings.Contains(boundary, `class="bar-item primary" href=`) {
		t.Errorf("no primary prev/next links must render at the boundary:\n%s", boundary)
	}
}

// TestRenderChapterHiddenMarkers locks the counter/history hidden spans:
// mac_ulog_set (type=4), mac_guest_history and the four mac_hits variants, all
// carrying the v11 data-mid=12 attributes and escaped values.
func TestRenderChapterHiddenMarkers(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`class="mac_ulog_set" data-type="4" data-mid="12" data-id="1"`,
		`data-sid="1" data-nid="2"`,
		`class="mac_guest_history" data-mid="12"`,
		`data-name="示例 &lt;漫画&gt; &amp; 第"`,
		`data-pic="https://cdn.test/pic/1.jpg"`,
		`data-part="第2话 &lt;x&gt; &amp; &#34;引&#34;"`,
		`class="mac_hits hits" data-mid="12" data-id="1" data-type="hits"`,
		`class="mac_hits hits_day"`,
		`class="mac_hits hits_week"`,
		`class="mac_hits hits_month"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("hidden marker missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderChapterLinkEscaping locks URL context escaping and unsafe-scheme
// neutralization: query ampersands are escaped, javascript: URLs never surface,
// and model names are never emitted raw.
func TestRenderChapterLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Canonical:   "https://example.test/manga/1/2/3.html?a=1&b=2",
		Description: `<meta http-equiv="refresh">`,
		Manga: Manga{
			ID:        1,
			Name:      `<img src=x onerror=alert(1)>`,
			DetailURL: "javascript:alert(1)",
			ChapterSources: []ChapterSource{
				{Sid: 1, Chapters: []CatalogChapter{
					{Nid: 2, Name: "第2话", URL: "javascript:alert(1)"},
				}},
			},
		},
		Chapter: Chapter{
			Sid:   1,
			Nid:   2,
			Name:  "第2话",
			Pages: []string{"javascript:alert(1)"},
			Prev:  &ChapterRef{Nid: 1, URL: "javascript:alert(1)"},
			Next:  &ChapterRef{Nid: 3, URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/manga/1/2/3.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in href:\n%s", got)
	}
	// data-original is a plain data attribute (html-escaped text, not URL
	// context), matching v11's raw data-* output; the real URL contexts are
	// href/src, which must never carry the unsafe scheme.
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in img src:\n%s", got)
	}
	if strings.Contains(got, `<img src=x onerror`) {
		t.Errorf("raw markup in manga name was not escaped:\n%s", got)
	}
	if strings.Contains(got, `<meta http-equiv="refresh">`) {
		t.Errorf("raw markup in description was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderChapterURLFallbacks locks the v11 default url_rule fallbacks:
// url_manga -> /manga/{id}.html and url_manga_chapter -> /manga/{id}/{sid}/{nid}.html
// when the integrator supplies no explicit link.
func TestRenderChapterURLFallbacks(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Manga: Manga{
			ID:   7,
			Name: "回退漫画",
			ChapterSources: []ChapterSource{
				{Sid: 2, Chapters: []CatalogChapter{{Nid: 5, Name: "第5话"}}},
			},
		},
		Chapter: Chapter{
			Sid:  2,
			Nid:  5,
			Name: "第5话",
			Prev: &ChapterRef{Nid: 4},
			Next: &ChapterRef{Nid: 6},
		},
	})

	for _, want := range []string{
		`href="/manga/7.html"`,     // url_manga(manga.id)
		`href="/manga/7/2/5.html"`, // url_manga_chapter catalog + active
		`href="/manga/7/2/4.html"`, // prev
		`href="/manga/7/2/6.html"`, // next
	} {
		if !strings.Contains(got, want) {
			t.Errorf("default URL fallback missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderChapterErrorState locks the server-rendered error state: the reader
// shell is replaced by a friendly notice and no page images render.
func TestRenderChapterErrorState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Error: "暂时无法加载本话"})

	if !strings.Contains(got, `<div class="manga-reader-error" role="alert">`) {
		t.Errorf("error state missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">暂时无法加载本话</p>`) {
		t.Errorf("error notice missing:\n%s", got)
	}
	if strings.Contains(got, `id="manga_play_page"`) {
		t.Errorf("reader shell must be absent in the error state:\n%s", got)
	}
}

// TestRenderChapterTemplateName locks the lookup name: ParseFS names the
// template by its base name ("chapter.html"), the name the shared renderer must
// dispatch to once the embed glob includes templates/default/html-manga-chapter-twig/*.
func TestRenderChapterTemplateName(t *testing.T) {
	if chapterTmpl.Name() != "chapter.html" {
		t.Errorf("template base name = %q, want %q", chapterTmpl.Name(), "chapter.html")
	}
	if chapterTmpl.Lookup("chapter.html") == nil {
		t.Errorf("Lookup(%q) is nil", "chapter.html")
	}
}

// TestPageHelpers locks the derived display text and URL helpers.
func TestPageHelpers(t *testing.T) {
	p := fullPage()

	if got := p.LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr() = %q, want zh-Hans", got)
	}
	if p.HasLangRouted() {
		t.Errorf("HasLangRouted() = true for empty Lang")
	}
	if got := p.DocumentTitle(); got != "示例 <漫画> & 第 - 第2话 <x> & \"引\" - 默认站" {
		t.Errorf("DocumentTitle() = %q", got)
	}
	if got := p.MetaDescription(); got != "示例 <漫画> & 第 第2话 <x> & \"引\" 在线阅读" {
		t.Errorf("MetaDescription() = %q", got)
	}
	if got := p.LazySrc(); got != DefaultLazyPlaceholder {
		t.Errorf("LazySrc() = %q, want %q", got, DefaultLazyPlaceholder)
	}
	if got := p.EpTotal(); got != 3 {
		t.Errorf("EpTotal() = %d, want 3", got)
	}
	if got := p.MangaDetailURL(); got != "/manga/1.html" {
		t.Errorf("MangaDetailURL() = %q", got)
	}
	if !p.HasPrev() || !p.HasNext() {
		t.Errorf("prev/next presence wrong")
	}
	if got := p.PrevURL(); got != "/manga/1/1/1.html" {
		t.Errorf("PrevURL() = %q", got)
	}
	if got := p.NextURL(); got != "/manga/1/1/3.html" {
		t.Errorf("NextURL() = %q", got)
	}
	if p.HasPages() == false || p.HasEmptyTip() {
		t.Errorf("HasPages/HasEmptyTip wrong for a page chapter")
	}
	// Go's json.Marshal escapes <, >, & to \u003c/\u003e/\u0026 by default,
	// matching v11 json_encode's JSON_HEX_TAG|JSON_HEX_AMP escaping.
	if got := p.PageAltJSON(1); got != `{"name":"第2话 \u003cx\u003e \u0026 \"引\"","n":1}` {
		t.Errorf("PageAltJSON(1) = %q", got)
	}
	if got := p.PageN(0); got != 1 {
		t.Errorf("PageN(0) = %d, want 1", got)
	}
	if got := p.PageN(2); got != 3 {
		t.Errorf("PageN(2) = %d, want 3", got)
	}

	noSource := Page{Manga: Manga{ID: 1}, Chapter: Chapter{Sid: 9}}
	if got := noSource.EpTotal(); got != 0 {
		t.Errorf("EpTotal() without matching source = %d, want 0", got)
	}
	if got := noSource.CatalogChapters(); got != nil {
		t.Errorf("CatalogChapters() without matching source = %v, want nil", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the manga chapter must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:        "默认站",
		Description:     "示例描述",
		Canonical:       "https://example.test/manga/1/2/3.html",
		Robots:          "index,follow",
		Lang:            "en",
		DefaultLang:     "zh-Hans",
		LazyPlaceholder: "/theme/default/images/load.gif",
		Alternates:      []Alternate{{Lang: "en", Href: "https://example.test/en/manga/1/2/3.html"}},
		Manga: Manga{
			ID:        1,
			Name:      "漫画名",
			Pic:       "https://cdn.test/pic/1.jpg",
			DetailURL: "/manga/1.html",
			ChapterSources: []ChapterSource{
				{Sid: 1, Name: "来源甲", Chapters: []CatalogChapter{{Nid: 2, Name: "第2话", URL: "/manga/1/1/2.html"}}},
			},
			Purchase: Purchase{Points: 10},
		},
		Chapter: Chapter{
			Sid:        1,
			Nid:        2,
			SourceName: "来源甲",
			Name:       "第2话",
			Restricted: true,
			Pages:      []string{"https://cdn.test/p/1.jpg"},
			Prev:       &ChapterRef{Nid: 1, Name: "第1话", URL: "/manga/1/1/1.html"},
			Next:       &ChapterRef{Nid: 3, Name: "第3话", URL: "/manga/1/1/3.html"},
		},
		Error: "",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
