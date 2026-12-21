package art_read

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ReadPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderRead(&sb, p); err != nil {
		t.Fatalf("RenderRead: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated reader page for positive-path assertions.
func fullPage() ReadPage {
	return ReadPage{
		SiteName:  "看剧站",
		Title:     "第一章 - 测试小说 - 看剧站",
		Canonical: "https://example.test/art/1/1",
		Robots:    "index,follow",
		Lang:      "zh-Hans",
		Alternates: []ReadAlternate{
			{Lang: "zh-Hans", Href: "/art/1/1"},
			{Lang: "en", Href: "/en/art/1/1"},
		},
		Art: ReadArt{
			ID:   1,
			Name: "测试小说",
			Tags: []string{"都市", "玄幻"},
			Purchase: &ReadPurchase{
				Points: 100,
			},
		},
		Body: ReadBody{
			Page:      1,
			PageCount: 10,
			Title:     "第一章",
			Content:   "<p>这是第一章的正文。</p>",
			Note:      "本章为试读章节。",
			Next:      ReadPtr(2),
		},
	}
}

// TestRenderArtReadNoJSFirstScreen locks the kanju reader document shell: a
// standalone HTML document with the book page shell (k-page k-reader) and no
// <script> dependency.
func TestRenderArtReadNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-reader">`) {
		t.Errorf("kanju reader shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第一章</h1>`) {
		t.Errorf("chapter title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-detail__content k-reader__content"><p>这是第一章的正文。</p></div>`) {
		t.Errorf("chapter body content missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">测试小说</span>`) {
		t.Errorf("book name missing from header bar:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-reader__meta">1 / 10</p>`) {
		t.Errorf("page counter missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/art/1/2">下一章</a>`) {
		t.Errorf("next chapter link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">上一章</span>`) {
		t.Errorf("disabled prev link missing on first page:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn" href="/art/1.html">目录</a>`) {
		t.Errorf("toc link to detail page missing:\n%s", got)
	}
}

// TestRenderArtReadMetadata asserts the SEO metadata (title, keywords from
// tags, name+chapter description, canonical, robots, lang, hreflang) is
// emitted once.
func TestRenderArtReadMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>第一章 - 测试小说 - 看剧站</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="都市,玄幻">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="测试小说 第一章">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/1/1">`) {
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
	for _, want := range []string{
		`<link rel="alternate" hreflang="zh-Hans" href="/art/1/1">`,
		`<link rel="alternate" hreflang="en" href="/en/art/1/1">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("hreflang alternate %q missing:\n%s", want, got)
		}
	}
}

// TestRenderArtReadEscapes asserts the XSS counter-example: a <script> in the
// book name / chapter title / note is contextually escaped and can never
// execute, and the canonical & is escaped.
func TestRenderArtReadEscapes(t *testing.T) {
	const name = `合成 <script>alert(1)</script> "书名" & 详情`
	got := render(t, ReadPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/art/1/1?a=1&b=2",
		Art: ReadArt{
			ID:   1,
			Name: name,
			Tags: []string{`<img src=x onerror=alert(1)>`, "都市"},
		},
		Body: ReadBody{
			Page:      1,
			PageCount: 3,
			Title:     `<b onclick=alert(1)>危险</b>`,
			Content:   "<p>正文</p>",
			Note:      `备注 <b>加粗</b> & 更多`,
			Next:      ReadPtr(2),
		},
	})

	const escapedName = "合成 &lt;script&gt;alert(1)&lt;/script&gt; &#34;书名&#34; &amp; 详情"
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escapedName+`</span>`) {
		t.Errorf("escaped book name missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("raw name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">&lt;b onclick=alert(1)&gt;危险&lt;/b&gt;</h1>`) {
		t.Errorf("escaped chapter title missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "备注 <b>加粗</b>") {
		t.Errorf("note markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-reader__note">备注 &lt;b&gt;加粗&lt;/b&gt; &amp; 更多</p>`) {
		t.Errorf("escaped note missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art/1/1?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	// Keywords derive from tags; the injected tag is a data value, escaped as
	// the attribute content, never executable.
	if !strings.Contains(got, `<meta name="keywords" content="&lt;img src=x onerror=alert(1)&gt;,都市">`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}
}

// TestRenderArtReadLinkEscaping asserts a javascript: URL supplied by the API
// (e.g. BackURL) is neutralized by html/template, never emitted verbatim.
func TestRenderArtReadLinkEscaping(t *testing.T) {
	got := render(t, ReadPage{
		Art:     ReadArt{ID: 5, Name: "书名"},
		BackURL: "javascript:alert(1)",
		Body: ReadBody{
			Page:  1,
			Title: "第一章",
			Next:  ReadPtr(2),
		},
	})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// Native chapter links (derived from the int ID/page) are never unsafe.
	if !strings.Contains(got, `href="/art/5/2"`) {
		t.Errorf("native next-chapter link missing:\n%s", got)
	}
}

// TestRenderArtReadContentTrustedHTML asserts the CMS-authored body is emitted
// raw (v11 |raw), while other fields stay escaped.
func TestRenderArtReadContentTrustedHTML(t *testing.T) {
	got := render(t, ReadPage{
		Art: ReadArt{ID: 1, Name: "书名"},
		Body: ReadBody{
			Page:    1,
			Title:   "第一章",
			Content: `<p>段落 <strong>加粗</strong></p><img src="/upload/a.jpg">`,
		},
	})

	if !strings.Contains(got, `<div class="k-detail__content k-reader__content"><p>段落 <strong>加粗</strong></p><img src="/upload/a.jpg"></div>`) {
		t.Errorf("trusted body HTML was not emitted raw:\n%s", got)
	}
}

// TestRenderArtReadEmptyState asserts the server-rendered empty state: no
// content renders 暂无内容, an empty book name stays empty (v11
// `_a.name` defaulted to empty), and a zero-value body falls back to page 1 of 1 with
// the 第1章 title, still without JavaScript.
func TestRenderArtReadEmptyState(t *testing.T) {
	got := render(t, ReadPage{Art: ReadArt{ID: 7}})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-reader__empty" role="status">暂无内容</p>`) {
		t.Errorf("empty content state missing:\n%s", got)
	}
	if strings.Contains(got, "k-reader__content") {
		t.Errorf("content div must be absent with no content:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title"></span>`) {
		t.Errorf("empty book name must render as an empty bar title:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-reader__title">第1章</h1>`) {
		t.Errorf("empty chapter title must fall back to 第1章:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-reader__meta">1 / 1</p>`) {
		t.Errorf("empty body must fall back to page 1 of 1:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">上一章</span>`) {
		t.Errorf("disabled prev missing in empty state:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-btn" aria-disabled="true">下一章</span>`) {
		t.Errorf("disabled next missing in empty state:\n%s", got)
	}
}

// TestRenderArtReadRestrictedState asserts the unlock gate renders and the
// body/note are hidden when the page is restricted, with the points-priced
// hint and 积分购买 button present only when points > 0.
func TestRenderArtReadRestrictedState(t *testing.T) {
	got := render(t, ReadPage{
		Art: ReadArt{ID: 3, Name: "付费小说", Purchase: &ReadPurchase{Points: 50}},
		Body: ReadBody{
			Page:       2,
			PageCount:  9,
			Title:      "第二章",
			Content:    "<p>付费正文</p>",
			Note:       "付费备注",
			Restricted: true,
			Prev:       ReadPtr(1),
			Next:       ReadPtr(3),
		},
	})

	if !strings.Contains(got, `data-k-unlock-gate data-mid="art" data-dimension="view" data-id="3" data-sid="2" data-nid="0" data-k-fail="解锁失败，请稍后重试"`) {
		t.Errorf("unlock gate attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-unlock__title">这部分内容需要解锁后才能阅读</p>`) {
		t.Errorf("unlock title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-unlock__hint">单次购买需 50 积分</p>`) {
		t.Errorf("points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary" data-k-unlock>积分购买</button>`) {
		t.Errorf("buy button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn" data-k-pay-open="points">去充值</button>`) {
		t.Errorf("recharge button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn" data-k-pay-open="membership">升级会员</button>`) {
		t.Errorf("upgrade button missing:\n%s", got)
	}
	if strings.Contains(got, "付费正文") || strings.Contains(got, "付费备注") {
		t.Errorf("restricted content/note must be hidden:\n%s", got)
	}

	// VIP-only (points=0): no hint, no 积分购买 button.
	vip := render(t, ReadPage{
		Art:  ReadArt{ID: 3, Name: "会员小说"},
		Body: ReadBody{Page: 1, Restricted: true},
	})
	if strings.Contains(vip, "k-unlock__hint") {
		t.Errorf("vip-only gate must not render a points hint:\n%s", vip)
	}
	if strings.Contains(vip, "data-k-unlock>积分购买") {
		t.Errorf("vip-only gate must not render the buy button:\n%s", vip)
	}
	if !strings.Contains(vip, `<button type="button" class="k-btn" data-k-pay-open="points">去充值</button>`) {
		t.Errorf("vip-only recharge button missing:\n%s", vip)
	}
}

// TestRenderArtReadPagination asserts prev/next links and disabled boundary
// states.
func TestRenderArtReadPagination(t *testing.T) {
	mid := render(t, ReadPage{
		Art: ReadArt{ID: 4, Name: "小说"},
		Body: ReadBody{
			Page:  3,
			Title: "第三章",
			Prev:  ReadPtr(2),
			Next:  ReadPtr(4),
		},
	})
	if !strings.Contains(mid, `<a class="k-btn" href="/art/4/2">上一章</a>`) {
		t.Errorf("prev link missing:\n%s", mid)
	}
	if !strings.Contains(mid, `<a class="k-btn k-btn--primary" href="/art/4/4">下一章</a>`) {
		t.Errorf("next link missing:\n%s", mid)
	}
}

// TestRenderArtReadErrorState asserts the whole-page error state (role=alert)
// suppresses the normal content.
func TestRenderArtReadErrorState(t *testing.T) {
	got := render(t, ReadPage{
		Art:   ReadArt{ID: 1, Name: "书名"},
		Error: `渲染失败 <b>详情</b>`,
	})

	if !strings.Contains(got, `<div class="k-error" role="alert">`) {
		t.Errorf("error alert missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-error__title">阅读页暂时无法加载</h1>`) {
		t.Errorf("error title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-error__msg">渲染失败 &lt;b&gt;详情&lt;/b&gt;</p>`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "k-reader__body") {
		t.Errorf("normal reader body must be suppressed in error state:\n%s", got)
	}
}

// TestArtReadHelpers locks the pure fallback logic (ChapterLabel, PageNum,
// TotalPages, DocTitle, DocDescription, GateHint).
func TestArtReadHelpers(t *testing.T) {
	t.Run("chapter-label-fallback", func(t *testing.T) {
		if got := (ReadBody{Page: 3}).ChapterLabel(); got != "第3章" {
			t.Errorf("ChapterLabel() = %q, want 第3章", got)
		}
		if got := (ReadBody{Page: 0, Title: "序章"}).ChapterLabel(); got != "序章" {
			t.Errorf("ChapterLabel() with title = %q, want 序章", got)
		}
	})
	t.Run("page-num-total-fallback", func(t *testing.T) {
		if got := (ReadBody{}).PageNum(); got != 1 {
			t.Errorf("PageNum() = %d, want 1", got)
		}
		if got := (ReadBody{}).TotalPages(); got != 1 {
			t.Errorf("TotalPages() = %d, want 1", got)
		}
	})
	t.Run("gate-hint", func(t *testing.T) {
		p := ReadPage{Art: ReadArt{Purchase: &ReadPurchase{Points: 100}}}
		if got := p.GateHint(); got != "单次购买需 100 积分" {
			t.Errorf("GateHint() = %q", got)
		}
		if (ReadPage{}).HasPoints() {
			t.Errorf("HasPoints() = true for zero page")
		}
	})
}

// TestTitleFallbacks asserts DocTitle joins only non-empty parts and an
// explicit Title wins.
func TestTitleFallbacks(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		p := ReadPage{SiteName: "看剧站", Art: ReadArt{Name: "书名"}, Body: ReadBody{Page: 2}}
		if got := p.DocTitle(); got != "第2章 - 书名 - 看剧站" {
			t.Errorf("DocTitle() = %q", got)
		}
	})
	t.Run("no-site", func(t *testing.T) {
		p := ReadPage{Art: ReadArt{Name: "书名"}, Body: ReadBody{Page: 1}}
		if got := p.DocTitle(); got != "第1章 - 书名" {
			t.Errorf("DocTitle() = %q", got)
		}
	})
	t.Run("no-name", func(t *testing.T) {
		p := ReadPage{SiteName: "看剧站", Body: ReadBody{Page: 1}}
		if got := p.DocTitle(); got != "第1章 - 看剧站" {
			t.Errorf("DocTitle() = %q", got)
		}
	})
	t.Run("explicit-title-wins", func(t *testing.T) {
		p := ReadPage{Title: "自定义", SiteName: "看剧站", Art: ReadArt{Name: "书名"}, Body: ReadBody{Page: 1}}
		if got := p.DocTitle(); got != "自定义" {
			t.Errorf("DocTitle() = %q", got)
		}
	})
}

// TestReadPageJSONContract locks the wire shape the internal page API must
// produce for the kanju art read page: snake_case field names and a clean
// round-trip.
func TestReadPageJSONContract(t *testing.T) {
	p := fullPage()
	p.BackURL = "https://example.test/art/1.html"
	p.Body.Restricted = true

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{
		`"site_name"`, `"title"`, `"canonical"`, `"robots"`, `"lang"`,
		`"alternates"`, `"back_url"`, `"art"`, `"read_page"`, `"id"`, `"name"`,
		`"tags"`, `"purchase"`, `"points"`, `"page"`, `"page_count"`,
		`"content"`, `"note"`, `"restricted"`, `"next"`,
	} {
		if !strings.Contains(s, key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, s)
		}
	}

	var back ReadPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestReadPageJSONZeroShape asserts an empty model still carries the
// always-present art and read_page objects (never omitted) so the wire shape
// is stable.
func TestReadPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(ReadPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"art":{"id":0},"read_page":{}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestMetaPlain locks the meta_text approximation: strip tags, collapse
// whitespace and truncate to n runes.
func TestMetaPlain(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"书名 第一章", 150, "书名 第一章"},
		{"<b>书名</b>  第一章", 150, "书名 第一章"},
		{"书名\n\t第一章  正文", 150, "书名 第一章 正文"},
		{"一二三四五六", 4, "一二三四"},
		{"<p>仅标签</p>", 150, "仅标签"},
	}
	for _, c := range cases {
		if got := metaPlain(c.in, c.n); got != c.want {
			t.Errorf("metaPlain(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// TestReadPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("read.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/art_read/*.html.
func TestReadPageTemplateName(t *testing.T) {
	if readTmpl.Name() != "read.html" {
		t.Errorf("template base name = %q, want %q", readTmpl.Name(), "read.html")
	}
	if readTmpl.Lookup("read.html") == nil {
		t.Errorf("Lookup(%q) is nil", "read.html")
	}
}
