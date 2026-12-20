package artread

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ReadPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated read page for positive-path assertions.
func fullPage() ReadPage {
	return ReadPage{
		SiteName:   "噜噜视频",
		DetailName: "阅读",
		Canonical:  "https://example.test/art/1/2",
		Robots:     "index,follow",
		Lang:       "zh-Hans",
		Art: Art{
			ID:   1,
			Name: "测试小说",
			Tags: []string{"都市", "玄幻"},
			Purchase: Purchase{
				Points: 100,
			},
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

func TestRenderArtReadNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">第二章</h1>`) {
		t.Errorf("chapter heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<p>这是第二页的正文内容。</p>`) {
		t.Errorf("body content missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-novel-reader__bar-item" href="/art/1/1">上一章</a>`) {
		t.Errorf("previous chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-novel-reader__bar-item" href="/art/1/3">下一章</a>`) {
		t.Errorf("next chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-novel-compact__btn is-back" href="/art/1.html"`) {
		t.Errorf("back-to-detail link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-reader-progress>0%<`) {
		t.Errorf("reading progress placeholder missing:\n%s", got)
	}
}

func TestRenderArtReadMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>第二章 - 测试小说_阅读 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="测试小说 第二章">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="都市,玄幻">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art/1/2"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-novels.css?v=1794764500">`) {
		t.Errorf("reader stylesheet link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-novel-css="/theme/lulu/asset/css/lulu-novels.css?v=1794764500"`) {
		t.Errorf("data-k-novel-css attribute missing:\n%s", got)
	}
}

func TestRenderArtReadExplicitTitle(t *testing.T) {
	p := fullPage()
	p.Title = "自定义SEO标题"
	got := render(t, p)
	if !strings.Contains(got, "<title>自定义SEO标题</title>") {
		t.Errorf("explicit SEO title must win over the fallback:\n%s", got)
	}
}

func TestRenderArtReadTitleFallback(t *testing.T) {
	// Empty chapter title falls back to 第{n}章 with n defaulting to 1.
	got := render(t, ReadPage{SiteName: "噜噜视频", Art: Art{ID: 1, Name: "小说"}})
	if !strings.Contains(got, "<title>第1章 - 小说 - 噜噜视频</title>") {
		t.Errorf("title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">第1章</h1>`) {
		t.Errorf("chapter heading fallback missing:\n%s", got)
	}
}

func TestRenderArtReadMetaDescriptionTruncates(t *testing.T) {
	long := strings.Repeat("长", 200)
	p := ReadPage{Art: Art{Name: long}, Read: Read{Page: 1, Title: "第一章"}}
	got := render(t, p)

	// name (200 runes) + " " + "第一章" → the first 150 runes are all 长. The
	// exact-match assertion proves truncation (the raw name is 200 runes).
	want := `<meta name="description" content="` + strings.Repeat("长", 150) + `">`
	if !strings.Contains(got, want) {
		t.Errorf("truncated description missing:\n%s", got)
	}
	if strings.Contains(got, `<meta name="description" content="`+strings.Repeat("长", 151)) {
		t.Errorf("description was not truncated:\n%s", got)
	}
}

func TestRenderArtReadKeywordsOmittedWhenEmpty(t *testing.T) {
	got := render(t, ReadPage{SiteName: "噜噜视频", Art: Art{ID: 1, Name: "小说"}})
	if strings.Contains(got, `<meta name="keywords"`) {
		t.Errorf("empty tags must omit the keywords meta:\n%s", got)
	}
}

func TestRenderArtReadBodyContentVerbatim(t *testing.T) {
	p := fullPage()
	p.Read.Content = `<p>正文 <b>加粗</b> <img src="/upload/a.jpg"></p>`
	got := render(t, p)

	// Trusted body HTML is emitted verbatim (v11 |raw), never re-escaped.
	if !strings.Contains(got, `<p>正文 <b>加粗</b> <img src="/upload/a.jpg"></p>`) {
		t.Errorf("body HTML was not emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "&lt;b&gt;") {
		t.Errorf("body HTML was double-escaped:\n%s", got)
	}
}

func TestRenderArtReadNoteEscaped(t *testing.T) {
	p := fullPage()
	p.Read.Note = "作者 <script>alert(1)</script> 的话"
	got := render(t, p)

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("note markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "作者 &lt;script&gt;alert(1)&lt;/script&gt; 的话") {
		t.Errorf("escaped note missing:\n%s", got)
	}
}

func TestRenderArtReadEscapesTextFields(t *testing.T) {
	const evil = `合成 <小说> "标题" & 详情`
	p := ReadPage{
		SiteName: "噜噜 <视频>",
		Art: Art{
			ID:   1,
			Name: evil,
			Tags: []string{"<tag>", "x&y"},
			Pages: []Chapter{
				{Page: 1, Title: "章节 <i>斜体</i>"},
			},
		},
		Read: Read{Page: 1, Title: "章节 <i>斜体</i>"},
	}
	got := render(t, p)

	const escaped = "合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情"
	// The <h1> renders the chapter title (Read.Title), escaped.
	if !strings.Contains(got, `<h1 class="novel-reader-page__title">章节 &lt;i&gt;斜体&lt;/i&gt;</h1>`) {
		t.Errorf("escaped chapter title missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<i>斜体</i>") {
		t.Errorf("raw markup in chapter title was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="&lt;tag&gt;,x&amp;y">`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-compact__book">`+escaped+`</span>`) {
		t.Errorf("escaped book name missing:\n%s", got)
	}
	// Site name is escaped in the title.
	if strings.Contains(got, "噜噜 <视频>") {
		t.Errorf("raw markup in site name was not escaped:\n%s", got)
	}
}

func TestRenderArtReadLinkEscaping(t *testing.T) {
	p := fullPage()
	p.Canonical = "https://example.test/art/1/2?a=1&b=2"
	got := render(t, p)

	if !strings.Contains(got, `href="https://example.test/art/1/2?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
}

func TestRenderArtReadUnsafeDetailURLScheme(t *testing.T) {
	p := fullPage()
	p.Art.URL = "javascript:alert(1)"
	got := render(t, p)

	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in the back link:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderArtReadEmptyState(t *testing.T) {
	got := render(t, ReadPage{})

	if !strings.Contains(got, "<title>第1章</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="第1章">`) {
		t.Errorf("empty description fallback missing:\n%s", got)
	}
	if strings.Contains(got, `<meta name="keywords"`) {
		t.Errorf("empty keywords must be omitted:\n%s", got)
	}
	// No catalog → no 目录 section.
	if strings.Contains(got, "lulu-reader-toc") {
		t.Errorf("empty art must render no 目录:\n%s", got)
	}
	// No art id → no hits telemetry.
	if strings.Contains(got, "mac_hits") {
		t.Errorf("empty art must render no hits telemetry:\n%s", got)
	}
	// No prev/next → both nav items are disabled spans.
	if strings.Contains(got, `<a class="lulu-novel-reader__bar-item"`) {
		t.Errorf("empty read must render disabled prev/next, not links:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">上一章</span>`) ||
		!strings.Contains(got, `<span class="lulu-novel-reader__bar-item is-disabled" aria-disabled="true">下一章</span>`) {
		t.Errorf("disabled prev/next missing:\n%s", got)
	}
	// Back link falls back to the factory-default detail rule.
	if !strings.Contains(got, `<a class="lulu-novel-compact__btn is-back" href="/art/0.html"`) {
		t.Errorf("empty back link must fall back to /art/{id}.html:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderArtReadRestrictedGateWithPoints(t *testing.T) {
	p := fullPage()
	p.Read.Restricted = true
	got := render(t, p)

	// Body content and note are suppressed when restricted.
	if strings.Contains(got, "这是第二页的正文内容。") || strings.Contains(got, "作者的话") {
		t.Errorf("restricted page must not render body content or note:\n%s", got)
	}
	if !strings.Contains(got, `<div class="lulu-gate k-unlock" data-k-unlock-gate data-mid="art" data-dimension="view" data-id="1" data-sid="2" data-nid="0"`) {
		t.Errorf("unlock gate attributes missing:\n%s", got)
	}
	if !strings.Contains(got, "这部分内容需要解锁后才能阅读") {
		t.Errorf("unlock gate title missing:\n%s", got)
	}
	if !strings.Contains(got, "单次购买需 100 积分") {
		t.Errorf("points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`) {
		t.Errorf("points buy button missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--outline" href="/user/buy">去充值</a>`) {
		t.Errorf("recharge link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--outline" href="/user/upgrade">升级会员</a>`) {
		t.Errorf("upgrade link missing:\n%s", got)
	}
	if !strings.Contains(got, "lulu-gate__icon--points") {
		t.Errorf("points icon tone missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-fail="解锁失败，请稍后重试"`) {
		t.Errorf("data-k-fail attribute missing:\n%s", got)
	}
}

func TestRenderArtReadRestrictedGateMemberOnly(t *testing.T) {
	p := fullPage()
	p.Art.Purchase.Points = 0
	p.Read.Restricted = true
	got := render(t, p)

	if !strings.Contains(got, "会员专享") {
		t.Errorf("member-only hint missing:\n%s", got)
	}
	if strings.Contains(got, "积分购买") {
		t.Errorf("member-only gate must not render a points buy button:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/user/upgrade">升级会员</a>`) {
		t.Errorf("primary upgrade link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--outline" href="/user/buy">去充值</a>`) {
		t.Errorf("recharge link missing:\n%s", got)
	}
	if !strings.Contains(got, "lulu-gate__icon--vip") {
		t.Errorf("vip icon tone missing:\n%s", got)
	}
}

func TestRenderArtReadCatalog(t *testing.T) {
	p := ReadPage{
		SiteName: "噜噜视频",
		Art: Art{
			ID:   42,
			Name: "测试小说",
			Pages: []Chapter{
				{Page: 1, Title: "第一章"},
				{Page: 2},       // title fallback 第2章
				{Title: "无编号章"}, // page fallback to loop index 3
				{Page: 12, Title: "第十二章"},
			},
		},
		Read: Read{Page: 2, PageCount: 4},
	}
	got := render(t, p)

	if !strings.Contains(got, `<h2 class="lulu-reader-toc__title">章节目录</h2>`) {
		t.Errorf("catalog heading missing:\n%s", got)
	}
	if !strings.Contains(got, "4 / 4 章") {
		t.Errorf("catalog count missing:\n%s", got)
	}
	for _, link := range []string{`href="/art/42/1"`, `href="/art/42/3"`, `href="/art/42/12"`} {
		if !strings.Contains(got, link) {
			t.Errorf("chapter link %q missing:\n%s", link, got)
		}
	}
	// v11 zero-padding: numbers below 10 render as 01..09.
	for _, pad := range []string{">01<", ">02<", ">03<", ">12<"} {
		if !strings.Contains(got, pad) {
			t.Errorf("padded chapter number %q missing:\n%s", pad, got)
		}
	}
	// Chapter titles fall back to 第{n}章 when empty.
	if !strings.Contains(got, "<strong class=\"lulu-reader-toc__name\" title=\"第一章\">第一章</strong>") ||
		!strings.Contains(got, "<strong class=\"lulu-reader-toc__name\" title=\"第2章\">第2章</strong>") ||
		!strings.Contains(got, "<strong class=\"lulu-reader-toc__name\" title=\"无编号章\">无编号章</strong>") ||
		!strings.Contains(got, "<strong class=\"lulu-reader-toc__name\" title=\"第十二章\">第十二章</strong>") {
		t.Errorf("chapter titles/fallbacks missing:\n%s", got)
	}
	// Current page (2) is rendered as a non-link span with aria-current.
	if !strings.Contains(got, `<span class="lulu-reader-toc__item is-current" aria-current="page">`) {
		t.Errorf("current chapter marker missing:\n%s", got)
	}
	if strings.Contains(got, `href="/art/42/2"`) {
		t.Errorf("current page must not render as a link:\n%s", got)
	}
	// The work title mirrors the art name.
	if !strings.Contains(got, `<span class="lulu-reader-toc__work" title="测试小说">测试小说</span>`) {
		t.Errorf("catalog work title missing:\n%s", got)
	}
}

func TestRenderArtReadHitsTelemetry(t *testing.T) {
	got := render(t, fullPage())
	for _, want := range []string{
		`<span class="mac_hits hits" hidden data-mid="2" data-id="1" data-type="hits"></span>`,
		`<span class="mac_hits hits_day" hidden data-mid="2" data-id="1" data-type="hits_day"></span>`,
		`<span class="mac_hits hits_week" hidden data-mid="2" data-id="1" data-type="hits_week"></span>`,
		`<span class="mac_hits hits_month" hidden data-mid="2" data-id="1" data-type="hits_month"></span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("hits telemetry %q missing:\n%s", want, got)
		}
	}
}

func TestChapterHelpers(t *testing.T) {
	if got, want := (Chapter{Page: 9}).Number(1), 9; got != want {
		t.Errorf("Chapter{9}.Number(1) = %d, want %d", got, want)
	}
	if got, want := (Chapter{}).Number(4), 4; got != want {
		t.Errorf("Chapter{}.Number(4) = %d, want %d", got, want)
	}
	if got, want := (Chapter{Title: "序章"}).Label(1), "序章"; got != want {
		t.Errorf("Chapter{序章}.Label(1) = %q, want %q", got, want)
	}
	if got, want := (Chapter{}).Label(5), "第5章"; got != want {
		t.Errorf("Chapter{}.Label(5) = %q, want %q", got, want)
	}
}

func TestReadNavigationHelpers(t *testing.T) {
	r := Read{Prev: 1, Next: 3}
	if !r.HasPrev() || !r.HasNext() {
		t.Errorf("Read{1,3} must report prev and next")
	}
	first := Read{Prev: 0, Next: 2}
	if first.HasPrev() || !first.HasNext() {
		t.Errorf("first page must report next only")
	}
	last := Read{Prev: 2, Next: 0}
	if !last.HasPrev() || last.HasNext() {
		t.Errorf("last page must report prev only")
	}
}

func TestDocTitleFallback(t *testing.T) {
	if got, want := (ReadPage{SiteName: "噜噜视频", Art: Art{Name: "小说名"}, Read: Read{Page: 1, Title: "第一章"}}).DocTitle(), "第一章 - 小说名 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if got, want := (ReadPage{SiteName: "噜噜视频", DetailName: "阅读", Art: Art{Name: "小说名"}, Read: Read{Page: 1, Title: "第一章"}}).DocTitle(), "第一章 - 小说名_阅读 - 噜噜视频"; got != want {
		t.Errorf("DocTitle() with detail name = %q, want %q", got, want)
	}
	if got, want := (ReadPage{}).DocTitle(), "第1章"; got != want {
		t.Errorf("DocTitle() empty = %q, want %q", got, want)
	}
	if got, want := (ReadPage{Title: "自定义", Art: Art{Name: "小说名"}}).DocTitle(), "自定义"; got != want {
		t.Errorf("DocTitle() explicit = %q, want %q", got, want)
	}
	if got, want := (ReadPage{Art: Art{Name: "小说名"}, Read: Read{Page: 1}}).DocTitle(), "第1章 - 小说名"; got != want {
		t.Errorf("DocTitle() without site = %q, want %q", got, want)
	}
}

func TestArtURLHelpers(t *testing.T) {
	a := Art{ID: 7}
	if got, want := a.DetailURL(), "/art/7.html"; got != want {
		t.Errorf("DetailURL() = %q, want %q", got, want)
	}
	if got, want := a.ChapterURL(3), "/art/7/3"; got != want {
		t.Errorf("ChapterURL(3) = %q, want %q", got, want)
	}
	// A pre-resolved URL always wins.
	if got, want := (Art{ID: 7, URL: "/custom/detail"}).DetailURL(), "/custom/detail"; got != want {
		t.Errorf("DetailURL() pre-resolved = %q, want %q", got, want)
	}
}

func TestArtReadJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// encoding/json HTML-escapes the body HTML by default (<, >, & become
	// \u003c etc.) — the safe default for a JSON island embedded in a page — and
	// Unmarshal faithfully restores it, so the wire contract is stable.
	want := `{"site_name":"噜噜视频","detail_name":"阅读","canonical":"https://example.test/art/1/2","robots":"index,follow","lang":"zh-Hans","art":{"id":1,"name":"测试小说","tags":["都市","玄幻"],"purchase":{"points":100},"pages":[{"page":1,"title":"第一章"},{"page":2,"title":"第二章"},{"page":3,"title":"第三章"}]},"read":{"page":2,"page_count":3,"title":"第二章","note":"作者的话","content":"\u003cp\u003e这是第二页的正文内容。\u003c/p\u003e","prev":1,"next":3}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ReadPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestArtReadJSONOmittedWhenEmpty(t *testing.T) {
	p := ReadPage{SiteName: "噜噜视频", Art: Art{ID: 1, Name: "小说名"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	// Optional fields are omitted; required scalars (art.id/name, read.page/
	// page_count) and the value-struct purchase always serialize.
	for _, key := range []string{`"title"`, `"detail_name"`, `"canonical"`, `"robots"`, `"lang"`, `"tags"`, `"url"`, `"pages"`, `"note"`, `"content"`, `"restricted"`, `"prev"`, `"next"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
