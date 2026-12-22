package plot

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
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

// failWriter returns an error on the first write, so Render must surface the
// underlying template write error (错误态传播) instead of swallowing it.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

// TestRenderNoJSFirstScreen asserts the page is a standalone HTML document whose
// title/keywords/description/canonical/robots are all served server-side and
// escaped, with no <script> dependency in the first screen.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <剧情> "标题" & 详情`,
		Keywords:    "剧情连载,剧情更新",
		Description: "合成描述",
		Canonical:   "https://example.test/plot",
		Robots:      "index,follow",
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

	const escaped = "合成 &lt;剧情&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/plot"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if strings.Contains(got, "<剧情>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title">分集剧情</h2>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
}

// TestRenderDefaults asserts keywords/description are always emitted (v11
// plot/index.twig renders them unconditionally) and fall back to the v11 SEO
// 出厂值 when the model leaves them empty; the title falls back to SiteName.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新,剧情前瞻,剧情完结">`) {
		t.Errorf("default keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("default description meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>默认站</title>") {
		t.Errorf("empty title must fall back to SiteName:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title">分集剧情</h2>`) {
		t.Errorf("default heading missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts grid items are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", Pic: "/pic/1.jpg"},
			{ID: 2, Name: "第二集 & 续集", Pic: "/pic/2.jpg?x=1&y=2"},
			{ID: 3, Name: "危险协议", Pic: "javascript:alert(1)", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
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
	if !strings.Contains(got, `class="vodlist_item"`) {
		t.Errorf("default theme plot grid item class missing:\n%s", got)
	}
	// The fallback link uses the fixed /plot/{id} route when Href is empty.
	if !strings.Contains(got, `href="/plot/1"`) {
		t.Errorf("plot card fallback link missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the server-rendered empty placeholder appears
// when there are no items, still without JavaScript and without item rows.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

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

// TestRenderSearchForm asserts the /plot/search keyword form renders server-side
// with the keyword escaped in the input value.
func TestRenderSearchForm(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", SearchValue: `a"b<c>&d`})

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
	empty := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(empty, `value=""`) {
		t.Errorf("empty search value must still render:\n%s", empty)
	}
}

// TestRenderPager asserts prev/next/first/last render server-side with correct
// no-JS hrefs, the current page is marked active, and the pager is empty when
// the page has no pagination data.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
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
	if !strings.Contains(got, `class="page text_center cleafix"`) {
		t.Errorf("v11 pager ul class missing:\n%s", got)
	}

	// A single-page list renders no pager navigation at all.
	single := render(t, Page{SiteName: "默认站", Page: 1, TotalPages: 1, PageBase: "/plot"})
	for _, s := range []string{"首页", "尾页", "上一页", "下一页", "page_tips"} {
		if strings.Contains(single, s) {
			t.Errorf("single-page pager must not render %q:\n%s", s, single)
		}
	}
}

