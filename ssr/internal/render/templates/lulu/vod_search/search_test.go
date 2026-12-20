package vodsearch

import (
	"encoding/json"
	"fmt"
	"io"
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

// TestRenderSearchNoJSFirstScreen asserts the search page is a standalone HTML
// document whose title, keyword <h1> and search form are served server-side,
// escaped, with no <script> dependency.
func TestRenderSearchNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       `合成 <电影> "标题" & 详情`,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const esc = "合成 &lt;电影&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+esc+" - 搜索 - 噜噜视频</title>") {
		t.Errorf("escaped computed title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1>「"+esc+"」</h1>") {
		t.Errorf("escaped keyword missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `name="wd"`) || !strings.Contains(got, `value="`+esc+`"`) {
		t.Errorf("escaped keyword missing from search input:\n%s", got)
	}
	if !strings.Contains(got, `data-wd="`+esc+`"`) {
		t.Errorf("escaped keyword missing from data-wd:\n%s", got)
	}
	if !strings.Contains(got, `action="/search"`) {
		t.Errorf("search form action missing:\n%s", got)
	}
}

// TestRenderSearchResultsEscaped asserts result cards are rendered server-side
// with titles, categories, tags, links and ampersands escaped, and unsafe URL
// schemes neutralized.
func TestRenderSearchResultsEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "电影",
		Items: []Item{
			{Name: "第一集 <b>危险</b>", URL: "/vod/1.html", Module: "vod", Category: "动作", Tags: []string{"热血", "冒险"}},
			{Name: "第二集 & 续集", URL: "/vod/2?x=1&y=2", Module: "vod"},
			{Name: "危险协议", URL: "javascript:alert(1)", Module: "vod"},
		},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1.html"`) {
		t.Errorf("item link missing:\n%s", got)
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
	if !strings.Contains(got, `class="vv-video-card__category">动作</span>`) {
		t.Errorf("item category missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card__tag">热血</span>`) {
		t.Errorf("item tag missing:\n%s", got)
	}
}

// TestRenderSearchEmptyResults asserts the server-rendered empty-result state.
func TestRenderSearchEmptyResults(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", WD: "不存在的词"})

	if !strings.Contains(got, "没有找到相关内容") {
		t.Errorf("empty-result title missing:\n%s", got)
	}
	if !strings.Contains(got, "换个关键词试试，或检查输入是否正确。") {
		t.Errorf("empty-result hint missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderSearchLanding asserts the landing (no keyword) state: intro,
// prominent form, the server-side empty search-history placeholder, the
// module hidden input defaulting to "all", and an enabled submit button so the
// no-JS first screen can still perform a search.
func TestRenderSearchLanding(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, "<h1>搜索视频</h1>") {
		t.Errorf("landing intro title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="search-history-title">搜索历史</h2>`) {
		t.Errorf("search history section title missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无搜索记录") {
		t.Errorf("empty search-history placeholder missing:\n%s", got)
	}
	// P1-1: hidden module must default to "all", not "".
	if !strings.Contains(got, `<input type="hidden" name="module" value="all">`) {
		t.Errorf("hidden module input must default to value=all:\n%s", got)
	}
	if strings.Contains(got, `<input type="hidden" name="module" value="">`) {
		t.Errorf("hidden module input must not be empty:\n%s", got)
	}
	// P1-2: submit must stay enabled without JS.
	if strings.Contains(got, `type="submit" disabled`) {
		t.Errorf("submit button must not be disabled on a no-JS first screen:\n%s", got)
	}
	if !strings.Contains(got, `<button class="video-search-form__submit" type="submit"> 搜索 </button>`) {
		t.Errorf("enabled submit button missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("landing first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderSearchResultFormModuleDefault asserts the result-page header form
// also defaults an empty module to "all" (P1-1).
func TestRenderSearchResultFormModuleDefault(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", WD: "电影", Module: ""})
	if !strings.Contains(got, `<input type="hidden" name="module" value="all">`) {
		t.Errorf("header form hidden module must default to value=all:\n%s", got)
	}
	if strings.Contains(got, `<input type="hidden" name="module" value="">`) {
		t.Errorf("header form hidden module must not be empty:\n%s", got)
	}
	// An explicit module is echoed verbatim.
	got = render(t, Page{SiteName: "噜噜视频", WD: "电影", Module: "manga"})
	if !strings.Contains(got, `<input type="hidden" name="module" value="manga">`) {
		t.Errorf("explicit module must be echoed:\n%s", got)
	}
}

// TestRenderSearchLandingModulePlaceholder asserts the landing copy follows the
// requested module (manga/art/other), as search.twig does.
func TestRenderSearchLandingModulePlaceholder(t *testing.T) {
	for _, tc := range []struct {
		module, intro, ph string
	}{
		{"all", "搜索视频", "输入片名、演员或内容关键词"},
		{"manga", "搜索漫画", "输入漫画名、作者或关键词"},
		{"art", "搜索小说", "输入书名、作者或关键词"},
	} {
		got := render(t, Page{SiteName: "噜噜视频", Module: tc.module})
		if !strings.Contains(got, "<h1>"+tc.intro+"</h1>") {
			t.Errorf("module=%s intro title %q missing:\n%s", tc.module, tc.intro, got)
		}
		if !strings.Contains(got, `placeholder="`+tc.ph+`"`) {
			t.Errorf("module=%s placeholder %q missing:\n%s", tc.module, tc.ph, got)
		}
	}
}

// TestRenderSearchRateLimited asserts the rate-limit fallback renders the alert
// and hot-word links, with the retry-after cooldown defaulting to 3.
func TestRenderSearchRateLimited(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		RateLimited: true,
		HotWords:    []string{"hot one", "热词"},
	})

	if !strings.Contains(got, "搜索过于频繁") {
		t.Errorf("rate-limit title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-retry-after="3"`) {
		t.Errorf("retry-after default 3 missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=hot%20one"`) {
		t.Errorf("hot word link missing or not URL-encoded:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/last"`) {
		t.Errorf("browse-library link missing:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("rate-limit first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderSearchRateLimitedRetryAfter asserts an explicit retry-after is
// echoed verbatim.
func TestRenderSearchRateLimitedRetryAfter(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", RateLimited: true, RetryAfter: 9})
	if !strings.Contains(got, `data-retry-after="9"`) {
		t.Errorf("explicit retry-after missing:\n%s", got)
	}
}

// TestRenderSearchHotNavAlwaysPresent asserts the rate-limit fallback always
// emits the 热搜 nav and the inert retry hook (v11 renders both regardless of
// whether hot words exist).
func TestRenderSearchHotNavAlwaysPresent(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", RateLimited: true})
	if !strings.Contains(got, `<nav class="search-page__hot" aria-label="热搜">`) {
		t.Errorf("hot nav must always render on rate-limit fallback:\n%s", got)
	}
	if !strings.Contains(got, `data-k-search-retry`) {
		t.Errorf("retry hook must render on rate-limit fallback:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("rate-limit first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestHotWordsLimitedTo10 asserts the hot-word list is capped at 10, matching
// v11's |slice(0, 10).
func TestHotWordsLimitedTo10(t *testing.T) {
	words := make([]string, 12)
	for i := range words {
		words[i] = fmt.Sprintf("词%d", i)
	}
	if got := (Page{HotWords: words}).HotWordsN(); len(got) != 10 {
		t.Errorf("HotWordsN length = %d, want 10", len(got))
	}
	// And the renderer emits only 10 hot links.
	got := render(t, Page{SiteName: "噜噜视频", RateLimited: true, HotWords: words})
	if n := strings.Count(got, `href="/search?wd=`); n != 10 {
		t.Errorf("rendered hot links = %d, want 10:\n%s", n, got)
	}
}

// TestRenderSearchTabs asserts the module tabs render with counts, active state
// and ampersand-escaped hrefs.
func TestRenderSearchTabs(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "a b",
		Module:   "all",
		Items: []Item{
			{Name: "v", Module: "vod"},
			{Name: "a1", Module: "art"},
			{Name: "a2", Module: "art"},
			{Name: "m", Module: "manga"},
		},
	})

	if !strings.Contains(got, `<a class="lulu-search__tab is-active" href="/search?wd=a%20b" aria-current="page"><span>全部</span></a>`) {
		t.Errorf("active 全部 tab missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-search__tab" href="/search?module=vod&amp;wd=a%20b"><span>视频</span><em class="lulu-search__tab-num">1</em></a>`) {
		t.Errorf("视频 tab with count 1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-search__tab" href="/search?module=art&amp;wd=a%20b"><span>小说</span><em class="lulu-search__tab-num">2</em></a>`) {
		t.Errorf("小说 tab with count 2 missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-search__tab" href="/search?module=manga&amp;wd=a%20b"><span>漫画</span><em class="lulu-search__tab-num">1</em></a>`) {
		t.Errorf("漫画 tab with count 1 missing:\n%s", got)
	}
}

// TestRenderSearchMixedGroups asserts mixed ("all") results are grouped by
// module with section headers, count, badge and a "只看X →" link, while the
// card carries the module badge.
func TestRenderSearchMixedGroups(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "x",
		Module:   "all",
		Items: []Item{
			{Name: "影片甲", URL: "/vod/1.html", Module: "vod"},
			{Name: "漫画甲", URL: "/manga/1.html", Module: "manga"},
		},
	})

	if !strings.Contains(got, `<h2>视频</h2>`) {
		t.Errorf("视频 group header missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2>漫画</h2>`) {
		t.Errorf("漫画 group header missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-search__group-more" href="/search?module=vod&amp;wd=x">只看视频 →</a>`) {
		t.Errorf("只看视频 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-search__mod" data-mod="vod">影片</span>`) {
		t.Errorf("vod module badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-search__mod" data-mod="manga">漫画</span>`) {
		t.Errorf("manga module badge missing:\n%s", got)
	}
}

// TestRenderSearchSingleModuleFlat asserts a non-"all" module renders a flat
// list without group headers or module badges, and the flat list carries the
// module section in its aria-label.
func TestRenderSearchSingleModuleFlat(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "x",
		Module:   "vod",
		Items:    []Item{{Name: "影片甲", URL: "/vod/1.html", Module: "vod"}},
	})

	if strings.Contains(got, "lulu-search__group") {
		t.Errorf("single-module results must not render group headers:\n%s", got)
	}
	if strings.Contains(got, "lulu-search__mod") {
		t.Errorf("single-module results must not render module badges:\n%s", got)
	}
	if !strings.Contains(got, `<a class="vv-video-card vv-video-card--landscape" href="/vod/1.html"`) {
		t.Errorf("flat vod card missing:\n%s", got)
	}
	if !strings.Contains(got, `role="list" aria-label="视频搜索结果列表"`) {
		t.Errorf("flat list aria-label must carry the module section:\n%s", got)
	}
}

// TestRenderSearchPager asserts prev/next render server-side with rel hints,
// page numbers, the pager data hooks and ampersand escaping; absent on a
// single page.
func TestRenderSearchPager(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		WD:         "a b",
		Module:     "vod",
		Page:       2,
		TotalPages: 3,
		Total:      25,
		Items:      []Item{{Name: "x", Module: "vod"}},
	})

	if !strings.Contains(got, `href="/search?wd=a%20b&amp;module=vod&amp;page=1" rel="prev"`) {
		t.Errorf("prev link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=a%20b&amp;module=vod&amp;page=3" rel="next"`) {
		t.Errorf("next link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `第 2 / 3 页 · 共 25 条`) {
		t.Errorf("result count summary missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("current page number not highlighted:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-pager data-page="2" data-total="3"`) {
		t.Errorf("pager data hooks missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="`) {
		t.Errorf("pager data-page-url hook missing:\n%s", got)
	}

	single := render(t, Page{SiteName: "噜噜视频", WD: "x", Items: []Item{{Name: "x"}}})
	if strings.Contains(single, "lulu-browse__pager") {
		t.Errorf("pager should be absent on a single-page result:\n%s", single)
	}
}

// TestRenderSearchPagerWindow asserts the v11 mac_paging window with
// first/ellipsis/last branches for a middle page.
func TestRenderSearchPagerWindow(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		WD:         "a b",
		Module:     "vod",
		Page:       5,
		TotalPages: 10,
		Items:      []Item{{Name: "x", Module: "vod"}},
	})

	if n := strings.Count(got, "lulu-browse__pager-ellipsis"); n != 2 {
		t.Errorf("page=5/total=10 must render 2 ellipses, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `href="/search?wd=a%20b&amp;module=vod&amp;page=1">1</a>`) {
		t.Errorf("leading first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=a%20b&amp;module=vod&amp;page=10">10</a>`) {
		t.Errorf("trailing last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-current="page">5</span>`) {
		t.Errorf("current page 5 not highlighted:\n%s", got)
	}
}

// TestRenderSearchPagerTail asserts the trailing window (current=last page)
// renders the v11 six-number window 5..10 with a single leading ellipsis.
func TestRenderSearchPagerTail(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		WD:         "x",
		Module:     "vod",
		Page:       10,
		TotalPages: 10,
		Items:      []Item{{Name: "x", Module: "vod"}},
	})

	if n := strings.Count(got, "lulu-browse__pager-ellipsis"); n != 1 {
		t.Errorf("page=10/total=10 must render 1 ellipsis, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `aria-current="page">10</span>`) {
		t.Errorf("current page 10 not highlighted:\n%s", got)
	}
	if !strings.Contains(got, `>5</a>`) {
		t.Errorf("trailing window must include page 5:\n%s", got)
	}
}

// TestRenderSearchPagerClamp asserts an out-of-range page is clamped to the
// last page in the pager (browse_pager.twig) while the count header keeps the
// raw page (search.twig).
func TestRenderSearchPagerClamp(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		WD:         "x",
		Module:     "vod",
		Page:       15,
		TotalPages: 10,
		Items:      []Item{{Name: "x", Module: "vod"}},
	})

	if !strings.Contains(got, `data-page="10"`) {
		t.Errorf("page 15 must clamp to data-page=10:\n%s", got)
	}
	if !strings.Contains(got, `aria-current="page">10</span>`) {
		t.Errorf("current page must clamp to 10:\n%s", got)
	}
	if strings.Contains(got, `rel="next"`) {
		t.Errorf("last page must not render a next link:\n%s", got)
	}
}

// TestRenderSearchHeaderRawPage asserts the result-count header shows the raw
// pagination.page (v11 search.twig `_pg.page`), not the pager-clamped value.
func TestRenderSearchHeaderRawPage(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		WD:         "x",
		Module:     "vod",
		Page:       15,
		TotalPages: 10,
		Total:      120,
		Items:      []Item{{Name: "x", Module: "vod"}},
	})

	if !strings.Contains(got, `第 15 / 10 页 · 共 120 条`) {
		t.Errorf("header must show raw page 15, got:\n%s", got)
	}
	if !strings.Contains(got, `data-page="10"`) {
		t.Errorf("pager must still clamp to data-page=10:\n%s", got)
	}
}

// TestHeaderPage locks the low-bound-only clamp of the header page number.
func TestHeaderPage(t *testing.T) {
	if got := (Page{Page: 15, TotalPages: 10}).HeaderPage(); got != 15 {
		t.Errorf("HeaderPage(15/10) = %d, want 15 (raw, no upper clamp)", got)
	}
	if got := (Page{Page: 0, TotalPages: 10}).HeaderPage(); got != 1 {
		t.Errorf("HeaderPage(0/10) = %d, want 1 (low bound clamp)", got)
	}
	if got := (Page{Page: -3, TotalPages: 10}).HeaderPage(); got != 1 {
		t.Errorf("HeaderPage(-3/10) = %d, want 1 (low bound clamp)", got)
	}
}

// TestPagerNums locks the v11 mac_paging window (half=5, limit=1).
func TestPagerNums(t *testing.T) {
	cases := []struct {
		page, total int
		want        []int
	}{
		{1, 1, []int{1}},
		{2, 4, []int{1, 2, 3, 4}},
		{1, 10, []int{1, 2, 3, 4, 5}},
		{2, 10, []int{1, 2, 3, 4, 5}},
		{3, 10, []int{1, 2, 3, 4, 5}},
		{4, 10, []int{2, 3, 4, 5, 6}},
		{5, 10, []int{3, 4, 5, 6, 7}},
		{6, 10, []int{5, 6, 7, 8, 9, 10}},
		{9, 10, []int{5, 6, 7, 8, 9, 10}},
		{10, 10, []int{5, 6, 7, 8, 9, 10}},
		{15, 10, []int{5, 6, 7, 8, 9, 10}}, // clamped high
		{0, 10, []int{1, 2, 3, 4, 5}},      // clamped low
	}
	for _, tc := range cases {
		p := Page{Page: tc.page, TotalPages: tc.total}
		if got := p.PagerNums(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("PagerNums(page=%d,total=%d) = %v, want %v", tc.page, tc.total, got, tc.want)
		}
	}
}

// TestPagerWindowFlags asserts the first/ellipsis/last branch conditions used
// by browse_pager.twig.
func TestPagerWindowFlags(t *testing.T) {
	mid := Page{Page: 5, TotalPages: 10}
	if !mid.PagerShowFirst() || !mid.PagerShowLeftDots() || !mid.PagerShowLast() || !mid.PagerShowRightDots() {
		t.Errorf("page=5/total=10 must show first, left dots, last, right dots")
	}
	tail := Page{Page: 10, TotalPages: 10}
	if !tail.PagerShowFirst() || !tail.PagerShowLeftDots() || tail.PagerShowLast() || tail.PagerShowRightDots() {
		t.Errorf("page=10/total=10 must show first+left dots only, got last=%v rightdots=%v",
			tail.PagerShowLast(), tail.PagerShowRightDots())
	}
}

// TestRenderSearchMetadata asserts the v11 base.twig/seo_meta document metadata
// is emitted: referrer, theme-color, keywords, description, canonical, robots,
// hreflang alternates and the lulu-search stylesheet.
func TestRenderSearchMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Keywords:    "电影,搜索",
		Description: "示例描述",
		Canonical:   "https://example.test/search?wd=test",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search"}},
		WD:          "test",
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,搜索">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="示例描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/search?wd=test">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="https://example.test/zh-Hant/search">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-search.css">`) {
		t.Errorf("lulu-search stylesheet link missing:\n%s", got)
	}
}

// TestCardHrefFallback locks the v11 search.twig card-link resolution: explicit
// URL, then module detail URL by id, then /series/{id} for series types, then
// url_vod, and "#" only when the item has no id.
func TestCardHrefFallback(t *testing.T) {
	p := Page{SeriesTypeIDs: []int{5, 7}}
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"explicit url wins", Item{URL: "/custom/1", ID: 1, Module: "vod"}, "/custom/1"},
		{"vod by id", Item{ID: 1, Module: "vod"}, "/vod/1.html"},
		{"art by id", Item{ID: 2, Module: "art"}, "/art/2.html"},
		{"manga by id", Item{ID: 3, Module: "manga"}, "/manga/3.html"},
		{"topic by id", Item{ID: 4, Module: "topic"}, "/topic/4.html"},
		{"actor by id", Item{ID: 5, Module: "actor"}, "/actor/5.html"},
		{"role by id", Item{ID: 6, Module: "role"}, "/role/6.html"},
		{"website by id", Item{ID: 7, Module: "website"}, "/website/7.html"},
		{"series vod", Item{ID: 8, Module: "vod", TypeID: 5}, "/series/8"},
		{"series vod other id", Item{ID: 9, Module: "vod", TypeID: 7}, "/series/9"},
		{"vod not in series list", Item{ID: 10, Module: "vod", TypeID: 99}, "/vod/10.html"},
		{"series type id zero", Item{ID: 11, Module: "vod", TypeID: 0}, "/vod/11.html"},
		{"no id vod", Item{Module: "vod"}, "#"},
		{"no id art", Item{Module: "art"}, "#"},
		{"no id manga", Item{Module: "manga"}, "#"},
		{"module case-insensitive", Item{ID: 12, Module: "MANGA"}, "/manga/12.html"},
		{"unknown module folds to vod", Item{ID: 13, Module: "novel"}, "/vod/13.html"},
	}
	for _, tc := range cases {
		if got := p.CardHref(tc.it); got != tc.want {
			t.Errorf("%s: CardHref(%+v) = %q, want %q", tc.name, tc.it, got, tc.want)
		}
	}
}

// TestRenderSearchResultLinkFallback asserts v11-shaped items (id/module with
// no url, as SearchService::formatItem produces) still render reachable card
// links instead of href="#".
func TestRenderSearchResultLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "x",
		Items: []Item{
			{Name: "影片", ID: 42, Module: "vod"},
			{Name: "小说", ID: 7, Module: "art"},
			{Name: "漫画", ID: 8, Module: "manga"},
		},
	})

	if strings.Contains(got, `href="#"`) {
		t.Errorf("v11-shaped items must not render href=#:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/42.html"`) {
		t.Errorf("vod fallback link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/7.html"`) {
		t.Errorf("art fallback link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/8.html"`) {
		t.Errorf("manga fallback link missing:\n%s", got)
	}
}

// TestRenderSearchSeriesLinkFallback asserts vod cards whose type is a series
// type link to /series/{id}; other vod cards link to /vod/{id}.html.
func TestRenderSearchSeriesLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		WD:            "x",
		SeriesTypeIDs: []int{5},
		Items: []Item{
			{Name: "剧集", ID: 42, Module: "vod", TypeID: 5},
			{Name: "电影", ID: 43, Module: "vod", TypeID: 1},
		},
	})

	if !strings.Contains(got, `href="/series/42"`) {
		t.Errorf("series-type vod must link to /series/42:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/43.html"`) {
		t.Errorf("non-series vod must link to /vod/43.html:\n%s", got)
	}
}

// TestSearchPageJSONContract locks the wire shape the internal page API must
// produce: exact field names, declaration order and omitted zero values.
func TestSearchPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Brand:         "噜噜",
		Keywords:      "电影",
		Description:   "示例描述",
		Canonical:     "https://example.test/search?wd=test",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		Alternates:    []Alternate{{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search"}},
		WD:            "电影",
		Module:        "all",
		HotWords:      []string{"热词"},
		SeriesTypeIDs: []int{5},
		Page:          1,
		TotalPages:    5,
		Total:         42,
		Items: []Item{
			{ID: 7, TypeID: 5, Name: "第一集", URL: "/vod/1.html", Pic: "/pic/1.jpg", PicThumb: "/pic/t/1.jpg", Module: "vod", Category: "动作", Tags: []string{"热血"}},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","brand":"噜噜","keywords":"电影","description":"示例描述","canonical":"https://example.test/search?wd=test","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hant","href":"https://example.test/zh-Hant/search"}],"wd":"电影","module":"all","hot_words":["热词"],"series_type_ids":[5],"page":1,"total_pages":5,"total":42,"items":[{"id":7,"type_id":5,"name":"第一集","url":"/vod/1.html","pic":"/pic/1.jpg","pic_thumb":"/pic/t/1.jpg","module":"vod","category":"动作","tags":["热血"]}]}`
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

// TestSearchPageJSONZeroOmitted asserts zero values are omitted from the wire
// (keywords/description/canonical/robots/lang/alternates/rate_limited/
// retry_after/series_type_ids/page/total_pages/total/items/module).
func TestSearchPageJSONZeroOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频", WD: "x"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, k := range []string{"keywords", "description", "canonical", "robots", "lang", "alternates", "rate_limited", "retry_after", "series_type_ids", "page", "total_pages", "total", "items", "module"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Errorf("zero field %q must be omitted, got: %s", k, b)
		}
	}
}

// TestItemJSONZeroOmitted asserts an item's id/type_id/pic_thumb zero values
// are omitted from the wire (the v11 row only carries the fields that are set).
func TestItemJSONZeroOmitted(t *testing.T) {
	b, err := json.Marshal(Item{Name: "x", Module: "vod"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, k := range []string{"id", "type_id", "url", "pic", "pic_thumb", "category", "tags"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Errorf("zero field %q must be omitted, got: %s", k, b)
		}
	}
}

// TestSearchPageTemplateName locks the lookup name: ParseFS names the template
// by its base name ("search.html"). The shared render.Render currently embeds
// only templates/*.html (single level), so this package's template is looked
// up via its own render entrypoint until integration wires the nested glob —
// see the package comment (待联调).
func TestSearchPageTemplateName(t *testing.T) {
	if searchTmpl.Name() != "search.html" {
		t.Errorf("template base name = %q, want %q", searchTmpl.Name(), "search.html")
	}
	if searchTmpl.Lookup("search.html") == nil {
		t.Errorf("Lookup(%q) is nil", "search.html")
	}
}

// TestGroupsCanonicalOrderAndDefault asserts grouping preserves the canonical
// module order and folds unknown modules into vod.
func TestGroupsCanonicalOrderAndDefault(t *testing.T) {
	p := Page{
		Items: []Item{
			{Name: "m", Module: "manga"},
			{Name: "v1", Module: "vod"},
			{Name: "unknown", Module: "novel"},
			{Name: "a", Module: "art"},
		},
	}
	groups := p.Groups()
	var keys []string
	for _, g := range groups {
		keys = append(keys, g.Module)
	}
	want := []string{"vod", "art", "manga"} // vod first (v1 + unknown), then art, then manga
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("group order = %v, want %v", keys, want)
	}
	if p.GroupCount("vod") != 2 {
		t.Errorf("GroupCount(vod) = %d, want 2 (unknown folded into vod)", p.GroupCount("vod"))
	}
	if got := (Item{Module: "novel"}).ModuleN(); got != "vod" {
		t.Errorf("unknown module normalized to %q, want vod", got)
	}
}

// TestNormalizeModuleLowercase asserts item modules are lowercased before
// folding (v11 `it.module|default('vod')|lower`), so "MANGA" maps to manga
// instead of the vod default.
func TestNormalizeModuleLowercase(t *testing.T) {
	cases := map[string]string{
		"MANGA":   "manga",
		"Art":     "art",
		"VOD":     "vod",
		"Topic":   "topic",
		"":        "vod",
		"novel":   "vod",
		"WEBSITE": "website",
	}
	for in, want := range cases {
		if got := normalizeModule(in); got != want {
			t.Errorf("normalizeModule(%q) = %q, want %q", in, got, want)
		}
	}
	if got := (Item{Module: "MANGA"}).ModuleN(); got != "manga" {
		t.Errorf("ModuleN(MANGA) = %q, want manga", got)
	}
}

// TestItemSrcPlaceholder asserts items without a resolved cover fall back to
// the module-specific placeholder under the theme asset directory.
func TestItemSrcPlaceholder(t *testing.T) {
	for _, tc := range []struct {
		module, want string
	}{
		{"vod", placeholderPoster},
		{"manga", placeholderManga},
		{"art", placeholderNovel},
		{"topic", placeholderPoster},
		{"", placeholderPoster},
	} {
		if got := (Item{Module: tc.module}).Src(); got != tc.want {
			t.Errorf("Item{Module:%q}.Src() = %q, want %q", tc.module, got, tc.want)
		}
	}
	if got := (Item{Pic: "/pic/1.jpg"}).Src(); got != "/pic/1.jpg" {
		t.Errorf("Item with Pic must use Pic, got %q", got)
	}
}

// TestItemSrcPicThumbAndNoPic asserts pic_thumb fallback and the v11 nopic
// sentinels ([db:, nopic, no_pic) resolve to the module placeholder.
func TestItemSrcPicThumbAndNoPic(t *testing.T) {
	if got := (Item{PicThumb: "/thumb/1.jpg"}).Src(); got != "/thumb/1.jpg" {
		t.Errorf("PicThumb fallback = %q, want /thumb/1.jpg", got)
	}
	if got := (Item{Pic: "/real/1.jpg", PicThumb: "/thumb/1.jpg"}).Src(); got != "/real/1.jpg" {
		t.Errorf("Pic must win over PicThumb, got %q", got)
	}
	if got := (Item{Pic: "nopic.jpg"}).Src(); got != placeholderPoster {
		t.Errorf("nopic.jpg must render poster placeholder, got %q", got)
	}
	if got := (Item{Pic: "nopic", Module: "art"}).Src(); got != placeholderNovel {
		t.Errorf("nopic art must render novel placeholder, got %q", got)
	}
	if got := (Item{Pic: "[db:xxx]", Module: "manga"}).Src(); got != placeholderManga {
		t.Errorf("[db: marker must render manga placeholder, got %q", got)
	}
	if got := (Item{Pic: "no_pic.webp", Module: "vod"}).Src(); got != placeholderPoster {
		t.Errorf("no_pic.webp must render poster placeholder, got %q", got)
	}
}

// TestPlaceholderAssetsUnderThemeAssets asserts the placeholders live under
// /theme/lulu/asset/images/placeholder/ (v11 asset()), not /static/images.
func TestPlaceholderAssetsUnderThemeAssets(t *testing.T) {
	for _, p := range []string{placeholderPoster, placeholderNovel, placeholderManga} {
		if !strings.HasPrefix(p, "/theme/lulu/asset/images/placeholder/") {
			t.Errorf("placeholder %q must be under /theme/lulu/asset/images/placeholder/", p)
		}
	}
	got := render(t, Page{SiteName: "噜噜视频", WD: "x", Items: []Item{{Name: "x", Module: "vod"}}})
	if strings.Contains(got, "/static/images/placeholder") {
		t.Errorf("renderer must not emit /static/images/placeholder:\n%s", got)
	}
	if !strings.Contains(got, placeholderPoster) {
		t.Errorf("renderer must emit the theme-asset poster placeholder:\n%s", got)
	}
}

// TestCleanCategoryAndTags asserts the v11 category/tag filter (trim, drop
// empty/module-word/date-like labels, cap tags at two).
func TestCleanCategoryAndTags(t *testing.T) {
	if got := (Item{Category: "vod"}).CleanCategory(); got != "" {
		t.Errorf("module-word category must be filtered, got %q", got)
	}
	if got := (Item{Category: "VOD"}).CleanCategory(); got != "" {
		t.Errorf("module-word category (case-insensitive) must be filtered, got %q", got)
	}
	if got := (Item{Category: " 2024-01-01 "}).CleanCategory(); got != "" {
		t.Errorf("date-like category must be filtered, got %q", got)
	}
	if got := (Item{Category: " 动作 "}).CleanCategory(); got != "动作" {
		t.Errorf("category trim failed, got %q", got)
	}

	got := (Item{Tags: []string{"vod", "", " 热血 ", "2024-01-01", "冒险", "第三"}}).CleanTags()
	want := []string{"热血", "冒险"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CleanTags = %v, want %v", got, want)
	}
}

// TestRenderSearchCleansCategoryTags asserts the renderer drops filtered
// category/tag labels and never renders more than two tags.
func TestRenderSearchCleansCategoryTags(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       "x",
		Items: []Item{{
			Name:     "影片",
			Module:   "vod",
			Category: "vod",
			Tags:     []string{"vod", "热血", "冒险", "多余"},
		}},
	})

	if strings.Contains(got, `class="vv-video-card__category"`) {
		t.Errorf("filtered category must not render:\n%s", got)
	}
	if strings.Contains(got, `class="vv-video-card__tag">vod</span>`) {
		t.Errorf("filtered tag must not render:\n%s", got)
	}
	if strings.Count(got, `class="vv-video-card__tag">`) != 2 {
		t.Errorf("must render at most two tags:\n%s", got)
	}
}

// TestDocTitle asserts the computed title follows v11: "{wd} - 搜索 - {site}",
// preferring the brand, else "搜索 - {site}".
func TestDocTitle(t *testing.T) {
	if got := (Page{SiteName: "站点", Brand: "品牌", WD: "电影"}).DocTitle(); got != "电影 - 搜索 - 品牌" {
		t.Errorf("DocTitle = %q, want %q", got, "电影 - 搜索 - 品牌")
	}
	if got := (Page{SiteName: "站点"}).DocTitle(); got != "搜索 - 站点" {
		t.Errorf("DocTitle = %q, want %q", got, "搜索 - 站点")
	}
}

// TestModuleValueDefaultAll locks the form default: an empty module resolves to
// "all" exactly as v11's module|default('all').
func TestModuleValueDefaultAll(t *testing.T) {
	if got := (Page{}).ModuleValue(); got != "all" {
		t.Errorf("ModuleValue() = %q, want all", got)
	}
	if got := (Page{Module: "manga"}).ModuleValue(); got != "manga" {
		t.Errorf("ModuleValue(manga) = %q, want manga", got)
	}
}

// failingWriter errors on every Write, mirroring the SSR handler's controlled
// 502 path: a render error must propagate to the caller, not be swallowed.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// TestRenderErrorPropagation locks the error state: when the writer fails,
// Render must surface the error (the SSR handler maps it to a 502 controlled
// error page; the template slice itself does not render an error page, matching
// v11 which has no template-level error state).
func TestRenderErrorPropagation(t *testing.T) {
	if err := Render(failingWriter{}, Page{SiteName: "噜噜视频"}); err == nil {
		t.Fatal("Render must propagate a writer error, got nil")
	}
}
