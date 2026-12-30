package art_read

import (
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

// fullPage returns a populated reader page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:  "噜噜视频",
		Title:     "第二章 - 测试小说 - 噜噜视频",
		Canonical: "https://example.test/art/1/2",
		Robots:    "index,follow",
		Lang:      "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/1/2"},
			{Lang: "en", Href: "/en/art/1/2"},
		},
		Art: Art{
			ID:   1,
			Name: "测试小说",
			Tags: []string{"都市", "玄幻"},
			Pages: []Chapter{
				{Page: 1, Title: "第一章"},
				{Page: 2, Title: "第二章"},
				{Page: 3, Title: "第三章"},
			},
		},
		Read: Read{
			Page:      2,
			PageCount: 3,
			Title:     "第二章",
			Note:      "作者的话",
			Content:   "<p>这是第二页的正文内容。</p>",
			Prev:      1,
			Next:      3,
		},
	}
}

// TestRenderReadNoJSFirstScreen locks the reader document shell: a standalone
// HTML document with the compact header, chapter heading, body, prev/next nav
// and 目录, all served without <script>.
func TestRenderReadNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<title>第二章 - 测试小说 - 噜噜视频</title>`,
		`<link rel="canonical" href="https://example.test/art/1/2">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/art/1/2">`,
		`<link rel="alternate" hreflang="en" href="/en/art/1/2">`,
		`<meta name="robots" content="index,follow">`,
		`<meta name="keywords" content="都市,玄幻">`,
		`<h1 class="novel-reader-page__title">第二章</h1>`,
		`<div class="novel-reader-page__content"><p>这是第二页的正文内容。</p></div>`,
		`<p class="novel-reader-page__note">作者的话</p>`,
		`href="/art/1/1"`, // prev
		`href="/art/1/3"`, // next
		`<span class="lulu-novel-compact__book">测试小说</span>`,
		// visible no-JS 目录 with the current page marked.
		`<nav class="lulu-reader-toc" id="lulu-reader-toc" aria-label="章节目录">`,
		`<span class="lulu-reader-toc__item is-current" aria-current="page">`,
		`<strong class="lulu-reader-toc__name" title="第三章">第三章</strong>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in reader HTML:\n%s", want, got)
		}
	}
}

// TestRenderReadRestrictedGate locks the unlock gate for a restricted page:
// points-priced and member-only variants render different actions and hints.
func TestRenderReadRestrictedGate(t *testing.T) {
	points := fullPage()
	points.Read = Read{Page: 2, PageCount: 3, Restricted: true}
	points.Art.Purchase = Purchase{Points: 100}
	got := render(t, points)

	for _, want := range []string{
		`<div class="lulu-gate k-unlock"`,
		`data-mid="art" data-dimension="view" data-id="1" data-sid="2"`,
		`lulu-gate__icon--points`,
		`这部分内容需要解锁后才能阅读`,
		`单次购买需 100 积分`,
		`积分购买`,
		`href="/user/buy"`,
		`href="/user/upgrade"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in restricted gate:\n%s", want, got)
		}
	}
	if strings.Contains(got, "这是第二页的正文内容") {
		t.Errorf("restricted body must not leak the chapter content:\n%s", got)
	}

	member := fullPage()
	member.Read = Read{Page: 1, PageCount: 1, Restricted: true}
	gotMember := render(t, member)
	if !strings.Contains(gotMember, `lulu-gate__icon--vip`) {
		t.Errorf("member-only gate must use the vip icon:\n%s", gotMember)
	}
	if !strings.Contains(gotMember, `会员专享`) {
		t.Errorf("member-only gate hint missing:\n%s", gotMember)
	}
	if strings.Contains(gotMember, "积分购买") {
		t.Errorf("member-only gate must not render 积分购买:\n%s", gotMember)
	}
}

// TestRenderReadEscapes asserts plain-text fields are escaped and the trusted
// body HTML is emitted verbatim (not double-escaped), matching v11 |raw.
func TestRenderReadEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 <站> & 视频`,
		Art: Art{
			ID:   1,
			Name: `测试 <小说> "名"`,
			Tags: []string{"都市", "悬疑&惊悚"},
		},
		Read: Read{
			Page:    1,
			Title:   `第一章 <危险>`,
			Note:    `作者 <备注> & 话`,
			Content: `<p>正文 <b>加粗</b> & 符号</p>`,
		},
	})

	if !strings.Contains(got, "第一章 &lt;危险&gt;") {
		t.Errorf("escaped chapter title missing:\n%s", got)
	}
	if !strings.Contains(got, "测试 &lt;小说&gt; &#34;名&#34;") {
		t.Errorf("escaped book name missing:\n%s", got)
	}
	if !strings.Contains(got, "作者 &lt;备注&gt; &amp; 话") {
		t.Errorf("escaped note missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>正文 <b>加粗</b> & 符号</p>`) {
		t.Errorf("trusted body HTML must be emitted verbatim (template.HTML, no double-escaping):\n%s", got)
	}
}