// TestRenderPagerWindow locks the v11 type_paging window (cur±2, clamped), the
// leading "1 …" group and the trailing "… total" group.
func TestRenderPagerWindow(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Page:       5,
		TotalPages: 20,
		PageBase:   "/plot",
	})

	for _, n := range []int{3, 4, 5, 6, 7} {
		if !strings.Contains(got, `href="/plot?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
	// Leading group: page "1" link then "…".
	if !strings.Contains(got, `<li class="hidden_xs"><a href="/plot?page=1">1</a></li>`) {
		t.Errorf("leading page-1 link missing:\n%s", got)
	}
	// Trailing group: "…" then the explicit last-page link (20).
	if !strings.Contains(got, `<li class="hidden_xs"><a href="/plot?page=20">20</a></li>`) {
		t.Errorf("trailing last-page link missing:\n%s", got)
	}
	// Exactly two ellipsis markers (leading and trailing).
	if n := strings.Count(got, `class="btns_disad">...</span>`); n != 2 {
		t.Errorf("expected 2 ellipsis markers, got %d:\n%s", n, got)
	}
	// Pages outside the window are not rendered as links.
	if strings.Contains(got, `href="/plot?page=2"`) || strings.Contains(got, `href="/plot?page=8"`) {
		t.Errorf("out-of-window page links must not render:\n%s", got)
	}
}

// TestRenderPagerWindowTail locks the trailing group when the window ends one
// before the last page (v11 `_last < _total` renders the total link without a
// "…" when `_last == _total - 1`).
func TestRenderPagerWindowTail(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Page:       3,
		TotalPages: 6,
		PageBase:   "/plot",
	})

	// first=max(1,1)=1, last=min(6,5)=5; no leading group; trailing shows "6"
	// without a "…" (last == total-1).
	if strings.Contains(got, `<li class="hidden_xs"><span class="btns_disad">...</span></li>`) {
		t.Errorf("trailing ellipsis must not render when last == total-1:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden_xs"><a href="/plot?page=6">6</a></li>`) {
		t.Errorf("trailing last-page link missing:\n%s", got)
	}
}

