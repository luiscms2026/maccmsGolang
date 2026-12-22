package artshow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic /art/show page exercising every rendered block:
// a page-2 result with a heading, description/keywords/canonical/robots, two
// article rows (one with a cover, one without), a total count and prev/next.
func fullPage() ShowPage {
	return ShowPage{
		SiteName:    "默认站",
		Title:       "小说 - 第2页 - 默认站",
		Description: "全站小说的示例描述",
		Keywords:    "小说,连载",
		Canonical:   "https://example.test/art/show?page=2",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		TypeName:    "小说",
		Total:       12,
		Page:        2,
		TotalPages:  3,
		Items: []ArtItem{
			{
				Title:     "第一篇小说",
				URL:       "/art/1.html",
				Pic:       "https://example.test/u/a.jpg",
				Blurb:     "第一篇的简介",
				Remarks:   "完结",
				Author:    "作者甲",
				Hits:      1024,
				UpdatedAt: "2024-06-01",
			},
			{
				Title:     "第二篇小说",
				URL:       "/art/2.html",
				Blurb:     "第二篇的简介",
				Remarks:   "连载中",
				Author:    "作者乙",
				Hits:      512,
				UpdatedAt: "2024-06-02",
			},
		},
		Prev: "/art/show?page=1&order=time",
		Next: "/art/show?page=3&order=time",
	}
}

