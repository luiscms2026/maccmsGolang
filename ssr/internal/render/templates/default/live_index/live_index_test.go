package liveindex

import (
	"encoding/json"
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

// fullPage returns a synthetic default live list page exercising every rendered
// block: metadata, category filter, item grid, pager and the single default
// language alternate.
func fullPage() Page {
	return Page{
		SiteName:    "默认站",
		Title:       "直播",
		Description: "直播频道大全",
		Keywords:    "直播,电视直播,央视",
		Canonical:   "https://example.test/live",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/live"}},
		LiveBase:    "/live",
		LiveCategories: []LiveCategory{
			{ID: 1, Name: "央视", En: "cctv", Pic: ""},
			{ID: 2, Name: "卫视", En: "satellite", Pic: ""},
		},
		CateID: 2,
		Items: []LiveItem{
			{ID: 1, CateID: 2, Name: "央视一套", Pic: "/p/cctv1.jpg"},
			{ID: 3, CateID: 2, Name: "央视三套"},
		},
		Pagination: Pagination{Page: 2, PerPage: 48, Total: 100, TotalPages: 3},
		EmptyText:  "暂无直播频道",
	}
}

// TestLiveIndexDocumentShell locks the default theme document shell: a
// standalone HTML document with the default theme language, the mobile
// viewport meta and the v11 liveShowPage body id / live-show-body class.
func TestLiveIndexDocumentShell(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `id="liveShowPage"`) {
		t.Errorf("liveShowPage body id missing:\n%s", got)
	}
	if !strings.Contains(got, `class="live-show-body"`) {
		t.Errorf("live-show-body body class missing:\n%s", got)
	}
	if !strings.Contains(got, `<div id="live_show_page" class="live-show">`) {
		t.Errorf("live-show shell missing:\n%s", got)
	}
}

// TestLiveIndexNoJSFirstScreen asserts the page is a standalone document whose
// title and h1 are server-rendered and escaped, with no <script> dependency at
// all.
func TestLiveIndexNoJSFirstScreen(t *testing.T) {
	const title = `合成 <直播> "标题" & 详情`
	got := render(t, Page{SiteName: "默认站", Title: title})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;直播&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 默认站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h1 data-lang="live/show_title" class="live-show__title">`+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<直播>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestLiveIndexMetadata asserts title, keywords, description, canonical, robots
// and the single-default-language hreflang alternate are rendered.
func TestLiveIndexMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>直播 - 默认站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="直播,电视直播,央视">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="直播频道大全">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/live">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
}

// TestLiveIndexDefaults asserts the page-level defaults (title, lang, base,
// keywords, empty text) are applied when fields are empty, matching the v11
// title_live / seo_live_keywords / live/empty / zh-Hans factory configuration.
func TestLiveIndexDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>直播 - 默认站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="直播,电视直播">`) {
		t.Errorf("default keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 data-lang="live/show_title" class="live-show__title">直播</h1>`) {
		t.Errorf("default h1 title missing:\n%s", got)
	}

	// Site keywords are appended to the factory default (v11 `~ ',' ~ site_config().keywords`).
	got = render(t, Page{SiteName: "默认站", SiteKeywords: "电影,电视剧"})
	if !strings.Contains(got, `<meta name="keywords" content="直播,电视直播,电影,电视剧">`) {
		t.Errorf("keywords with site keywords suffix missing:\n%s", got)
	}
}

// TestLiveIndexKeywordsOverride asserts an explicit Keywords wins over the
// composed default.
func TestLiveIndexKeywordsOverride(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Keywords: "自定义关键词", SiteKeywords: "忽略"})
	if !strings.Contains(got, `<meta name="keywords" content="自定义关键词">`) {
		t.Errorf("explicit keywords override missing:\n%s", got)
	}
	if strings.Contains(got, "直播,电视直播") {
		t.Errorf("default keywords must not appear when Keywords is set:\n%s", got)
	}
}

