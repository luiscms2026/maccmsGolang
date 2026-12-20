package plotindex

import (
	"errors"
	"strings"
	"testing"
)

// failWriter returns an error on the first write, so Render must surface the
// write error instead of swallowing it (错误态 contract).
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func renderIndex(t *testing.T, p IndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestIndexTitle locks the v11 plot/index.twig title rule:
// plot.name [+ " - 第{page}页"] - site.name, where the page suffix only
// appears when page > 1 (theme_lang fallbacks are fixed zh-Hans).
func TestIndexTitle(t *testing.T) {
	cases := []struct {
		name     string
		plotName string
		siteName string
		page     int
		want     string
	}{
		{"page1", "剧情首页", "默认站", 1, "剧情首页 - 默认站"},
		{"page2", "剧情首页", "默认站", 2, "剧情首页 - 第2页 - 默认站"},
		{"pageN", "剧情首页", "默认站", 7, "剧情首页 - 第7页 - 默认站"},
		{"pageZero", "剧情首页", "默认站", 0, "剧情首页 - 默认站"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IndexTitle(tc.plotName, tc.siteName, tc.page); got != tc.want {
				t.Errorf("IndexTitle(%q,%q,%d) = %q, want %q",
					tc.plotName, tc.siteName, tc.page, got, tc.want)
			}
		})
	}
}

