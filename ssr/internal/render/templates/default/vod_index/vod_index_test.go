package vodindex

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p IndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// assertNoBlockingScript asserts the only scripts on the page are deferred,
// external progressive-enhancement scripts (Alpine.js). The first-screen
// content must not depend on any inline or render-blocking script.
func assertNoBlockingScript(t *testing.T, got string) {
	t.Helper()
	lower := strings.ToLower(got)
	if !strings.Contains(lower, "<script") {
		t.Errorf("expected the deferred alpine.js progressive-enhancement script:\n%s", got)
		return
	}
	if strings.Count(lower, "<script") != strings.Count(lower, "<script defer src=") {
		t.Errorf("found inline or non-deferred script (blocking first screen):\n%s", got)
	}
	if !strings.Contains(got, `<script defer src="/theme/default/js/alpine.js"></script>`) {
		t.Errorf("alpine.js progressive-enhancement script missing:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen asserts the default theme 影片首页 is a standalone
// HTML document whose SEO title/keywords/description/canonical/robots are all
// served server-side, escaped, with no blocking <script> dependency in the
// first screen.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:    "默认站",
		Title:       `合成 <影片> "标题" & 详情`,
		Keywords:    "电影,剧情",
		Description: "合成描述",
		Canonical:   "https://example.test/vod",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoBlockingScript(t, got)
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧情">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderEscapesContent asserts grid items are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, IndexPage{
		SiteName: "默认站",
		Items: []page.Item{
			{Title: "第一集 <b>危险</b>", URL: "/vod/1.html"},
			{Title: "第二集 & 续集", URL: "/vod/2?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_item vod-show-item"`) {
		t.Errorf("default theme vod grid item class missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the server-rendered empty placeholder appears
// when there are no items, still without blocking JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, IndexPage{SiteName: "默认站"})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-catalog-show__empty"`) {
		t.Errorf("empty-state wrapper missing:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("empty page must not render item rows:\n%s", got)
	}
	assertNoBlockingScript(t, got)
}

// TestRenderErrorState locks the v11 loading/error panels: both are
// server-rendered but hidden on the first screen via x-cloak + x-show, so a
// script-disabled browser still sees only the content and never a stale
// "加载中…" / "加载失败" placeholder.
func TestRenderErrorState(t *testing.T) {
	got := render(t, IndexPage{
		SiteName: "默认站",
		Items:    []page.Item{{Title: "第一集", URL: "/vod/1.html"}},
	})

	if !strings.Contains(got, `<div class="mac-catalog-show__loading mac-hide" x-cloak x-show="loading"><span>加载中…</span></div>`) {
		t.Errorf("loading panel missing or not x-cloak hidden:\n%s", got)
	}
	if !strings.Contains(got, `<div class="mac-catalog-show__error mac-hide" x-cloak x-show="error"><span>加载失败，请稍后重试</span></div>`) {
		t.Errorf("error panel missing or not x-cloak hidden:\n%s", got)
	}
	if !strings.Contains(got, `[x-cloak]{display:none!important}`) {
		t.Errorf("x-cloak hide rule missing, loading/error could flash on a no-JS first screen:\n%s", got)
	}
	assertNoBlockingScript(t, got)
}

// TestRenderAlpineProgressiveEnhancement locks the Alpine.js wiring: the root
// carries the x-data state, the filter toggle flips collapsed via @click and
// :aria-expanded, and the progressive-enhancement script is deferred and
// external so the first screen stays server-rendered.
func TestRenderAlpineProgressiveEnhancement(t *testing.T) {
	got := render(t, IndexPage{
		SiteName: "默认站",
		Page:     1,
		PageBase: "/vod",
	})

	if !strings.Contains(got, `x-data="{ collapsed: true, loading: false, error: false }"`) {
		t.Errorf("root Alpine x-data state missing:\n%s", got)
	}
	if !strings.Contains(got, `:class="{ 'mac-catalog-show--filter-collapsed': collapsed }"`) {
		t.Errorf("collapsed class binding missing:\n%s", got)
	}
	if !strings.Contains(got, `@click="collapsed = !collapsed"`) {
		t.Errorf("filter toggle @click handler missing:\n%s", got)
	}
	if !strings.Contains(got, `:aria-expanded="!collapsed"`) {
		t.Errorf("filter toggle aria-expanded binding missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mac-catalog-show__filter-toggle-label mac-catalog-show__filter-toggle-label--collapse" x-cloak x-show="!collapsed">收起</span>`) {
		t.Errorf("collapse label (x-show=!collapsed) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mac-catalog-show__filter-toggle-label mac-catalog-show__filter-toggle-label--expand" x-show="collapsed">筛选</span>`) {
		t.Errorf("expand label (x-show=collapsed) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-catalog-show__filter-drawer" x-cloak x-show="!collapsed"`) {
		t.Errorf("filter drawer (x-cloak x-show=!collapsed) missing:\n%s", got)
	}
	assertNoBlockingScript(t, got)
}

// TestRenderPager asserts prev/next/first/last render server-side with rel
// hints and correct no-JS hrefs, the current page is marked active, and the
// pager is empty when the page has no pagination data.
func TestRenderPager(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:   "默认站",
		Page:       2,
		TotalPages: 5,
		PageBase:   "/vod",
	})

	if !strings.Contains(got, `rel="prev" href="/vod?page=1"`) {
		t.Errorf("prev link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/vod?page=3"`) {
		t.Errorf("next link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?page=1"`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?page=5"`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="active"><a href="/vod?page=2">2</a></li>`) {
		t.Errorf("current page not marked active:\n%s", got)
	}
	if !strings.Contains(got, "共有</span> 5 <span>页</span>") {
		t.Errorf("page tips total missing:\n%s", got)
	}

	// A single-page list renders no pager navigation at all.
	single := render(t, IndexPage{SiteName: "默认站", Page: 1, TotalPages: 1, PageBase: "/vod"})
	if strings.Contains(single, "mac-catalog-show__pager") {
		// The nav wrapper is always present; only its contents must be empty.
		for _, s := range []string{`rel="prev"`, `rel="next"`, "首页", "尾页", "上一页", "下一页"} {
			if strings.Contains(single, s) {
				t.Errorf("single-page pager must not render %q:\n%s", s, single)
			}
		}
	}
}

// TestRenderPagerWindow locks the v11 type_paging page window (cur±2, clamped)
// and the leading/trailing ellipsis behavior.
func TestRenderPagerWindow(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:   "默认站",
		Page:       5,
		TotalPages: 20,
		PageBase:   "/vod",
	})

	for _, n := range []int{3, 4, 5, 6, 7} {
		if !strings.Contains(got, `href="/vod?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<li><span class="btns_disad">...</span></li>`) {
		t.Errorf("ellipsis marker missing:\n%s", got)
	}
	// The leading/trailing ellipsis appears exactly twice (before and after
	// the 3..7 window).
	if n := strings.Count(got, `class="btns_disad">...</span>`); n != 2 {
		t.Errorf("expected 2 ellipsis markers, got %d:\n%s", n, got)
	}
	// Pages outside the window are not rendered as links.
	if strings.Contains(got, `href="/vod?page=2"`) || strings.Contains(got, `href="/vod?page=8"`) {
		t.Errorf("out-of-window page links must not render:\n%s", got)
	}
}

// TestIndexPageJSONContract locks the wire shape the internal page API must
// produce for the default theme 影片首页: exact field names, declaration order
// and the reused page.Item item shape.
func TestIndexPageJSONContract(t *testing.T) {
	p := IndexPage{
		SiteName:    "默认站",
		Title:       "影片首页",
		Keywords:    "电影,剧情",
		Description: "合成描述",
		Canonical:   "https://example.test/vod",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Page:        2,
		TotalPages:  5,
		PageBase:    "/vod",
		Items:       []page.Item{{Title: "第一集", URL: "/vod/1.html"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"默认站","title":"影片首页","keywords":"电影,剧情","description":"合成描述","canonical":"https://example.test/vod","robots":"index,follow","lang":"zh-Hans","page":2,"total_pages":5,"page_base":"/vod","items":[{"title":"第一集","url":"/vod/1.html"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back IndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPagerURLDefaults locks the no-JS pager URL composition: a missing
// PageBase defaults to /vod and every page URL is PageBase + "?page=N".
func TestPagerURLDefaults(t *testing.T) {
	p := IndexPage{Page: 3, TotalPages: 10}
	if p.CurrentPage() != 3 {
		t.Errorf("CurrentPage = %d, want 3", p.CurrentPage())
	}
	if p.Total() != 10 {
		t.Errorf("Total = %d, want 10", p.Total())
	}
	if p.PrevURL() != "/vod?page=2" {
		t.Errorf("PrevURL = %q, want /vod?page=2", p.PrevURL())
	}
	if p.NextURL() != "/vod?page=4" {
		t.Errorf("NextURL = %q, want /vod?page=4", p.NextURL())
	}
	if p.FirstURL() != "/vod?page=1" {
		t.Errorf("FirstURL = %q, want /vod?page=1", p.FirstURL())
	}
	if p.LastURL() != "/vod?page=10" {
		t.Errorf("LastURL = %q, want /vod?page=10", p.LastURL())
	}

	// Page below 1 clamps to 1; a zero TotalPages disables the pager.
	clamped := IndexPage{Page: 0, TotalPages: 0}
	if clamped.CurrentPage() != 1 || clamped.Total() != 1 || clamped.HasPager() {
		t.Errorf("zero-value page must clamp to single-page no-pager state")
	}
}

// TestRenderIndexAlternates locks the hreflang alternates on the index page.
func TestRenderIndexAlternates(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:   "默认站",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/vod"}, {Lang: "en", Href: "https://example.test/en/vod"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/vod">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/vod">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	bare := render(t, IndexPage{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
