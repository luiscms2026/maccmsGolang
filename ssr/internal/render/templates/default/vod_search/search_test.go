package vodsearch

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p SearchPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderSearchNoJSFirstScreen locks the default theme vod search first
// screen: a standalone document whose title, SEO metadata, keyword summary and
// result list are served server-side, with no <script> dependency at all.
func TestRenderSearchNoJSFirstScreen(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:    "默认站",
		Title:       `搜索：合成 <影片> "标题" & 详情 - 默认站`,
		Keywords:    "合成关键词,默认站,在线观看",
		Description: "关于「合成」的搜索结果。默认站",
		Canonical:   "https://example.test/search?wd=x",
		Robots:      "index,follow",
		Keyword:     "合成",
		Total:       2,
		Sort: SortLinks{
			Time:  "/search?wd=合成&by=time",
			Hits:  "/search?wd=合成&by=hits",
			Score: "/search?wd=合成&by=score",
		},
		Items: []SearchItem{
			{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}, ModuleLabel: "影片", Remarks: "完结", Score: 9.5, UpdatedAt: "3天前", DetailURL: "/vod/1.html"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="合成关键词,默认站,在线观看">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="关于「合成」的搜索结果。默认站">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/search?wd=x"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>合成</em>`) {
		t.Errorf("search keyword missing from summary:\n%s", got)
	}
	if !strings.Contains(got, `<em class="mac_total">2</em> 条结果`) {
		t.Errorf("result total missing from summary:\n%s", got)
	}
}

