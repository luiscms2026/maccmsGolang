package kanjumap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju /map page is a standalone HTML
// document whose back bar, h1, total count and list are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       `站点 <地图> "测试" & 详情`,
		Description: "看剧站 全网最新影片 & 剧集",
		Keywords:    "看剧, 影片",
		Robots:      "index,follow",
		Canonical:   "https://example.test/map",
		Items:       []Item{{ID: 1, Name: "第一集"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "站点 &lt;地图&gt; &#34;测试&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<地图>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-map">`) {
		t.Errorf("kanju map page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-map__title">最近更新</h1>`) {
		t.Errorf("map_recent h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-map__total">共 1 部</span>`) {
		t.Errorf("total count missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/map">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="看剧站 全网最新影片 &amp; 剧集">`) {
		t.Errorf("description meta missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="看剧, 影片">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderSEOMetaEscapingAndOmission asserts the description/keywords meta
// tags (v11 widget/seo_meta.twig fallback to site_config) are escaped and that
// empty values omit the tags entirely, matching the Twig non-empty guard.
func TestRenderSEOMetaEscapingAndOmission(t *testing.T) {
	got := render(t, Page{
		Description: `看剧站 <meta http-equiv="refresh" content="0"> & "简介"`,
		Keywords:    `影片, <script>alert(1)</script>`,
	})

	if strings.Contains(got, `<meta http-equiv="refresh"`) {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="看剧站 &lt;meta http-equiv=&#34;refresh&#34; content=&#34;0&#34;&gt; &amp; &#34;简介&#34;">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if strings.Contains(got, `<script>alert(1)</script>`) {
		t.Errorf("keywords markup was not escaped:\n%s", got)
	}

	// Empty Description/Keywords must omit the tags (v11 `!= ''` guard).
	plain := render(t, Page{Title: "站点地图"})
	if strings.Contains(plain, `<meta name="description"`) {
		t.Errorf("empty Description must omit the description meta:\n%s", plain)
	}
	if strings.Contains(plain, `<meta name="keywords"`) {
		t.Errorf("empty Keywords must omit the keywords meta:\n%s", plain)
	}
}

// TestRenderEscapesContent asserts row fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", TypeName: "电影 & 更多"},
			{ID: 2, Name: "第二集", Link: "javascript:alert(1)"},
			{ID: 3, Name: "第三集", TimeLabel: `<script>alert("x")</script>`},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "电影 &amp; 更多") {
		t.Errorf("ampersand in type name not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("time label markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;") {
		t.Errorf("escaped time label missing:\n%s", got)
	}
}

// TestRenderLinks asserts the back link, row play links and pager links render
// server-side with correct targets and query escaping.
func TestRenderLinks(t *testing.T) {
	got := render(t, Page{
		Items: []Item{
			{ID: 123, Name: "带参数"},
			{ID: 0, Name: "无ID"},
			{ID: 9, Name: "自定义", Link: "/detail/9"},
		},
		Pagination: Pagination{Page: 2, PerPage: 120, Total: 300, TotalPages: 3},
	})

	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/123/1/1.html"`) {
		t.Errorf("row default play link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("row empty-id fallback link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/detail/9"`) {
		t.Errorf("row explicit link missing:\n%s", got)
	}
	// Pager: page 2/3 → prev → page 1, next → page 3, both enabled.
	if !strings.Contains(got, `href="/map?page=1"`) {
		t.Errorf("pager prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=3"`) {
		t.Errorf("pager next link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if strings.Contains(got, "is-disabled") {
		t.Errorf("page 2/3 must not render a disabled pager button:\n%s", got)
	}
}

// TestRenderIndexNumbering asserts the ordered-list index is
// loop.index + (page-1)*per_page: page 2 at per_page 120 starts at 121.
func TestRenderIndexNumbering(t *testing.T) {
	items := make([]Item, 3)
	for i := range items {
		items[i] = Item{ID: uint32(i + 1), Name: "第" + string(rune('A'+i)) + "部"}
	}

	page1 := render(t, Page{Items: items, Pagination: Pagination{Page: 1, PerPage: 120, Total: 300, TotalPages: 3}})
	page2 := render(t, Page{Items: items, Pagination: Pagination{Page: 2, PerPage: 120, Total: 300, TotalPages: 3}})

	if !strings.Contains(page1, `>1</span>`) || !strings.Contains(page1, `>2</span>`) || !strings.Contains(page1, `>3</span>`) {
		t.Errorf("page 1 index numbering wrong:\n%s", page1)
	}
	if !strings.Contains(page2, `>121</span>`) || !strings.Contains(page2, `>122</span>`) || !strings.Contains(page2, `>123</span>`) {
		t.Errorf("page 2 index numbering wrong (want 121/122/123):\n%s", page2)
	}
}

// TestRenderPreservesGivenOrder asserts items render in the order supplied;
// ordering (updated_at descending, order=time) is the map service model's
// responsibility — this template must not reorder.
func TestRenderPreservesGivenOrder(t *testing.T) {
	newest := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	older := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	got := render(t, Page{Items: []Item{
		{ID: 1, Name: "最新", UpdatedAt: newest},
		{ID: 2, Name: "较旧", UpdatedAt: older},
	}})

	iNewest := strings.Index(got, ">最新<")
	iOlder := strings.Index(got, ">较旧<")
	if iNewest < 0 || iOlder < 0 || iNewest > iOlder {
		t.Errorf("items not rendered in supplied (newest-first) order:\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no list or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{Title: "站点地图"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-map__list") {
		t.Errorf("empty page must not render a list:\n%s", got)
	}
	if strings.Contains(got, "k-pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	got = render(t, Page{EmptyText: "暂无影片"})
	if !strings.Contains(got, `>暂无影片<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts the pager only appears when total_pages > 1 and the
// prev/next disabled states match v11.
func TestRenderPager(t *testing.T) {
	items := []Item{{ID: 1, Name: "第一集"}}

	// Single page: no pager.
	single := render(t, Page{Items: items, Pagination: Pagination{Page: 1, TotalPages: 1}})
	if strings.Contains(single, "k-pager") {
		t.Errorf("single page must not render a pager:\n%s", single)
	}

	// First page: prev disabled, next enabled.
	first := render(t, Page{Items: items, Pagination: Pagination{Page: 1, TotalPages: 3}})
	if !strings.Contains(first, "is-disabled") {
		t.Errorf("first page must render a disabled prev button:\n%s", first)
	}
	if !strings.Contains(first, `href="/map?page=2"`) {
		t.Errorf("first page next link missing:\n%s", first)
	}

	// Last page: next disabled, prev enabled.
	last := render(t, Page{Items: items, Pagination: Pagination{Page: 3, TotalPages: 3}})
	if !strings.Contains(last, "is-disabled") {
		t.Errorf("last page must render a disabled next button:\n%s", last)
	}
	if !strings.Contains(last, `href="/map?page=2"`) {
		t.Errorf("last page prev link missing:\n%s", last)
	}
	if strings.Contains(last, `href="/map?page=4"`) {
		t.Errorf("last page must not render a page-4 next link:\n%s", last)
	}
}

// TestPageJSONWireContract locks the wire shape that must round-trip from
// mappage.Model: the shared cache-gate and template keys keep mappage.Model's
// exact names, and Go field names never leak.
func TestPageJSONWireContract(t *testing.T) {
	p := Page{
		PageType:    PageCategory,
		Tags:        []string{HomeTag},
		Route:       "/map",
		Lang:        "zh-Hans",
		AllowedKeys: []string{AllowedPageKeys},
		Module:      "map",
		ChannelBase: "/map",
		SiteName:    "看剧站",
		Title:       "站点地图",
		Items: []Item{{
			ID: 1, Name: "第一集", UpdatedAt: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
			TypeName: "电影", TimeLabel: "2026-12-17", Link: "/play/1/1/1.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 120, Total: 250, TotalPages: 3},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"page_type":"category"`, `"tags":["home"]`, `"route":"/map"`,
		`"allowed_keys":["page"]`, `"module":"map"`, `"channel_base":"/map"`,
		`"updated_at"`, `"type_name"`, `"time_label"`, `"link"`,
		`"per_page":120`, `"total_pages":3`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{
		`"PageType"`, `"ChannelBase"`, `"AllowedKeys"`, `"SiteName"`,
		`"EmptyText"`, `"BackLabel"`, `"TypeName"`, `"TimeLabel"`,
		`"TotalPages"`, `"PerPage"`, `"UpdatedAt"`,
	} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	// A mappage.Model-shaped payload (cache-gate + template halves only) must
	// unmarshal into Page and preserve the item/pagination data unchanged.
	src := `{"page_type":"category","tags":["home"],"route":"/map","lang":"zh-Hans",` +
		`"allowed_keys":["page"],"module":"map","channel_base":"/map",` +
		`"items":[{"id":7,"name":"第七集","updated_at":"2026-12-17T08:00:00Z"}],` +
		`"pagination":{"page":2,"per_page":120,"total":250,"total_pages":3}}`
	var back Page
	if err := json.Unmarshal([]byte(src), &back); err != nil {
		t.Fatalf("unmarshal mappage-shaped payload: %v", err)
	}
	if back.PageType != PageCategory || len(back.Tags) != 1 || back.Tags[0] != HomeTag {
		t.Errorf("cache-gate metadata not preserved: %+v", back)
	}
	if back.Module != "map" || back.ChannelBase != "/map" {
		t.Errorf("template metadata not preserved: %+v", back)
	}
	if len(back.Items) != 1 || back.Items[0].ID != 7 || back.Items[0].Name != "第七集" {
		t.Errorf("item data not preserved: %+v", back.Items)
	}
	if back.Pagination.Page != 2 || back.Pagination.PerPage != 120 || back.Pagination.TotalPages != 3 {
		t.Errorf("pagination data not preserved: %+v", back.Pagination)
	}
}

// TestPageHelpers locks the page-level fallback helpers and label defaults.
func TestPageHelpers(t *testing.T) {
	if got := (Page{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (Page{}).RecentOr(); got != DefaultRecent {
		t.Errorf("RecentOr empty = %q, want %q", got, DefaultRecent)
	}
	if got := (Page{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := (Page{}).BackLabelOr(); got != DefaultBackLabel {
		t.Errorf("BackLabelOr empty = %q, want %q", got, DefaultBackLabel)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (Page{}).BaseOr(); got != DefaultChannelBase {
		t.Errorf("BaseOr empty = %q, want %q", got, DefaultChannelBase)
	}

	if got := (Page{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle no site = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{SiteName: "看剧站"}).DocumentTitle(); got != DefaultTitle+" - 看剧站" {
		t.Errorf("DocumentTitle with site = %q", got)
	}

	if got := (Page{Items: []Item{{}, {}}}).Total(); got != 2 {
		t.Errorf("Total fallback to len(items) = %d, want 2", got)
	}
	if got := (Page{Items: []Item{{}}, Pagination: Pagination{Total: 250}}).Total(); got != 250 {
		t.Errorf("Total from pagination = %d, want 250", got)
	}

	if got := (Page{Pagination: Pagination{Page: 2}}).PageHref(1); got != "/map?page=1" {
		t.Errorf("PageHref = %q, want /map?page=1", got)
	}
	if got := (Page{Pagination: Pagination{Page: 1, PerPage: 120}}).Index(0); got != 1 {
		t.Errorf("Index page1 first = %d, want 1", got)
	}
	if got := (Page{Pagination: Pagination{Page: 2, PerPage: 120}}).Index(0); got != 121 {
		t.Errorf("Index page2 first = %d, want 121", got)
	}
}

// TestItemHref locks the row link resolution: explicit link → url_play(id,1,1)
// → "#".
func TestItemHref(t *testing.T) {
	if got := (Item{ID: 7}).Href(); got != "/play/7/1/1.html" {
		t.Errorf("Href default = %q, want /play/7/1/1.html", got)
	}
	if got := (Item{ID: 7, Link: "/detail/7"}).Href(); got != "/detail/7" {
		t.Errorf("Href override = %q, want /detail/7", got)
	}
	if got := (Item{}).Href(); got != "#" {
		t.Errorf("Href empty = %q, want #", got)
	}
	if got := DefaultPlayURL(123); got != "/play/123/1/1.html" {
		t.Errorf("DefaultPlayURL = %q, want /play/123/1/1.html", got)
	}
}

// TestPaginationHelpers locks the pager fallback helpers and prev/next states.
func TestPaginationHelpers(t *testing.T) {
	if got := (Pagination{}).PageOr(); got != 1 {
		t.Errorf("PageOr empty = %d, want 1", got)
	}
	if got := (Pagination{Page: 3}).PageOr(); got != 3 {
		t.Errorf("PageOr = %d, want 3", got)
	}
	if got := (Pagination{}).PerPageOr(); got != PerPage {
		t.Errorf("PerPageOr empty = %d, want %d", got, PerPage)
	}
	if got := (Pagination{}).TotalPagesOr(); got != 1 {
		t.Errorf("TotalPagesOr empty = %d, want 1", got)
	}

	if (Pagination{Page: 1, TotalPages: 1}).HasPager() {
		t.Errorf("single page must not HasPager")
	}
	if !(Pagination{Page: 1, TotalPages: 3}).HasPager() {
		t.Errorf("multi page must HasPager")
	}
	if (Pagination{Page: 1, TotalPages: 3}).HasPrev() {
		t.Errorf("page 1 must not HasPrev")
	}
	if !(Pagination{Page: 2, TotalPages: 3}).HasPrev() {
		t.Errorf("page 2 must HasPrev")
	}
	if !(Pagination{Page: 2, TotalPages: 3}).HasNext() {
		t.Errorf("page 2/3 must HasNext")
	}
	if (Pagination{Page: 3, TotalPages: 3}).HasNext() {
		t.Errorf("page 3/3 must not HasNext")
	}
	if got := (Pagination{Page: 2, TotalPages: 3}).PrevPage(); got != 1 {
		t.Errorf("PrevPage = %d, want 1", got)
	}
	if got := (Pagination{Page: 2, TotalPages: 3}).NextPage(); got != 3 {
		t.Errorf("NextPage = %d, want 3", got)
	}
}