// TestShowDocumentShell locks the default theme document shell: a standalone
// HTML document with the default theme language, the mobile viewport meta and
// the art-show body class.
func TestShowDocumentShell(t *testing.T) {
	got := render(t, ShowPage{SiteName: "默认站", TypeName: "小说"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="art-show-body"`) {
		t.Errorf("default theme art/show body class missing:\n%s", got)
	}
}

// TestShowMetadata asserts title, description, keywords, canonical and robots
// render, plus the article channel heading and the total count unit (篇).
func TestShowMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>小说 - 第2页 - 默认站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="全站小说的示例描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="小说,连载">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art/show?page=2">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="mac-catalog-show__title">小说</h1>`) {
		t.Errorf("article channel heading missing:\n%s", got)
	}
	if !strings.Contains(got, "共有 12 篇") {
		t.Errorf("total count missing or wrong unit:\n%s", got)
	}
}

// TestShowNoJSFirstScreen asserts the first screen is a standalone, escaped,
// script-free document.
func TestShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "默认站",
		Title:    `合成 <小说> "标题" & 详情`,
		TypeName: "小说",
		Items:    []ArtItem{{Title: "第一集", URL: "/art/1.html"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
}

// TestShowRendersArticleRows asserts each article is listed server-side with
// the artlist row shape, escaped title/blurb/author, the 完结/连载中 status
// class and the 阅读 count, without JavaScript.
func TestShowRendersArticleRows(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "默认站",
		TypeName: "小说",
		Items: []ArtItem{
			{Title: "完结篇", URL: "/art/1.html", Remarks: "完结", Author: "作者甲", Hits: 1024, UpdatedAt: "2024-06-01"},
			{Title: "连载篇", URL: "/art/2.html", Remarks: "连载中", Blurb: "一段 <b>简介</b>", Author: "作者乙", Hits: 512, UpdatedAt: "2024-06-02"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="artlist artlist--novel mac-catalog-show__list"`) {
		t.Errorf("default theme article list class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--end">完结</span>`) {
		t.Errorf("ended status class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--ongoing">连载中</span>`) {
		t.Errorf("ongoing status class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_author">作者甲</span>`) {
		t.Errorf("author missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artyd">1024阅读</span>`) {
		t.Errorf("read count missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_time">2024-06-01</span>`) {
		t.Errorf("update time missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 &lt;b&gt;简介&lt;/b&gt;") {
		t.Errorf("blurb was not escaped:\n%s", got)
	}
	if strings.Contains(got, "一段 <b>简介</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
}

// TestShowRowWithCover asserts the cover renders as a plain server-side <img>
// and the no-cover row carries the no_artpic class (v11 art_box).
func TestShowRowWithCover(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "默认站",
		TypeName: "小说",
		Items: []ArtItem{
			{Title: "有封面", URL: "/art/1.html", Pic: "https://example.test/u/a.jpg"},
			{Title: "无封面", URL: "/art/2.html"},
		},
	})

	if !strings.Contains(got, `<div class="artlist_img"><a class="artlist_thumb" href="/art/1.html" title="有封面" aria-hidden="true" tabindex="-1"><img src="https://example.test/u/a.jpg" alt="有封面" loading="lazy"></a></div>`) {
		t.Errorf("cover image block missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="artlist_item no_artpic">`) {
		t.Errorf("no_artpic class missing on the no-cover row:\n%s", got)
	}
	// The no-cover row's <li> must not contain an artlist_img block.
	noPicStart := strings.Index(got, `<li class="artlist_item no_artpic">`)
	if noPicStart < 0 {
		t.Fatalf("no-cover row not found:\n%s", got)
	}
	noPicLi := got[noPicStart:]
	if idx := strings.Index(noPicLi, "artlist_img"); idx >= 0 && idx < strings.Index(noPicLi, "</li>") {
		t.Errorf("no-cover row must not render a cover block:\n%s", got)
	}
}

// TestShowEmptyState asserts the server-rendered empty placeholder appears when
// there are no items, still without JavaScript.
func TestShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "默认站", TypeName: "小说"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "artlist_item") {
		t.Errorf("empty list must not render any item:\n%s", got)
	}
}

// TestShowPager asserts prev/next render server-side with rel hints and
// ampersand escaping, plus the page tips, and that the pager is empty when
// neither prev/next nor multiple pages are present.
func TestShowPager(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:   "默认站",
		TypeName:   "小说",
		Page:       2,
		TotalPages: 3,
		Prev:       "/art/show?page=1&order=time",
		Next:       "/art/show?page=3&order=time",
	})

	if !strings.Contains(got, `rel="prev" href="/art/show?page=1&amp;order=time"`) {
		t.Errorf("prev link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/art/show?page=3&amp;order=time"`) {
		t.Errorf("next link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, "当前 第 2 页 / 共有 3 页") {
		t.Errorf("page tips missing:\n%s", got)
	}

	empty := render(t, ShowPage{SiteName: "默认站", TypeName: "小说"})
	if strings.Contains(empty, "mac-paging__prev") || strings.Contains(empty, "mac-paging__next") {
		t.Errorf("pager should be empty without prev/next:\n%s", empty)
	}
	if strings.Contains(empty, "page_tips") {
		t.Errorf("page tips should be empty with a single page:\n%s", empty)
	}
}

// TestShowPageDefaultsToPageOne asserts a zero Page resolves to page 1 in the
// rendered tips, matching v11's `pagination.page ?? 1`.
func TestShowPageDefaultsToPageOne(t *testing.T) {
	got := render(t, ShowPage{SiteName: "默认站", TypeName: "小说", TotalPages: 5})
	if !strings.Contains(got, "当前 第 1 页 / 共有 5 页") {
		t.Errorf("zero Page must resolve to page 1:\n%s", got)
	}
}

// TestShowTitleOrFallback asserts TitleOr rebuilds the v11 title block from the
// channel name + optional 第N页 suffix + site name, and prefers the
// pre-resolved Title.
func TestShowTitleOrFallback(t *testing.T) {
	cases := []struct {
		name string
		p    ShowPage
		want string
	}{
		{"pre-resolved", ShowPage{Title: "自定义标题", SiteName: "S", TypeName: "小说"}, "自定义标题"},
		{"page-1", ShowPage{SiteName: "S", TypeName: "小说", Page: 1}, "小说 - S"},
		{"page-2", ShowPage{SiteName: "S", TypeName: "小说", Page: 2}, "小说 - 第2页 - S"},
		{"no-site", ShowPage{TypeName: "小说", Page: 2}, "小说 - 第2页"},
		{"default-heading", ShowPage{SiteName: "S"}, "小说 - S"},
		{"empty", ShowPage{}, "小说"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TitleOr(); got != tc.want {
				t.Errorf("TitleOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestShowHeadingFallback asserts Heading falls back to 小说 when TypeName is
// empty.
func TestShowHeadingFallback(t *testing.T) {
	if got := (ShowPage{}).Heading(); got != "小说" {
		t.Errorf("Heading() empty = %q, want 小说", got)
	}
	if got := (ShowPage{TypeName: "文章"}).Heading(); got != "文章" {
		t.Errorf("Heading() = %q, want 文章", got)
	}
}

// TestShowLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestShowLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "默认站",
		TypeName:  "小说",
		Canonical: "https://example.test/art/show?a=1&b=2",
		Items: []ArtItem{
			{Title: "带参数", URL: "/art/1?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/art/show?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestShowTemplateName locks the lookup name: ParseFS names the template by its
// base name ("show.html"), which is the exact value the page API must put in
// the template name once the render embed glob includes templates/default/
// html-art-show-twig/*. A rename here breaks the lookup.
func TestShowTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the default theme /art/show page: exact field names, declaration
// order and the article item fields.
func TestShowPageJSONContract(t *testing.T) {
	p := ShowPage{
		SiteName:    "默认站",
		Title:       "小说 - 默认站",
		Description: "示例描述",
		Keywords:    "小说,连载",
		Canonical:   "https://example.test/art/show",
		Robots:      "index,follow",
		TypeName:    "小说",
		Total:       12,
		Page:        2,
		TotalPages:  3,
		Items: []ArtItem{
			{
				Title:     "第一篇小说",
				URL:       "/art/1.html",
				Pic:       "https://example.test/u/a.jpg",
				Blurb:     "第一篇的简介",
				Remarks:   "完结",
				Author:    "作者甲",
				Hits:      1024,
				UpdatedAt: "2024-06-01",
			},
		},
		Prev: "/art/show?page=1",
		Next: "/art/show?page=3",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"小说 - 默认站","description":"示例描述","keywords":"小说,连载","canonical":"https://example.test/art/show","robots":"index,follow","type_name":"小说","total":12,"page":2,"total_pages":3,"items":[{"title":"第一篇小说","url":"/art/1.html","pic":"https://example.test/u/a.jpg","blurb":"第一篇的简介","remarks":"完结","author":"作者甲","hits":1024,"updated_at":"2024-06-01"}],"prev":"/art/show?page=1","next":"/art/show?page=3"}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderArtShowAlternates locks the hreflang alternates on the /art/show page.
func TestRenderArtShowAlternates(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/art/show"},
			{Lang: "en", Href: "https://example.test/en/art/show"},
		},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/art/show">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/art/show">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	bare := render(t, ShowPage{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