// TestLiveIndexEscapesContent is the XSS negative case: card fields are escaped
// and unsafe URL schemes are neutralized by html/template's contextual URL
// filtering.
func TestLiveIndexEscapesContent(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 1, Name: "CCTV-1 <b>危险</b>", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "CCTV-2", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "CCTV-1 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://cdn.test/a.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestLiveIndexCategoryFilter asserts the category filter renders each enabled
// category server-side with the current category (cate_id) marked active, and
// is omitted when there are no categories.
func TestLiveIndexCategoryFilter(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="live-show__tabs" role="tablist" aria-label="直播分类">`) {
		t.Errorf("category filter container missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="live-show__tab" role="tab" aria-selected="false" data-cate-id="1" href="/live?cate_id=1">央视</a>`) {
		t.Errorf("category 央视 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="live-show__tab is-active" role="tab" aria-selected="true" data-cate-id="2" href="/live?cate_id=2">卫视</a>`) {
		t.Errorf("active category 卫视 link missing:\n%s", got)
	}
	// Exactly one category carries the active marker.
	if n := strings.Count(got, "is-active"); n != 1 {
		t.Errorf("expected exactly one active category, got %d:\n%s", n, got)
	}

	empty := render(t, Page{Title: "直播", Items: []LiveItem{{ID: 1, Name: "CCTV-1"}}})
	if strings.Contains(empty, "live-show__tabs") {
		t.Errorf("no-category page must not render the filter:\n%s", empty)
	}
}

// TestLiveIndexCategoryLinkEscaping asserts the category query link escapes
// ampersands and honors a lang-prefixed base.
func TestLiveIndexCategoryLinkEscaping(t *testing.T) {
	got := render(t, Page{
		Title:          "直播",
		Canonical:      "/live?cate_id=1&page=2",
		LiveBase:       "/zh-Hans/live",
		LiveCategories: []LiveCategory{{ID: 1, Name: "央视"}},
		CateID:         1,
	})

	if !strings.Contains(got, `<link rel="canonical" href="/live?cate_id=1&amp;page=2">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<a class="live-show__tab is-active" role="tab" aria-selected="true" data-cate-id="1" href="/zh-Hans/live?cate_id=1">央视</a>`) {
		t.Errorf("lang-prefixed category link missing:\n%s", got)
	}
}

// TestLiveIndexCardLinks asserts card links render server-side with the
// url_live fallback and the API-resolved Href override.
func TestLiveIndexCardLinks(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 123, Name: "CCTV-1"},
			{ID: 456, Name: "CCTV-2", Href: "/live/cctv2.html"},
		},
	})

	if !strings.Contains(got, `<a class="live-show__card" href="/live/123.html" title="CCTV-1">`) {
		t.Errorf("card url_live default link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="live-show__card" href="/live/cctv2.html" title="CCTV-2">`) {
		t.Errorf("card resolved Href override missing:\n%s", got)
	}
}

// TestLiveIndexCardPosterFallback asserts a channel without a poster renders
// the first-rune placeholder (v11 `item.name|slice(0, 1)`), and one with a
// poster renders it escaped.
func TestLiveIndexCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 1, Name: "央视一套", Pic: "/p/1.jpg"},
			{ID: 2, Name: "湖南卫视"},
		},
	})

	if !strings.Contains(got, `<img src="/p/1.jpg" alt="央视一套" loading="lazy" decoding="async">`) {
		t.Errorf("poster img missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="live-show__card-placeholder">湖</span>`) {
		t.Errorf("first-rune placeholder missing:\n%s", got)
	}
	// The placeholder must be scoped to the poster-less card only.
	if n := strings.Count(got, "live-show__card-placeholder"); n != 1 {
		t.Errorf("placeholder count = %d, want 1:\n%s", n, got)
	}
}

