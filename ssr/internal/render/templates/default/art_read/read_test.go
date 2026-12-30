package artread

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the default theme art read template for p and returns HTML.
func render(t *testing.T, p ReadPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic art read page exercising every rendered block:
// a middle chapter of a 3-page article with a titled chapter, source/hits/date,
// a note, a full catalog and both prev/next links.
func fullPage() ReadPage {
	return ReadPage{
		SiteName:    "默认站",
		Description: "示例小说的描述",
		Canonical:   "https://example.test/art/2/2",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Art: Art{
			ID:         2,
			Name:       "示例小说",
			Blurb:      "一段简介 <b>文字</b> & 更多",
			SourceName: "来源站",
			Hits:       1024,
			UpdatedAt:  "2024-06-01",
			Purchase:   Purchase{Points: 50},
			Pages: []Chapter{
				{Page: 1, Title: "第一章 序"},
				{Page: 2, Title: "第二章 起"},
				{Page: 3},
			},
		},
		Read: Read{
			Page:      2,
			PageCount: 3,
			Title:     "第二章 起",
			Note:      "本章有 <b>备注</b>",
			Content:   "<p>这是正文 <img src=\"https://example.test/u/a.jpg\" alt=\"插图\"> 内容</p>",
			Prev:      1,
			Next:      3,
		},
	}
}

// TestArtReadDocumentShell locks the default theme document shell: a standalone
// HTML document with the default language, mobile viewport and the v11
// page-art-read body class.
func TestArtReadDocumentShell(t *testing.T) {
	got := render(t, ReadPage{SiteName: "默认站", Art: Art{ID: 2, Name: "示例小说"}, Read: Read{Page: 1, PageCount: 1}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="page-art-read"`) {
		t.Errorf("page-art-read body class missing:\n%s", got)
	}
}

// TestArtReadNoJSFirstScreen asserts the page is a standalone document whose
// book title and chapter label are server-rendered and escaped, with no
// <script> dependency at all.
func TestArtReadNoJSFirstScreen(t *testing.T) {
	const name = `合成 <小说> "标题" & 详情`
	got := render(t, ReadPage{
		SiteName: "默认站",
		Art:      Art{ID: 2, Name: name},
		Read:     Read{Page: 2, PageCount: 3, Title: `章 <二> & "节"`},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<div class="book-title">合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情</div>`) {
		t.Errorf("escaped book title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="chapter-title">章 &lt;二&gt; &amp; &#34;节&#34; · 2/3</div>`) {
		t.Errorf("escaped chapter label missing:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw book-title markup was not escaped:\n%s", got)
	}
}

// TestArtReadTitleFallback asserts TitleOr resolves the document title from
// chapter title + art name + site name, falling back cleanly when parts are
// missing and to the 第N章 label when the chapter has no title.
func TestArtReadTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    ReadPage
		want string
	}{
		{"full", ReadPage{SiteName: "S", Art: Art{Name: "N"}, Read: Read{Page: 2, Title: "T"}}, "T - N - S"},
		{"untitled-chapter", ReadPage{SiteName: "S", Art: Art{Name: "N"}, Read: Read{Page: 2}}, "第2章 - N - S"},
		{"no-site", ReadPage{Art: Art{Name: "N"}, Read: Read{Page: 2, Title: "T"}}, "T - N"},
		{"no-art", ReadPage{SiteName: "S", Read: Read{Page: 2, Title: "T"}}, "T - S"},
		{"empty", ReadPage{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TitleOr(); got != tc.want {
				t.Errorf("TitleOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArtReadMetadata asserts title, description, canonical and robots render,
// and that the description derives from the pre-resolved Description.
func TestArtReadMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>第二章 起 - 示例小说 - 默认站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="示例小说的描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/2/2">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestArtReadMetaDescriptionDerivation asserts the meta description is derived
// from the blurb (tags stripped, 150-rune cap) when Description is empty.
func TestArtReadMetaDescriptionDerivation(t *testing.T) {
	p := ReadPage{Art: Art{ID: 2, Name: "n", Blurb: "这是一段 <b>简介</b> 文本"}, Read: Read{Page: 1}}
	if got := p.MetaDescription(); got != "这是一段 简介 文本" {
		t.Errorf("MetaDescription() derived = %q", got)
	}

	long := strings.Repeat("长", 200)
	p2 := ReadPage{Art: Art{ID: 2, Name: "n", Blurb: long}, Read: Read{Page: 1}}
	if got := p2.MetaDescription(); len([]rune(got)) != 150 {
		t.Errorf("MetaDescription() length = %d, want 150", len([]rune(got)))
	}

	p3 := ReadPage{Description: "预设描述", Art: Art{ID: 2, Name: "n"}, Read: Read{Page: 1}}
	if got := p3.MetaDescription(); got != "预设描述" {
		t.Errorf("MetaDescription() pre-resolved = %q, want 预设描述", got)
	}
}

// TestArtReadReaderHeader asserts the back link, book title, chapter label and
// the page/total counter render, with the wrapper data attributes aligned to
// v11 (#novel_read_page data-art-id/data-cur-page/data-cur-title/data-page-total).
func TestArtReadReaderHeader(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div id="novel_read_page" data-art-id="2" data-cur-page="2" data-cur-title="第二章 起" data-page-total="3">`) {
		t.Errorf("novel_read_page wrapper / data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="back-btn" href="/art/2" title="返回详情">`) {
		t.Errorf("back-to-detail link missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="book-title">示例小说</div>`) {
		t.Errorf("book title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="chapter-title">第二章 起 · 2/3</div>`) {
		t.Errorf("chapter title / page counter missing:\n%s", got)
	}
}

// TestArtReadMetaLine asserts the source name (with 网络 fallback), the 阅读
// count and the update date render.
func TestArtReadMetaLine(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, "<span>来源站</span>") {
		t.Errorf("source name missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>阅读 1024</span>") {
		t.Errorf("read count missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>2024-06-01</span>") {
		t.Errorf("update date missing:\n%s", got)
	}

	empty := render(t, ReadPage{Art: Art{ID: 2, Name: "n"}, Read: Read{Page: 1, PageCount: 1}})
	if !strings.Contains(empty, "<span>网络</span>") {
		t.Errorf("source name 网络 fallback missing:\n%s", empty)
	}
}

// TestArtReadContentRaw asserts the trusted body HTML is emitted verbatim (v11
// `|raw`, no double-escaping) while the note is escaped as plain text.
func TestArtReadContentRaw(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div><p>这是正文 <img src="https://example.test/u/a.jpg" alt="插图"> 内容</p></div>`) {
		t.Errorf("raw body content missing or double-escaped:\n%s", got)
	}
	if strings.Contains(got, "&lt;p&gt;") {
		t.Errorf("body content was double-escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="content-note">本章有 &lt;b&gt;备注&lt;/b&gt;</div>`) {
		t.Errorf("escaped note missing:\n%s", got)
	}
	if strings.Contains(got, `<div class="content-note">本章有 <b>备注</b></div>`) {
		t.Errorf("note markup was not escaped:\n%s", got)
	}
}

// TestArtReadRestrictedGate asserts the popedom gate replaces the content when
// the page is restricted, showing the points price and both action links.
func TestArtReadRestrictedGate(t *testing.T) {
	got := render(t, ReadPage{
		Art:  Art{ID: 2, Name: "受限小说", Purchase: Purchase{Points: 50}},
		Read: Read{Page: 2, PageCount: 3, Restricted: true, Content: "<p>秘密正文</p>"},
	})

	if !strings.Contains(got, `<div class="novel-popedom-gate" role="alert">`) {
		t.Errorf("popedom gate missing:\n%s", got)
	}
	if !strings.Contains(got, "这部分内容需要会员才能观看哦～") {
		t.Errorf("gate title missing:\n%s", got)
	}
	if !strings.Contains(got, "可选选择金币单次购买（50金币）") {
		t.Errorf("gate points price missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lock-buy" href="/user/index">确认购买</a>`) {
		t.Errorf("确认购买 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lock-upgrade" href="/user/upgrade">升级会员</a>`) {
		t.Errorf("升级会员 link missing:\n%s", got)
	}
	if strings.Contains(got, "秘密正文") {
		t.Errorf("content must not render when restricted:\n%s", got)
	}
}

// TestArtReadRestrictedMemberOnly asserts the member-only gate variant (no
// points) hides the 确认购买 link and shows the member-only hint.
func TestArtReadRestrictedMemberOnly(t *testing.T) {
	got := render(t, ReadPage{
		Art:  Art{ID: 2, Name: "受限小说"},
		Read: Read{Page: 2, PageCount: 3, Restricted: true, Content: "<p>秘密正文</p>"},
	})

	if !strings.Contains(got, "本内容需会员观看，请升级会员后即可观看") {
		t.Errorf("member-only hint missing:\n%s", got)
	}
	if strings.Contains(got, "lock-buy") {
		t.Errorf("确认购买 link must not render without a points price:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lock-upgrade" href="/user/upgrade">升级会员</a>`) {
		t.Errorf("升级会员 link missing:\n%s", got)
	}
}

// TestArtReadCatalog asserts the 目录 renders chapter links with titles, the
// 第N章 fallback label and the 正在读 marker on the active page.
func TestArtReadCatalog(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<nav class="novel-catalog" id="novelCatalog" aria-label="目录">`) {
		t.Errorf("catalog nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="t2">共 3 章</span>`) {
		t.Errorf("catalog chapter total missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="novel-catalog-item active" data-page="2" href="/art/2/2">`) {
		t.Errorf("active chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="c-title">第一章 序</span>`) {
		t.Errorf("titled chapter link text missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="c-title">第3章</span>`) {
		t.Errorf("untitled chapter 第N章 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="c-now">正在读</span>`) {
		t.Errorf("正在读 marker missing:\n%s", got)
	}
}

// TestArtReadCatalogHidden asserts the 目录 does not render when there are no
// chapters.
func TestArtReadCatalogHidden(t *testing.T) {
	got := render(t, ReadPage{Art: Art{ID: 2, Name: "n"}, Read: Read{Page: 1, PageCount: 1}})
	if strings.Contains(got, "novel-catalog") {
		t.Errorf("catalog must not render without chapters:\n%s", got)
	}
}

// TestArtReadPrevNextBar asserts the bottom nav renders the 详情/上一章/下一章
// links and the disabled states at the boundaries.
func TestArtReadPrevNextBar(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<a class="bar-item" href="/art/2"><span>详情</span></a>`) {
		t.Errorf("详情 bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="bar-item" href="/art/2/1"><span>上一章</span></a>`) {
		t.Errorf("上一章 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="bar-item" href="/art/2/3"><span>下一章</span></a>`) {
		t.Errorf("下一章 link missing:\n%s", got)
	}

	first := render(t, ReadPage{Art: Art{ID: 2, Name: "n"}, Read: Read{Page: 1, PageCount: 3, Next: 2}})
	if !strings.Contains(first, `<span class="bar-item disabled"><span>上一章</span></span>`) {
		t.Errorf("first-page 上一章 disabled state missing:\n%s", first)
	}
	if !strings.Contains(first, `<a class="bar-item" href="/art/2/2"><span>下一章</span></a>`) {
		t.Errorf("first-page 下一章 link missing:\n%s", first)
	}

	last := render(t, ReadPage{Art: Art{ID: 2, Name: "n"}, Read: Read{Page: 3, PageCount: 3, Prev: 2}})
	if !strings.Contains(last, `<span class="bar-item disabled"><span>下一章</span></span>`) {
		t.Errorf("last-page 下一章 disabled state missing:\n%s", last)
	}
}

// TestArtReadLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestArtReadLinkEscaping(t *testing.T) {
	got := render(t, ReadPage{
		Canonical: "https://example.test/art/2/2?a=1&b=2",
		Art:       Art{ID: 2, Name: "链接小说"},
		Read:      Read{Page: 2, PageCount: 3, Prev: 1, Next: 3},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/2/2?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/2/1"`) || !strings.Contains(got, `href="/art/2/3"`) {
		t.Errorf("fixed native read route hrefs missing:\n%s", got)
	}

	// A malicious sibling URL is never a render input here (links are built from
	// the int page numbers), but the canonical field is user-controllable and
	// must be neutralized by html/template.
	evil := render(t, ReadPage{
		Canonical: "javascript:alert(1)",
		Art:       Art{ID: 2, Name: "n"},
		Read:      Read{Page: 1, PageCount: 1},
	})
	if strings.Contains(evil, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", evil)
	}
	if !strings.Contains(evil, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", evil)
	}
}

// TestArtReadEmptyState asserts a minimal, valid page (single chapter, no
// source/hits/date/note/catalog/prev/next) still renders a readable no-JS
// document with the derived fallback title and an empty body.
func TestArtReadEmptyState(t *testing.T) {
	got := render(t, ReadPage{SiteName: "默认站", Art: Art{ID: 2, Name: "空态文章"}, Read: Read{Page: 1, PageCount: 1}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>第1章 - 空态文章 - 默认站</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	for _, absent := range []string{"novel-catalog", "content-note", "novel-popedom-gate"} {
		if strings.Contains(got, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, got)
		}
	}
}

// TestReadPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a faithful round-trip.
func TestReadPageJSONContract(t *testing.T) {
	p := ReadPage{
		SiteName:    "默认站",
		Description: "描述",
		Canonical:   "https://example.test/art/2/2",
		Art: Art{
			ID:       2,
			Name:     "示例小说",
			Hits:     1024,
			Purchase: Purchase{Points: 50},
			Pages:    []Chapter{{Page: 1, Title: "第一章 序"}},
		},
		Read: Read{
			Page:       2,
			PageCount:  3,
			Title:      "第二章 起",
			Note:       "备注",
			Content:    "<p>正文</p>",
			Restricted: false,
			Prev:       1,
			Next:       3,
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// encoding/json HTML-escapes the body HTML by default (<, >, & become
	// \u003c etc.) — the safe default for a JSON island embedded in a page — and
	// Unmarshal faithfully restores it, so the wire contract is stable.
	want := `{"site_name":"默认站","description":"描述","canonical":"https://example.test/art/2/2","art":{"id":2,"name":"示例小说","hits":1024,"purchase":{"points":50},"pages":[{"page":1,"title":"第一章 序"}]},"read":{"page":2,"page_count":3,"title":"第二章 起","note":"备注","content":"\u003cp\u003e正文\u003c/p\u003e","prev":1,"next":3}}`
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

// TestArtReadTemplateName locks the lookup name: ParseFS names the template by
// its base name ("read.html"), which is the exact value the internal page API
// must dispatch to once the render embed glob includes this directory. A rename
// here breaks the future wiring.
func TestArtReadTemplateName(t *testing.T) {
	if readTmpl.Name() != "read.html" {
		t.Errorf("template base name = %q, want %q", readTmpl.Name(), "read.html")
	}
	if readTmpl.Lookup("read.html") == nil {
		t.Errorf("Lookup(%q) is nil", "read.html")
	}
}

// TestArtReadAlternates locks the hreflang alternates (v11 page.alternates)
// rendered as escaped <link rel="alternate"> entries, absent when none are set.
func TestArtReadAlternates(t *testing.T) {
	got := render(t, ReadPage{
		SiteName: "默认站",
		Art:      Art{ID: 2, Name: "示例小说"},
		Read:     Read{Page: 2, PageCount: 3},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/art/2/2"},
			{Lang: "en", Href: "https://example.test/en/art/2/2"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/art/2/2">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/art/2/2">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, ReadPage{SiteName: "默认站", Art: Art{ID: 2, Name: "示例小说"}, Read: Read{Page: 2, PageCount: 3}})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