// TestRenderSearchEscapesTitle asserts the title is escaped in <title>.
func TestRenderSearchEscapesTitle(t *testing.T) {
	const title = `搜索：合成 <影片> "标题" & 详情 - 默认站`
	got := render(t, SearchPage{SiteName: "默认站", Title: title})

	const escaped = "搜索：合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情 - 默认站"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderSearchEscapesContent asserts every result field — name, module
// label, remarks, updated-at — is escaped server-side, links are escaped, and
// unsafe URL schemes are neutralized by html/template.
func TestRenderSearchEscapesContent(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "默认站",
		Keyword:  "合成",
		Total:    4,
		Items: []SearchItem{
			{Item: page.Item{Title: "第一集 <b>危险</b>", URL: "/vod/1?x=1&y=2"}, ModuleLabel: "影片", Remarks: "<i>完结</i>", Score: 8.5, UpdatedAt: "昨天&今天", Thumb: "/img/1.jpg", DetailURL: "/vod/1.html"},
			{Item: page.Item{Title: "第二集 & 续集", URL: "javascript:alert(1)"}, ModuleLabel: "", Remarks: "", Score: 0, UpdatedAt: "", DetailURL: "javascript:alert(2)"},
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
	if strings.Contains(got, "<i>完结</i>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;i&gt;完结&lt;/i&gt;") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
	if !strings.Contains(got, "昨天&amp;今天") {
		t.Errorf("ampersand in updated-at not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// Module label fallback to "资源" when empty.
	if !strings.Contains(got, `资源`) {
		t.Errorf("module label fallback missing:\n%s", got)
	}
}

// TestRenderSearchScoreFallback asserts score renders the numeric value when
// positive and the "暂无" placeholder otherwise (v11 item.score > 0 guard).
func TestRenderSearchScoreFallback(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "默认站",
		Items: []SearchItem{
			{Item: page.Item{Title: "有分"}, Score: 9.5},
			{Item: page.Item{Title: "无分"}, Score: 0},
		},
	})

	if !strings.Contains(got, "评分：9.5") {
		t.Errorf("positive score not rendered:\n%s", got)
	}
	if !strings.Contains(got, "评分：暂无") {
		t.Errorf("zero score placeholder missing:\n%s", got)
	}
}

// TestRenderSearchEmptyState asserts the server-rendered empty placeholder
// appears when there are no results, still without JavaScript, and the summary
// still reports the keyword and zero total.
func TestRenderSearchEmptyState(t *testing.T) {
	got := render(t, SearchPage{SiteName: "默认站", Keyword: "无结果", Total: 0})

	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>无结果</em>`) {
		t.Errorf("keyword summary missing on empty state:\n%s", got)
	}
	if !strings.Contains(got, `<em class="mac_total">0</em> 条结果`) {
		t.Errorf("zero total missing on empty state:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderSearchSortActive asserts the three sort links render server-side
// and the active one (default "time") is marked hl_fl.
func TestRenderSearchSortActive(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "默认站",
		Sort: SortLinks{
			Time:  "/search?wd=x&by=time",
			Hits:  "/search?wd=x&by=hits",
			Score: "/search?wd=x&by=score",
		},
	})

	if !strings.Contains(got, `href="/search?wd=x&amp;by=time"`) {
		t.Errorf("time sort link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hl_fl"><a href="/search?wd=x&amp;by=time">按最新</a></li>`) {
		t.Errorf("default (time) sort must be marked active:\n%s", got)
	}
	if !strings.Contains(got, "按最热") || !strings.Contains(got, "按评分") {
		t.Errorf("hits/score sort links missing:\n%s", got)
	}

	// Explicit by=hits marks the hits link active instead.
	gotHits := render(t, SearchPage{
		SiteName: "默认站",
		By:       "hits",
		Sort: SortLinks{
			Time:  "/search?wd=x&by=time",
			Hits:  "/search?wd=x&by=hits",
			Score: "/search?wd=x&by=score",
		},
	})
	if !strings.Contains(gotHits, `<li class="hl_fl"><a href="/search?wd=x&amp;by=hits">按最热</a></li>`) {
		t.Errorf("hits sort must be marked active when By=hits:\n%s", gotHits)
	}
}

// TestRenderSearchPagination asserts prev/next render server-side with rel
// hints and boundary-disabled classes, and that the pager is absent when there
// is only one page (v11 pagination.total_pages > 1 guard).
func TestRenderSearchPagination(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:   "默认站",
		Page:       2,
		TotalPages: 3,
		Prev:       "/search?wd=x&page=1",
		Next:       "/search?wd=x&page=3",
	})

	if !strings.Contains(got, `<a href="/search?wd=x&amp;page=1" rel="prev" data-page-nav="-1">上一页</a>`) {
		t.Errorf("prev link missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=x&amp;page=3" rel="next" data-page-nav="1">下一页</a>`) {
		t.Errorf("next link missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, "第 2 / 3 页") {
		t.Errorf("page info missing:\n%s", got)
	}

	// Boundary: page 1 disables prev; page == total disables next.
	first := render(t, SearchPage{SiteName: "默认站", Page: 1, TotalPages: 3, Prev: "/search?wd=x&page=1", Next: "/search?wd=x&page=2"})
	if !strings.Contains(first, `rel="prev" data-page-nav="-1" class="btns_disad"`) {
		t.Errorf("prev must be disabled on first page:\n%s", first)
	}
	last := render(t, SearchPage{SiteName: "默认站", Page: 3, TotalPages: 3, Prev: "/search?wd=x&page=2", Next: "/search?wd=x&page=3"})
	if !strings.Contains(last, `rel="next" data-page-nav="1" class="btns_disad"`) {
		t.Errorf("next must be disabled on last page:\n%s", last)
	}

	// Single page: no pager at all.
	single := render(t, SearchPage{SiteName: "默认站", Page: 1, TotalPages: 1})
	if strings.Contains(single, "vodSearchPagination") || strings.Contains(single, "上一页") {
		t.Errorf("pager should be absent with a single page:\n%s", single)
	}
}

// TestRenderSearchAlternates asserts the hreflang alternates from v11
// layout/base.twig render as alternate links, each href escaped, and that an
// empty Alternates slice omits the tags entirely.
func TestRenderSearchAlternates(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search?wd=x&by=time"},
			{Lang: "en", Href: "https://example.test/en/search?wd=x"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="https://example.test/zh-Hant/search?wd=x&amp;by=time">`) {
		t.Errorf("zh-Hant alternate link missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/search?wd=x">`) {
		t.Errorf("en alternate link missing:\n%s", got)
	}

	// No alternates: no alternate tags.
	bare := render(t, SearchPage{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternate tags must be absent when Alternates is empty:\n%s", bare)
	}
}

// TestRenderSearchProgressiveEnhancementHooks asserts the default theme's
// progressive-enhancement hooks are emitted as inert server-side containers and
// data-* attributes (consumed by the theme script later), still without any
// <script> dependency so the first screen stays JavaScript-free.
func TestRenderSearchProgressiveEnhancementHooks(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:   "默认站",
		Keyword:    "合成",
		Total:      1,
		Page:       2,
		TotalPages: 3,
		Prev:       "/search?wd=合成&page=1",
		Next:       "/search?wd=合成&page=3",
	})

	if !strings.Contains(got, `id="vodSearchFallbackPanel" hidden`) {
		t.Errorf("fallback panel container missing:\n%s", got)
	}
	if !strings.Contains(got, `data-vod-latest="6"`) {
		t.Errorf("fallback panel data-vod-latest hook missing:\n%s", got)
	}
	if !strings.Contains(got, `class="ranklist_r clearfix" data-vod-rank="10"`) {
		t.Errorf("rank rail data-vod-rank hook missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="prev" data-page-nav="-1"`) {
		t.Errorf("prev data-page-nav hint missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" data-page-nav="1"`) {
		t.Errorf("next data-page-nav hint missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must stay JavaScript-free:\n%s", got)
	}
}

// TestSearchPageJSONContract locks the wire shape the internal page API must
// produce: field names, the reuse of page.Item's title/url in each result, and
// a marshal→unmarshal round trip.
func TestSearchPageJSONContract(t *testing.T) {
	p := SearchPage{
		SiteName:    "默认站",
		Title:       "搜索：合成 - 默认站",
		Keywords:    "合成,默认站,在线观看",
		Description: "关于「合成」的搜索结果。默认站",
		Canonical:   "https://example.test/search?wd=x",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search?wd=x"}},
		Lang:        "zh-Hans",
		Keyword:     "合成",
		Total:       2,
		Page:        1,
		TotalPages:  3,
		By:          "time",
		Sort:        SortLinks{Time: "/search?wd=合成&by=time", Hits: "/search?wd=合成&by=hits", Score: "/search?wd=合成&by=score"},
		Items: []SearchItem{
			{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}, Module: "vod", ModuleLabel: "影片", Remarks: "完结", Score: 9.5, UpdatedAt: "3天前", Thumb: "/img/1.jpg", DetailURL: "/vod/1.html"},
		},
		Prev: "/search?wd=合成&page=0",
		Next: "/search?wd=合成&page=2",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, want := range []string{
		`"keyword":"合成"`,
		`"total":2`,
		`"total_pages":3`,
		`"robots":"index,follow"`,
		`"alternates":[{"lang":"zh-Hant","href":"https://example.test/zh-Hant/search?wd=x"}]`,
		`"lang":"zh-Hans"`,
		`"by":"time"`,
		`"sort":{"time":`,
		`"title":"第一集"`,
		`"url":"/vod/1.html"`,
		`"module":"vod"`,
		`"module_label":"影片"`,
		`"remarks":"完结"`,
		`"score":9.5`,
		`"updated_at":"3天前"`,
		`"thumb":"/img/1.jpg"`,
		`"detail_url":"/vod/1.html"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("marshaled JSON missing %s:\n%s", want, s)
		}
	}

	var back SearchPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestSearchItemReusesPageItem locks that the result item embeds the shared
// ssr/internal/page.Item model (Title/URL promoted), so the shared item model
// is reused rather than duplicated.
func TestSearchItemReusesPageItem(t *testing.T) {
	it := SearchItem{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}}

	if it.Item.Title != "第一集" || it.Item.URL != "/vod/1.html" {
		t.Errorf("embedded page.Item fields not set: %+v", it.Item)
	}
	// Promoted fields must resolve to the embedded model's values.
	if it.Title != "第一集" || it.URL != "/vod/1.html" {
		t.Errorf("promoted Title/URL do not mirror embedded page.Item: %+v", it)
	}
}

// TestRenderSearchTemplateName locks the embedded template base name used by
// ParseFS, so future render.Render dispatch can look it up by "search.html".
func TestRenderSearchTemplateName(t *testing.T) {
	if searchTmpl.Name() != "search.html" {
		t.Errorf("template base name = %q, want %q", searchTmpl.Name(), "search.html")
	}
}