// TestRenderIndexNoJSFirstScreen asserts the index page is a standalone HTML
// document whose title/keywords/description/canonical/robots are served
// server-side and escaped, with no <script> dependency (v11 plot/index.twig
// emits keywords + description meta, unlike plot/search.twig).
func TestRenderIndexNoJSFirstScreen(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName:  "默认站",
		Title:     IndexTitle(`剧情 <首页> "标题" & 详情`, "默认站", 2),
		Canonical: "https://example.test/plot?page=2",
		Robots:    "index,follow",
		Page:      2,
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

	// The title carries the index rule (plot.name + 第{page}页 suffix) and is
	// escaped in <title>.
	if !strings.Contains(got, "剧情 &lt;首页&gt; &#34;标题&#34; &amp; 详情 - 第2页 - 默认站") {
		t.Errorf("escaped index title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<首页>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/plot?page=2"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	// Faithful presence: plot/index.twig renders maccms.seo.plot.key/des.
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新,剧情前瞻,剧情完结">`) {
		t.Errorf("index page must emit the v11 出厂 keywords meta:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("index page must emit the v11 出厂 description meta:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title">分集剧情</h2>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
}

// TestRenderIndexTitleFallback asserts an empty Title falls back to SiteName
// without a dangling separator.
func TestRenderIndexTitleFallback(t *testing.T) {
	got := renderIndex(t, IndexPage{SiteName: "默认站"})
	if !strings.Contains(got, "<title>默认站</title>") {
		t.Errorf("empty title must fall back to SiteName:\n%s", got)
	}
}

// TestRenderIndexMetaFallback asserts empty Keywords/Description fall back to
// the v11 SEO 出厂值 (the integrator may override them; the slice must never
// emit an empty meta attribute).
func TestRenderIndexMetaFallback(t *testing.T) {
	got := renderIndex(t, IndexPage{SiteName: "默认站"})
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新,剧情前瞻,剧情完结">`) {
		t.Errorf("keywords meta must fall back to the v11 出厂值:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("description meta must fall back to the v11 出厂值:\n%s", got)
	}

	// An explicit override wins.
	custom := renderIndex(t, IndexPage{SiteName: "默认站", Keywords: "自定义词", Description: "自定义描述"})
	if !strings.Contains(custom, `<meta name="keywords" content="自定义词">`) {
		t.Errorf("explicit keywords override missing:\n%s", custom)
	}
	if !strings.Contains(custom, `<meta name="description" content="自定义描述">`) {
		t.Errorf("explicit description override missing:\n%s", custom)
	}
}

// TestRenderIndexEscapesContent is the XSS counterexample: grid items and the
// keyword echo must be escaped, and unsafe URL schemes neutralized by
// html/template's contextual URL filtering.
func TestRenderIndexEscapesContent(t *testing.T) {
	got := renderIndex(t, IndexPage{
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

// TestRenderIndexEmptyState is the missing-data counterexample: an index with
// no items must render the server-side empty placeholder, still without
// JavaScript and without item rows.
func TestRenderIndexEmptyState(t *testing.T) {
	got := renderIndex(t, IndexPage{SiteName: "默认站"})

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
}

// TestRenderIndexSearchForm asserts the /plot/search keyword form renders
// server-side with the keyword escaped in the input value (the index page
// carries the same form as the search page; wd is empty on the index).
func TestRenderIndexSearchForm(t *testing.T) {
	got := renderIndex(t, IndexPage{SiteName: "默认站", SearchValue: `a"b<c>&d`})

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
	empty := renderIndex(t, IndexPage{SiteName: "默认站"})
	if !strings.Contains(empty, `value=""`) {
		t.Errorf("empty search value must still render:\n%s", empty)
	}
}

// TestRenderIndexPager asserts the pager composes its URLs against the index
// base (/plot) and marks the current page active.
func TestRenderIndexPager(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName:   "默认站",
		Page:       2,
		TotalPages: 5,
		PageBase:   "/plot",
	})

	if !strings.Contains(got, `href="/plot?page=1"`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/plot?page=5"`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden_xs active"><a href="/plot?page=2">2</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, "共有</span> 5 <span>页</span>") {
		t.Errorf("page tips total missing:\n%s", got)
	}
	if strings.Contains(got, `href="/plot/search?page=`) {
		t.Errorf("index pager must not use the search base /plot/search:\n%s", got)
	}

	// A single-page index renders no pager navigation at all.
	single := renderIndex(t, IndexPage{SiteName: "默认站", Page: 1, TotalPages: 1, PageBase: "/plot"})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "page_tips"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderIndexErrorPropagation asserts Render surfaces template write
// errors (错误态: the SSR handler maps a non-nil error to the controlled 502
// error page; this slice must not swallow it).
func TestRenderIndexErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, IndexPage{SiteName: "默认站", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestRenderIndexCanonicalPaged locks the v11 PagedCanonical shape the
// internal page API must supply: page 1 canonical is the bare /plot, page N
// carries ?page=N (the API sets IndexPage.Canonical; the template only echoes
// it verbatim and escaped).
func TestRenderIndexCanonicalPaged(t *testing.T) {
	one := renderIndex(t, IndexPage{SiteName: "默认站", Canonical: "/plot"})
	if !strings.Contains(one, `<link rel="canonical" href="/plot">`) {
		t.Errorf("page-1 canonical missing:\n%s", one)
	}
	two := renderIndex(t, IndexPage{SiteName: "默认站", Canonical: "/plot?page=2"})
	if !strings.Contains(two, `<link rel="canonical" href="/plot?page=2">`) {
		t.Errorf("page-2 canonical missing:\n%s", two)
	}
	if n := strings.Count(two, "<link rel=\"canonical\""); n != 1 {
		t.Errorf("expected exactly 1 canonical link, got %d:\n%s", n, two)
	}
}

// TestRenderIndexAlternates asserts the hreflang alternate set renders
// server-side (v11 base.twig `page.alternates`) and is escaped, with the
// default-language href unprefixed and non-default prefixed /:lang.
func TestRenderIndexAlternates(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/plot"},
			{Lang: "ja", Href: "/ja/plot"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="ja" href="/ja/plot">`) {
		t.Errorf("prefixed alternate missing:\n%s", got)
	}

	// No alternates → no alternate links at all.
	none := renderIndex(t, IndexPage{SiteName: "默认站"})
	if strings.Contains(none, `<link rel="alternate"`) {
		t.Errorf("empty alternate set must not render alternate links:\n%s", none)
	}
}

// TestRenderIndexPagerWindow locks the v11 type_paging window math (page 5 of
// 9: window 3..7 with both ellipses and the explicit last-page link).
func TestRenderIndexPagerWindow(t *testing.T) {
	got := renderIndex(t, IndexPage{
		SiteName:   "默认站",
		Page:       5,
		TotalPages: 9,
		PageBase:   "/plot",
	})

	for _, want := range []string{
		`<li class="hidden_xs"><a href="/plot?page=1">1</a></li>`,
		`<li class="hidden_xs"><span class="btns_disad">...</span></li>`,
		`<li class="hidden_xs"><a href="/plot?page=3">3</a></li>`,
		`<li class="hidden_xs active"><a href="/plot?page=5">5</a></li>`,
		`<li class="hidden_xs"><a href="/plot?page=7">7</a></li>`,
		`<li class="hidden_xs"><a href="/plot?page=9">9</a></li>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager window missing %q:\n%s", want, got)
		}
	}
}