// TestLiveIndexEmptyState is the missing-data negative case: an itemless page
// renders the server-side placeholder and no grid or pager, still without
// JavaScript.
func TestLiveIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Title: "直播"})

	if !strings.Contains(got, `<div class="live-show__status live-show__empty" role="status">`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if !strings.Contains(got, `>暂无直播频道<`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "live-show__grid") {
		t.Errorf("empty page must not render a grid:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, Page{Title: "直播", EmptyText: "暂无频道"})
	if !strings.Contains(got, `>暂无频道<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestLiveIndexErrorState asserts a non-empty Error renders the controlled
// failure state instead of the grid, empty state or pager, and the message is
// escaped.
func TestLiveIndexErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Title:      "直播",
		Error:      "加载失败 <a>重试</a>",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})

	if !strings.Contains(got, `<div class="live-show__status live-show__error" role="alert">`) {
		t.Errorf("error-state container missing:\n%s", got)
	}
	if !strings.Contains(got, "加载失败 &lt;a&gt;重试&lt;/a&gt;") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<a>重试</a>") {
		t.Errorf("raw error message markup was not escaped:\n%s", got)
	}
	// The error state must suppress the grid, the empty state and the pager,
	// even when items/pagination are present.
	for _, absent := range []string{"live-show__grid", "live-show__empty", "mac-paging"} {
		if strings.Contains(got, absent) {
			t.Errorf("error state must not render %q:\n%s", absent, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestLiveIndexPager asserts first/prev/next/last render server-side for a
// multi-page list with page numbers clamped correctly, the pager is absent on
// a single page, and the boundary buttons carry the v11 btns_disad disabled
// marker exactly when the current page sits at that boundary.
func TestLiveIndexPager(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="mac-paging" data-page-url="/live?cate_id=2&amp;page=__PAGE__" data-page-total="3">`) {
		t.Errorf("pager container with page-url hint missing:\n%s", got)
	}
	// Middle page (2 of 3): no boundary is disabled.
	if !strings.Contains(got, `<li class="hidden_mb"><a href="/live?cate_id=2&amp;page=1">首页</a></li>`) {
		t.Errorf("first link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/live?cate_id=2&amp;page=1">上一页</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/live?cate_id=2&amp;page=3">下一页</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="hidden_mb"><a href="/live?cate_id=2&amp;page=3">尾页</a></li>`) {
		t.Errorf("last link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>第</span> 2 <span>页 / 共</span> 3 <span>页</span>`) {
		t.Errorf("pager tips missing:\n%s", got)
	}

	// First page: 首页 and 上一页 are disabled (v11 page_current == 1).
	first := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})
	if !strings.Contains(first, `<a href="/live?page=1" class="btns_disad">首页</a>`) {
		t.Errorf("first-page 首页 must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `<a href="/live?page=1" class="btns_disad">上一页</a>`) {
		t.Errorf("first-page 上一页 must be disabled:\n%s", first)
	}
	if strings.Contains(first, `class="btns_disad">下一页`) {
		t.Errorf("first-page 下一页 must not be disabled:\n%s", first)
	}

	// Last page: 下一页 and 尾页 are disabled (v11 page_current == total).
	last := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 3, TotalPages: 3},
	})
	if !strings.Contains(last, `<a href="/live?page=3" class="btns_disad">下一页</a>`) {
		t.Errorf("last-page 下一页 must be disabled:\n%s", last)
	}
	if !strings.Contains(last, `<a href="/live?page=3" class="btns_disad">尾页</a>`) {
		t.Errorf("last-page 尾页 must be disabled:\n%s", last)
	}
	if strings.Contains(last, `class="btns_disad">上一页`) {
		t.Errorf("last-page 上一页 must not be disabled:\n%s", last)
	}

	single := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(single, "mac-paging") {
		t.Errorf("single-page list must not render a pager:\n%s", single)
	}
}

// TestLiveIndexPagerPreservesCateID asserts the pager keeps the current cate_id
// filter in its links (v11 page_url `?cate_id={cate}&page={n}`), so paging a
// non-default category never falls back to the first enabled category.
func TestLiveIndexPagerPreservesCateID(t *testing.T) {
	got := render(t, Page{
		Title:      "直播",
		LiveBase:   "/live",
		CateID:     7,
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 2, PerPage: 48, Total: 100, TotalPages: 3},
	})

	if !strings.Contains(got, `href="/live?cate_id=7&amp;page=1">上一页`) {
		t.Errorf("prev link must preserve cate_id:\n%s", got)
	}
	if !strings.Contains(got, `href="/live?cate_id=7&amp;page=3">下一页`) {
		t.Errorf("next link must preserve cate_id:\n%s", got)
	}

	// CateID == 0 (no category) falls back to the bare page query.
	got = render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 2, TotalPages: 3},
	})
	if !strings.Contains(got, `href="/live?page=1">上一页`) {
		t.Errorf("no-category prev link wrong:\n%s", got)
	}
	if strings.Contains(got, "cate_id") {
		t.Errorf("no-category pager must not carry cate_id:\n%s", got)
	}
}

// TestLiveIndexLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestLiveIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		Title:     "链接页",
		Canonical: "https://example.test/live?a=1&b=2",
		Items: []LiveItem{
			{ID: 1, Name: "带参数", Href: "/live/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the default /live page: exact field names and lossless round-trip,
// including the delivered live-category and live list-item shapes.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "直播",
		Description: "直播频道大全",
		Keywords:    "直播,电视直播",
		Canonical:   "/live",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/live"}},
		LiveBase:    "/live",
		LiveCategories: []LiveCategory{
			{ID: 1, Name: "央视", En: "cctv", Pic: "/p/cctv.jpg"},
		},
		CateID: 1,
		Items: []LiveItem{{
			ID: 1, CateID: 1, Name: "CCTV-1", Sub: "综合", En: "cctv1",
			Pic: "/p/1.jpg", Blurb: "综合频道", Hits: 100, HitsDay: 10,
			HitsWeek: 50, HitsMonth: 80, UpdatedAt: "2026-12-17 10:00:00",
			Href: "/live/1.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 48, Total: 100, TotalPages: 3},
		EmptyText:  "暂无直播频道",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"live_base"`,
		`"alternates"`, `"live_categories"`, `"cate_id"`, `"cate_id":1`,
		`"hits_day"`, `"hits_week"`, `"hits_month"`, `"updated_at"`,
		`"total_pages"`, `"empty_text"`, `"href"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"LiveBase"`, `"CateID"`, `"TotalPages"`, `"HitsDay"`, `"UpdatedAt"`, `"EmptyText"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageOmitEmpty locks the omitempty wire behavior for optional scalar
// fields and the optional Href override.
func TestPageOmitEmpty(t *testing.T) {
	p := Page{
		Title: "直播",
		Items: []LiveItem{{ID: 1, Name: "CCTV-1"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, `"site_name"`) || strings.Contains(s, `"live_base"`) ||
		strings.Contains(s, `"description"`) || strings.Contains(s, `"href"`) ||
		strings.Contains(s, `"error"`) || strings.Contains(s, `"site_keywords"`) {
		t.Errorf("omitempty optional fields not honored:\n%s", s)
	}
	if !strings.Contains(s, `"items":[{"id":1,"name":"CCTV-1"}]`) {
		t.Errorf("minimal item shape wrong:\n%s", s)
	}
}

// TestItemCardHelpers locks the card field resolution helpers.
func TestItemCardHelpers(t *testing.T) {
	if got := (LiveItem{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (LiveItem{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (LiveItem{Pic: "/a.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}

	if got := (LiveItem{ID: 7}).CardHref(); got != "/live/7.html" {
		t.Errorf("CardHref default = %q, want /live/7.html", got)
	}
	if got := (LiveItem{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (LiveItem{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// PlaceholderChar returns the first rune (v11 `name|slice(0, 1)`).
	cases := []struct {
		it   LiveItem
		want string
	}{
		{LiveItem{Name: "湖南卫视"}, "湖"},
		{LiveItem{Name: "CCTV-1"}, "C"},
		{LiveItem{Name: "中文台"}, "中"},
		{LiveItem{Name: ""}, ""},
	}
	for i, c := range cases {
		if got := c.it.PlaceholderChar(); got != c.want {
			t.Errorf("case %d PlaceholderChar = %q, want %q", i, got, c.want)
		}
	}
}

// TestCategoryHelpers locks the category href and active-state helpers.
func TestCategoryHelpers(t *testing.T) {
	p := Page{LiveBase: "/zh-Hans/live", CateID: 2}
	if got := p.CategoryHref(LiveCategory{ID: 1}); got != "/zh-Hans/live?cate_id=1" {
		t.Errorf("CategoryHref = %q, want /zh-Hans/live?cate_id=1", got)
	}
	if got := (Page{}).CategoryHref(LiveCategory{ID: 3}); got != "/live?cate_id=3" {
		t.Errorf("CategoryHref default base = %q, want /live?cate_id=3", got)
	}
	if !p.IsActiveCate(LiveCategory{ID: 2}) {
		t.Errorf("IsActiveCate(2) should be true")
	}
	if p.IsActiveCate(LiveCategory{ID: 1}) {
		t.Errorf("IsActiveCate(1) should be false")
	}
}

// TestPageURLHelpers locks the pager link composition, including the cate_id
// filter preservation and the __PAGE__ template.
func TestPageURLHelpers(t *testing.T) {
	p := Page{LiveBase: "/zh-Hans/live", CateID: 7}
	if got := p.PageURL(3); got != "/zh-Hans/live?cate_id=7&page=3" {
		t.Errorf("PageURL with cate = %q, want /zh-Hans/live?cate_id=7&page=3", got)
	}
	if got := (Page{}).PageURL(2); got != "/live?page=2" {
		t.Errorf("PageURL no cate = %q, want /live?page=2", got)
	}
	if got := p.PageURLTemplate(); got != "/zh-Hans/live?cate_id=7&page=__PAGE__" {
		t.Errorf("PageURLTemplate = %q, want /zh-Hans/live?cate_id=7&page=__PAGE__", got)
	}
	if got := (Page{}).PageURLTemplate(); got != "/live?page=__PAGE__" {
		t.Errorf("PageURLTemplate no cate = %q, want /live?page=__PAGE__", got)
	}
}

// TestDefaultLiveURL locks the factory-default url_rule.live address shape.
func TestDefaultLiveURL(t *testing.T) {
	if got := DefaultLiveURL(42); got != "/live/42.html" {
		t.Errorf("DefaultLiveURL = %q, want /live/42.html", got)
	}
}

// TestListSizeConstant locks the v11 Live::LIST_SIZE contract (48).
func TestListSizeConstant(t *testing.T) {
	if ListSize != 48 {
		t.Errorf("ListSize = %d, want 48 (v11 Live::LIST_SIZE)", ListSize)
	}
}

// TestTitleFallback locks the <title> composition: the page title (explicit
// Title or the "直播" fallback, v11 title_live) is always joined with site.name
// (v11 `{{ _title }} - {{ site.name }}`), and the bare title is used when no
// site name is present.
func TestTitleFallback(t *testing.T) {
	t.Run("custom-title-composes-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "电视直播"})
		if !strings.Contains(got, "<title>电视直播 - 站</title>") {
			t.Errorf("custom title with site suffix missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 data-lang="live/show_title" class="live-show__title">电视直播</h1>`) {
			t.Errorf("custom title missing from <h1>:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>直播 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, Page{})
		if !strings.Contains(got, "<title>直播</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderAlternatesSingleLanguage asserts alternates render exactly the
// entries the model carries and, per v11, live is single-language so the list
// holds only the default language.
func TestRenderAlternatesSingleLanguage(t *testing.T) {
	got := render(t, fullPage())
	if n := strings.Count(got, "rel=\"alternate\""); n != 1 {
		t.Errorf("expected exactly 1 alternate link, got %d:\n%s", n, got)
	}

	empty := render(t, Page{Title: "直播", Items: []LiveItem{{ID: 1, Name: "CCTV-1"}}})
	if strings.Contains(empty, "rel=\"alternate\"") {
		t.Errorf("alternate link must be absent when model has none:\n%s", empty)
	}
}

// TestLiveIndexTemplateName locks the lookup name: ParseFS names the template
// by its base name ("live_index.html"), which is the exact value the internal
// page API must return in page.Model.Template once the render embed glob
// includes templates/default/live_index/*.html. A rename here breaks
// render.Render.
func TestLiveIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "live_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "live_index.html")
	}
	if indexTmpl.Lookup("live_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "live_index.html")
	}
}
