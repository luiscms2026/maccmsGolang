package plot

import (
	"strings"
	"testing"
)

func renderSearch(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderSearch(&sb, p); err != nil {
		t.Fatalf("RenderSearch: %v", err)
	}
	return sb.String()
}

// TestSearchTitle locks the v11 plot/search.twig title rule:
// 搜索：{wd} - 分集剧情 - site.name (theme_lang fallbacks are fixed zh-Hans).
func TestSearchTitle(t *testing.T) {
	got := SearchTitle("合成剧情", "默认站")
	want := "搜索：合成剧情 - 分集剧情 - 默认站"
	if got != want {
		t.Errorf("SearchTitle() = %q, want %q", got, want)
	}
	// An empty keyword still follows the same rule (v11 renders 搜索： - …).
	if got := SearchTitle("", "默认站"); got != "搜索： - 分集剧情 - 默认站" {
		t.Errorf("SearchTitle(empty) = %q", got)
	}
}

// TestRenderSearchNoJSFirstScreen asserts the search page is a standalone HTML
// document whose title/canonical/robots are served server-side and escaped,
// with no <script> dependency and no keywords/description meta (v11
// plot/search.twig defines no meta block, unlike plot/index.twig).
func TestRenderSearchNoJSFirstScreen(t *testing.T) {
	got := renderSearch(t, Page{
		SiteName:  "默认站",
		Title:     SearchTitle(`合成 <剧情> "标题" & 详情`, "默认站"),
		Canonical: "https://example.test/plot/search",
		Robots:    "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}

	// The title carries the search rule and is escaped in <title>.
	if !strings.Contains(got, "搜索：合成 &lt;剧情&gt; &#34;标题&#34; &amp; 详情 - 分集剧情 - 默认站") {
		t.Errorf("escaped search title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<剧情>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/plot/search"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	// Faithful absence: plot/search.twig has no meta block.
	if strings.Contains(got, `<meta name="keywords"`) {
		t.Errorf("search page must not emit keywords meta (no meta block in v11):\n%s", got)
	}
	if strings.Contains(got, `<meta name="description"`) {
		t.Errorf("search page must not emit description meta (no meta block in v11):\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title">分集剧情</h2>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
}

// TestRenderSearchTitleFallback asserts an empty Title falls back to SiteName
// (same shell convention as the index page) without a trailing dangling
// separator.
func TestRenderSearchTitleFallback(t *testing.T) {
	got := renderSearch(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, "<title>默认站</title>") {
		t.Errorf("empty title must fall back to SiteName:\n%s", got)
	}
}

// TestRenderSearchEscapesContent is the XSS counterexample: grid items and the
// keyword echo must be escaped, and unsafe URL schemes neutralized by
// html/template's contextual URL filtering.
func TestRenderSearchEscapesContent(t *testing.T) {
	got := renderSearch(t, Page{
		SiteName:    "默认站",
		SearchValue: `<script>alert(1)</script>" onfocus="x`,
		Items: []Item{
			{ID: 1, Name: "<script>alert(1)</script>", Pic: "/pic/1.jpg"},
			{ID: 2, Name: "第二集 & 续集", Pic: "/pic/2.jpg?x=1&y=2"},
			{ID: 3, Name: "危险协议", Pic: "javascript:alert(1)", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/pic/2.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, `onfocus="x`) {
		t.Errorf("keyword echo must not break out of the input value attribute:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_item"`) {
		t.Errorf("default theme plot grid item class missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/plot/1"`) {
		t.Errorf("plot card fallback link missing:\n%s", got)
	}
}

// TestRenderSearchEmptyState is the missing-data counterexample: a search with
// no items must render the server-side empty placeholder, still without
// JavaScript and without item rows.
func TestRenderSearchEmptyState(t *testing.T) {
	got := renderSearch(t, Page{SiteName: "默认站", SearchValue: "不存在的词"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="no-data"`) {
		t.Errorf("empty-state row class missing:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("empty page must not render item rows:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// The keyword is still echoed into the form so the user can refine it.
	if !strings.Contains(got, `value="不存在的词"`) {
		t.Errorf("empty search must still echo the keyword:\n%s", got)
	}
}

// TestRenderSearchSearchForm asserts the /plot/search keyword form renders
// server-side with the keyword escaped in the input value.
func TestRenderSearchSearchForm(t *testing.T) {
	got := renderSearch(t, Page{SiteName: "默认站", SearchValue: `a"b<c>&d`})

	if !strings.Contains(got, `<form class="plot-search" method="get" action="/plot/search">`) {
		t.Errorf("plot search form missing or wrong action:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" name="wd"`) {
		t.Errorf("search input missing:\n%s", got)
	}
	if strings.Contains(got, `value="a"b<c>&d"`) {
		t.Errorf("search value was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `value="a&#34;b&lt;c&gt;&amp;d"`) {
		t.Errorf("escaped search value missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit">搜索</button>`) {
		t.Errorf("search submit button missing:\n%s", got)
	}

	// Empty keyword still renders the (empty) input value.
	empty := renderSearch(t, Page{SiteName: "默认站"})
	if !strings.Contains(empty, `value=""`) {
		t.Errorf("empty search value must still render:\n%s", empty)
	}
}

// TestRenderSearchPager asserts the pager composes its URLs against the search
// base (/plot/search) and marks the current page active.
func TestRenderSearchPager(t *testing.T) {
	got := renderSearch(t, Page{
		SiteName:    "默认站",
		SearchValue: "剧情",
		Page:        2,
		TotalPages:  5,
		PageBase:    "/plot/search",
	})

	if !strings.Contains(got, `href="/plot/search?page=1"`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/plot/search?page=5"`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden_xs active"><a href="/plot/search?page=2">2</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, "共有</span> 5 <span>页</span>") {
		t.Errorf("page tips total missing:\n%s", got)
	}
	if strings.Contains(got, `href="/plot?page=`) {
		t.Errorf("search pager must not use the index base /plot:\n%s", got)
	}

	// A single-page search renders no pager navigation at all.
	single := renderSearch(t, Page{SiteName: "默认站", Page: 1, TotalPages: 1, PageBase: "/plot/search"})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "page_tips"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderSearchErrorPropagation asserts RenderSearch surfaces template write
// errors (错误态: the SSR handler maps a non-nil error to the controlled 502
// error page; this slice must not swallow it).
func TestRenderSearchErrorPropagation(t *testing.T) {
	err := RenderSearch(failWriter{}, Page{SiteName: "默认站", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("RenderSearch must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestRenderSearchCanonicalPaged locks the v11 PagedCanonical shape the
// internal page API must supply: page 1 canonical is the bare /plot/search,
// page N carries ?page=N (the API sets Page.Canonical; the template only
// echoes it verbatim and escaped).
func TestRenderSearchCanonicalPaged(t *testing.T) {
	one := renderSearch(t, Page{SiteName: "默认站", Canonical: "/plot/search"})
	if !strings.Contains(one, `<link rel="canonical" href="/plot/search">`) {
		t.Errorf("page-1 canonical missing:\n%s", one)
	}
	two := renderSearch(t, Page{SiteName: "默认站", Canonical: "/plot/search?page=2"})
	if !strings.Contains(two, `<link rel="canonical" href="/plot/search?page=2">`) {
		t.Errorf("page-2 canonical missing:\n%s", two)
	}
	if n := strings.Count(two, "<link rel=\"canonical\""); n != 1 {
		t.Errorf("expected exactly 1 canonical link, got %d:\n%s", n, two)
	}
}

// TestRenderSearchAlternates locks the hreflang alternates on the search page.
func TestRenderSearchAlternates(t *testing.T) {
	got := renderSearch(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/plot/search?wd=x"},
			{Lang: "en", Href: "https://example.test/en/plot/search?wd=x"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/plot/search?wd=x">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/plot/search?wd=x">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}