// TestRenderPagerOverflow is the regression guard for the v11 legal over-total
// page: a page number beyond total+2 must render an empty number window (never
// a negative-capacity slice), like v11 Twig's empty `_first.._last` range.
func TestRenderPagerOverflow(t *testing.T) {
	for _, p := range []int{7, 1000000000} {
		got := render(t, Page{SiteName: "默认站", Page: p, TotalPages: 3, PageBase: "/plot"})

		if strings.Contains(got, "runtime error") || strings.Contains(got, "makeslice") {
			t.Errorf("page=%d total=3 rendered a runtime error:\n%s", p, got)
		}
		// The empty window must not emit out-of-range window numbers (page 4 and
		// 5 never exist for total=3).
		for _, n := range []int{4, 5} {
			if strings.Contains(got, `href="/plot?page=`+strconv.Itoa(n)+`"`) {
				t.Errorf("page=%d total=3 emitted out-of-range page %d link:\n%s", p, n, got)
			}
		}
		// The leading "1 …" group still renders (v11 `_cur > 3 and _first > 1`).
		if !strings.Contains(got, `<li class="hidden_xs"><a href="/plot?page=1">1</a></li>`) {
			t.Errorf("page=%d total=3 leading page-1 link missing:\n%s", p, got)
		}
	}

	// The model helper must return an empty window, not a negative-capacity slice.
	if got := (Page{Page: 7, TotalPages: 3}).PageNumbers(); got != nil {
		t.Errorf("PageNumbers() = %v, want nil for empty window", got)
	}
	if got := (Page{Page: 1000000000, TotalPages: 3}).PageNumbers(); got != nil {
		t.Errorf("PageNumbers() = %v, want nil for huge over-total page", got)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors (the
// 错误态 contract: the SSR handler maps a non-nil error to the controlled 502
// error page; this slice must not swallow it).
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "默认站", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestCardHrefFallback locks the v11 fixed /plot/{id} fallback link.
func TestCardHrefFallback(t *testing.T) {
	if got := (Item{ID: 42}).CardHref(); got != "/plot/42" {
		t.Errorf("CardHref() = %q, want /plot/42", got)
	}
	if got := (Item{ID: 42, Href: "/plot/42.html"}).CardHref(); got != "/plot/42.html" {
		t.Errorf("CardHref() = %q, want resolved href", got)
	}
	if got := (Item{ID: 0, Href: ""}).CardHref(); got != "/plot/0" {
		t.Errorf("CardHref() = %q, want /plot/0", got)
	}
}

// TestDefaultFallbacks locks the v11 SEO/文案 defaults used when the model
// leaves the optional fields empty.
func TestDefaultFallbacks(t *testing.T) {
	p := Page{}
	if p.KeywordsOr() != DefaultKeywords {
		t.Errorf("KeywordsOr() = %q", p.KeywordsOr())
	}
	if p.DescriptionOr() != DefaultDescription {
		t.Errorf("DescriptionOr() = %q", p.DescriptionOr())
	}
	if p.HeadingOr() != DefaultHeading {
		t.Errorf("HeadingOr() = %q", p.HeadingOr())
	}
	if p.EmptyOr() != DefaultEmptyText {
		t.Errorf("EmptyOr() = %q", p.EmptyOr())
	}
	if p.KeywordsOr() != "剧情连载,剧情更新,剧情前瞻,剧情完结" {
		t.Errorf("unexpected default keywords %q", p.KeywordsOr())
	}

	over := Page{Keywords: "k", Description: "d", Heading: "h", EmptyText: "e"}
	if over.KeywordsOr() != "k" || over.DescriptionOr() != "d" || over.HeadingOr() != "h" || over.EmptyOr() != "e" {
		t.Errorf("overrides not honored")
	}
}

// TestPagerURLDefaults locks the no-JS pager URL composition and window math:
// a missing PageBase defaults to /plot and every page URL is base + "?page=N".
func TestPagerURLDefaults(t *testing.T) {
	p := Page{Page: 3, TotalPages: 10}
	if p.CurrentPage() != 3 {
		t.Errorf("CurrentPage = %d, want 3", p.CurrentPage())
	}
	if p.Total() != 10 {
		t.Errorf("Total = %d, want 10", p.Total())
	}
	if p.PrevURL() != "/plot?page=2" {
		t.Errorf("PrevURL = %q, want /plot?page=2", p.PrevURL())
	}
	if p.NextURL() != "/plot?page=4" {
		t.Errorf("NextURL = %q, want /plot?page=4", p.NextURL())
	}
	if p.FirstURL() != "/plot?page=1" {
		t.Errorf("FirstURL = %q, want /plot?page=1", p.FirstURL())
	}
	if p.LastURL() != "/plot?page=10" {
		t.Errorf("LastURL = %q, want /plot?page=10", p.LastURL())
	}

	// Page below 1 clamps to 1; a zero TotalPages disables the pager.
	clamped := Page{Page: 0, TotalPages: 0}
	if clamped.CurrentPage() != 1 || clamped.Total() != 0 || clamped.HasPager() {
		t.Errorf("zero-value page must clamp to page 1 with no pager")
	}
	if got := clamped.PageNumbers(); got != nil {
		t.Errorf("PageNumbers() = %v, want nil when no pager", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the default theme 分集剧情频道列表页.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "剧情首页 - 默认站",
		Keywords:    "剧情连载,剧情更新",
		Description: "提供最新的剧情信息",
		Canonical:   "https://example.test/plot",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Heading:     "分集剧情",
		PageBase:    "/plot",
		SearchValue: "合成",
		EmptyText:   "暂无内容~~",
		Page:        2,
		TotalPages:  5,
		Items:       []Item{{ID: 1, Name: "第一集", Pic: "/pic/1.jpg", Href: "/plot/1"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"剧情首页 - 默认站","keywords":"剧情连载,剧情更新","description":"提供最新的剧情信息","canonical":"https://example.test/plot","robots":"index,follow","lang":"zh-Hans","heading":"分集剧情","page_base":"/plot","search_value":"合成","empty_text":"暂无内容~~","page":2,"total_pages":5,"items":[{"id":1,"name":"第一集","pic":"/pic/1.jpg","href":"/plot/1"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageZeroJSONContract locks the minimal wire shape: an empty page omits
// every optional field (all are omitempty, Items included) and still round-trips.
func TestPageZeroJSONContract(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{}`
	if string(b) != want {
		t.Errorf("zero marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestRenderAlternates locks the hreflang alternates (v11 page.alternates)
// rendered as escaped <link rel="alternate"> entries on the index page, absent
// when none are supplied.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/plot"},
			{Lang: "en", Href: "https://example.test/en/plot"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/plot">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/plot">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