// TestRenderReadEmptyAndDefaults locks the zh-Hans defaults and derived SEO:
// an empty chapter title falls back to 第{n}章, empty tags omit keywords, and
// the lang defaults to zh-Hans.
func TestRenderReadEmptyAndDefaults(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Art:      Art{ID: 1, Name: "无名小说"},
		Read:     Read{Page: 5, PageCount: 9, Content: "<p>x</p>"},
	})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">第5章</h1>`) {
		t.Errorf("chapter-title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>第5章 - 无名小说 - 噜噜视频</title>`) {
		t.Errorf("fallback title composition mismatch:\n%s", got)
	}
	if strings.Contains(got, `<meta name="keywords"`) {
		t.Errorf("tagless page must omit the keywords meta:\n%s", got)
	}
	// No prev/next on a single first/last page → disabled states.
	if !strings.Contains(got, `is-disabled`) {
		t.Errorf("disabled prev/next states missing:\n%s", got)
	}
}

// TestRenderReadErrorState locks the error branch: a non-empty Error renders a
// role=alert notice and suppresses the reader content, nav and catalog.
func TestRenderReadErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Art:      Art{ID: 1, Name: "测试小说", Pages: []Chapter{{Page: 1, Title: "第一章"}}},
		Read:     Read{Page: 1, PageCount: 1, Content: "<p>正文</p>", Next: 2},
		Error:    "正文加载失败，请稍后重试",
	})

	if !strings.Contains(got, `<div class="k-rail-empty" role="alert">正文加载失败，请稍后重试</div>`) {
		t.Errorf("error notice missing:\n%s", got)
	}
	if strings.Contains(got, `<p>正文</p>`) {
		t.Errorf("error branch must suppress the body content:\n%s", got)
	}
	if strings.Contains(got, `lulu-novel-reader__bar`) {
		t.Errorf("error branch must suppress the reader nav:\n%s", got)
	}
}

// TestRenderReadCatalog locks the 目录 chapter list and the current-page marker.
func TestRenderReadCatalog(t *testing.T) {
	got := render(t, fullPage())

	// Current page 2 is marked; pages 1 and 3 are links.
	if !strings.Contains(got, `<span class="lulu-reader-toc__item is-current" aria-current="page">`) {
		t.Errorf("current-page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1/1"`) {
		t.Errorf("chapter 1 link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1/3"`) {
		t.Errorf("chapter 3 link missing:\n%s", got)
	}
	if !strings.Contains(got, `3 / 3 章`) {
		t.Errorf("toc count missing:\n%s", got)
	}
}

// TestRenderReadCatalogFallbackNumber locks the 1-based chapter-number fallback
// when a chapter carries a non-positive page number (v11 p.page|default(loop.index)).
func TestRenderReadCatalogFallbackNumber(t *testing.T) {
	got := render(t, Page{
		Art: Art{
			ID:   1,
			Name: "测试小说",
			Pages: []Chapter{
				{Page: 0, Title: "第一章"},
				{Page: 0},
			},
		},
		Read: Read{Page: 2, PageCount: 2},
	})

	// Chapter 2 falls back to loop.index=2 → "02" (padded) and 第2章 label.
	if !strings.Contains(got, `>02<`) {
		t.Errorf("padded fallback chapter number missing:\n%s", got)
	}
	if !strings.Contains(got, `title="第2章"`) {
		t.Errorf("fallback chapter label missing:\n%s", got)
	}
}

// TestReadHelpers locks the derived-value helpers.
func TestReadHelpers(t *testing.T) {
	p := fullPage()

	if got := p.DocTitle(); got != "第二章 - 测试小说 - 噜噜视频" {
		t.Errorf("DocTitle explicit title must win, got %q", got)
	}
	p.Title = ""
	if got := p.DocTitle(); got != "第二章 - 测试小说 - 噜噜视频" {
		t.Errorf("DocTitle fallback mismatch, got %q", got)
	}
	if got := p.MetaKeywords(); got != "都市,玄幻" {
		t.Errorf("MetaKeywords mismatch, got %q", got)
	}
	if got := p.MetaDescription(); !strings.HasPrefix(got, "测试小说 第二章") {
		t.Errorf("MetaDescription mismatch, got %q", got)
	}
	if got := p.Art.DetailURL(); got != "/art/1.html" {
		t.Errorf("DetailURL mismatch, got %q", got)
	}
	if got := p.Art.ChapterURL(3); got != "/art/1/3" {
		t.Errorf("ChapterURL mismatch, got %q", got)
	}
	if got := (Chapter{Page: 0, Title: "x"}).Label(4); got != "x" {
		t.Errorf("Chapter.Label must prefer title, got %q", got)
	}
	if got := (Chapter{Page: 0}).Label(4); got != "第4章" {
		t.Errorf("Chapter.Label fallback mismatch, got %q", got)
	}
}

// TestMetaTextLocksDerivation locks the meta_text(150) derivation: tags
// stripped, whitespace collapsed, truncated to 150 runes.
func TestMetaTextLocksDerivation(t *testing.T) {
	in := strings.Repeat("长", 200)
	got := metaText("<b> a \n b </b>"+in, 150)
	if strings.Contains(got, "<") || strings.Contains(got, "  ") || strings.Contains(got, "\n") {
		t.Errorf("metaText must strip tags and collapse whitespace, got %q", got)
	}
	if len([]rune(got)) != 150 {
		t.Errorf("metaText must truncate to 150 runes, got %d", len([]rune(got)))
	}
}
