package mappage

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

// TestRenderMapNoJSFirstScreen locks the default theme map page first screen:
// a standalone document whose title, canonical and hreflang alternates are
// server-rendered and escaped, with no <script>.
func TestRenderMapNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Title:     `网站地图 - 默认<站> & "测试"`,
		Canonical: "https://example.test/map",
		Lang:      "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/map"},
			{Lang: "en", Href: "https://example.test/en/map"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "网站地图 - 默认&lt;站&gt; &amp; &#34;测试&#34;"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/map"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/map">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/map">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "默认<站>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderMapSeoMetadata asserts the SEO metadata block: description,
// keywords and robots render only when set, are contextually escaped, and are
// omitted entirely when empty (the v11 map page carries no description).
func TestRenderMapSeoMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       "网站地图 - 默认站",
		Description: `全部影片的<b>地图</b> & "导航"`,
		Keywords:    "电影, 剧集",
		Canonical:   "https://example.test/map",
		Robots:      "index,follow",
	})

	if !strings.Contains(got, `<meta name="description" content="全部影片的&lt;b&gt;地图&lt;/b&gt; &amp; &#34;导航&#34;">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影, 剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if strings.Contains(got, "全部影片的<b>地图</b>") {
		t.Errorf("raw markup in description was not escaped:\n%s", got)
	}

	// Empty metadata must omit the tags (v11 map page has no description).
	bare := render(t, Page{SiteName: "默认站", Title: "网站地图 - 默认站"})
	if strings.Contains(bare, `<meta name="description"`) ||
		strings.Contains(bare, `<meta name="keywords"`) ||
		strings.Contains(bare, `<meta name="robots"`) {
		t.Errorf("empty SEO metadata must not render tags:\n%s", bare)
	}
}

// TestRenderMapErrorState asserts the error state: a non-empty Error renders a
// no-JS, escaped alert block in place of the listing and pager, while the
// document shell (title/canonical) still renders. The multi-page sub-case
// locks the P1 fix: an error must suppress the pager even when pagination
// says there are several pages.
func TestRenderMapErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Title:      "网站地图 - 默认站",
		Canonical:  "https://example.test/map",
		Error:      `内容加载失败，请稍后重试 <script>alert(1)</script>`,
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 300, TotalPages: 3},
	})

	if !strings.Contains(got, `class="map-error-state" role="alert"`) {
		t.Errorf("error-state container missing:\n%s", got)
	}
	if !strings.Contains(got, "内容加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("error message markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") || strings.Contains(got, "mac_total") {
		t.Errorf("error state must replace the listing and heading:\n%s", got)
	}
	// P1 regression guard: even with TotalPages>1 the pager must be absent.
	if strings.Contains(got, `class="mac-catalog-show__pager"`) ||
		strings.Contains(got, `class="page"`) ||
		strings.Contains(got, `/map?page=`) {
		t.Errorf("error state must suppress the pager even for a multi-page listing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error state first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>网站地图 - 默认站</title>`) {
		t.Errorf("document shell title missing in error state:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/map"`) {
		t.Errorf("document shell canonical missing in error state:\n%s", got)
	}

	// Empty Error must render the normal listing (no alert block).
	ok := render(t, Page{
		SiteName:   "默认站",
		Title:      "网站地图 - 默认站",
		Items:      []Item{{ID: 1, Name: "第一集", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
	})
	if strings.Contains(ok, "map-error-state") {
		t.Errorf("empty Error must not render an error state:\n%s", ok)
	}
	if !strings.Contains(ok, "第一集") {
		t.Errorf("normal listing missing when Error is empty:\n%s", ok)
	}
}

// TestRenderMapHeading asserts the "最近更新 / 最近 N 个更新" heading renders
// the total count server-side (v11 map/index.twig pannel_head).
func TestRenderMapHeading(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Title:      "网站地图 - 默认站",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 250, TotalPages: 3},
	})

	if !strings.Contains(got, "最近更新") {
		t.Errorf("heading title missing:\n%s", got)
	}
	if !strings.Contains(got, `<em class="mac_total">250</em>`) {
		t.Errorf("total count missing from heading:\n%s", got)
	}
	if !strings.Contains(got, "个更新") {
		t.Errorf("total unit missing from heading:\n%s", got)
	}
	if !strings.Contains(got, `class="pannel_head clearfix"`) {
		t.Errorf("pannel_head class missing:\n%s", got)
	}
}

// TestRenderMapVodGridEscaped asserts the vod grid renders server-side,
// escaped, with real links and no JavaScript (v11 vod_box variant "show").
func TestRenderMapVodGridEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Title:      "网站地图 - 默认站",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 2, TotalPages: 1},
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", URL: "/play/1-1.html", Remarks: "完结", Sub: "第 1 集 & 续", Thumb: "/pic/1.jpg"},
			{ID: 2, Name: "第二集 & 续集", URL: "/vod/2.html"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1-1.html"`) || !strings.Contains(got, `href="/vod/2.html"`) {
		t.Errorf("first-screen item links missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-poster--v"`) {
		t.Errorf("vod grid class missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="第一集 &lt;b&gt;危险&lt;/b&gt;" loading="lazy">`) {
		t.Errorf("server-rendered poster thumb missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">完结</span>`) {
		t.Errorf("poster remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "第 1 集 &amp; 续") {
		t.Errorf("escaped subtitle missing:\n%s", got)
	}
}

// TestRenderMapPreservesServiceOrder asserts the template renders items in the
// order it receives (the service has already sorted them updated_at desc).
func TestRenderMapPreservesServiceOrder(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 9, Name: "最新更新的影片", URL: "/vod/9.html"},
			{ID: 2, Name: "较早更新的影片", URL: "/vod/2.html"},
		},
	})

	first := strings.Index(got, "最新更新的影片")
	second := strings.Index(got, "较早更新的影片")
	if first == -1 || second == -1 {
		t.Fatalf("item names missing from output:\n%s", got)
	}
	if first > second {
		t.Errorf("template did not preserve service order (first item should render first):\n%s", got)
	}
}

// TestRenderMapEmptyState asserts the server-rendered empty list: heading shows
// zero, no item rows render, no pager renders, and no JavaScript is required.
func TestRenderMapEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Title:      "网站地图 - 默认站",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 0},
		Items:      []Item{},
	})

	if !strings.Contains(got, `<em class="mac_total">0</em>`) {
		t.Errorf("empty heading total missing:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") || strings.Contains(got, `class="page"`) {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-poster--v"`) {
		t.Errorf("empty vod grid container must still render (v11 keeps the ul):\n%s", got)
	}
}

// TestRenderMapPager locks the v11 type_paging window: 首页/上一页/页码/下一页/
// 尾页 links with disabled marks and the surrounding ellipsis gaps, all based
// on channel_base "/map".
func TestRenderMapPager(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       "网站地图 - 默认站",
		ChannelBase: "/map",
		Pagination:  Pagination{Page: 3, PerPage: PerPage, Total: 1000, TotalPages: 10},
		Items:       []Item{{ID: 1, Name: "第一集", URL: "/play/1-1.html"}},
	})

	if !strings.Contains(got, `class="mac-catalog-show__pager"`) {
		t.Errorf("pager class missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=1">首页</a>`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=2">上一页</a>`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=4">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=10">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	// Page window 1..5 with the current page (3) marked active.
	if !strings.Contains(got, `<li class="active"><a href="/map?page=3">3</a></li>`) {
		t.Errorf("active current page missing:\n%s", got)
	}
	// Trailing gap: "... 10" since cur+2 (5) < total (10).
	if !strings.Contains(got, `<li><span class="btns_disad">...</span></li>`) {
		t.Errorf("trailing ellipsis gap missing:\n%s", got)
	}
	if !strings.Contains(got, "当前 第") || !strings.Contains(got, "共有") {
		t.Errorf("page tips missing:\n%s", got)
	}
	if !strings.Contains(got, "10") || !strings.Contains(got, "3") {
		t.Errorf("page tips numbers missing:\n%s", got)
	}
}

// TestRenderMapPagerDisabledEdges asserts prev is disabled on page 1 and next
// on the final page, matching v11 btns_disad.
func TestRenderMapPagerDisabledEdges(t *testing.T) {
	first := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/map",
		Pagination:  Pagination{Page: 1, PerPage: PerPage, Total: 500, TotalPages: 5},
		Items:       []Item{{ID: 1, Name: "第一集", URL: "/play/1-1.html"}},
	})
	if !strings.Contains(first, `<span class="btns_disad">上一页</span>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", first)
	}
	if strings.Contains(first, `rel="prev"`) {
		t.Errorf("prev link must not be a live link on page 1:\n%s", first)
	}

	last := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/map",
		Pagination:  Pagination{Page: 5, PerPage: PerPage, Total: 500, TotalPages: 5},
		Items:       []Item{{ID: 1, Name: "第一集", URL: "/play/1-1.html"}},
	})
	if !strings.Contains(last, `<span class="btns_disad">下一页</span>`) {
		t.Errorf("next link must be disabled on the last page:\n%s", last)
	}
	if strings.Contains(last, `rel="next"`) {
		t.Errorf("next link must not be a live link on the last page:\n%s", last)
	}
}

// TestRenderMapLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as javascript:).
func TestRenderMapLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/?a=1&b=2",
		Items: []Item{
			{ID: 1, Name: "带参数", URL: "/p/1?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderMapTemplateName locks the lookup name: ParseFS names the template
// by its base name ("index.html"), the name the shared renderer must dispatch
// to once the embed glob includes templates/default/map/*.
func TestRenderMapTemplateName(t *testing.T) {
	if mapTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", mapTmpl.Name(), "index.html")
	}
	if mapTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestMapModelReusesS0504Shape locks the reuse of the server-side map service
// model (S0504): the constants and the Pagination/Item field names and types
// mirror server/service/ssr/map mappage.go.
func TestMapModelReusesS0504Shape(t *testing.T) {
	if PerPage != 120 {
		t.Errorf("PerPage = %d, want 120 (S0504 Map::PER_PAGE)", PerPage)
	}
	if Module != "map" {
		t.Errorf("Module = %q, want %q (S0504 mappage.Module)", Module, "map")
	}
	if ChannelBase != "/map" {
		t.Errorf("ChannelBase = %q, want %q (S0504 mappage.ChannelBase)", ChannelBase, "/map")
	}

	// Pagination mirrors mappage.Pagination{Page, PerPage, Total, TotalPages}
	// with the same JSON keys (page/per_page/total/total_pages).
	p := Pagination{Page: 2, PerPage: 120, Total: 250, TotalPages: 3}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal Pagination: %v", err)
	}
	if string(b) != `{"page":2,"per_page":120,"total":250,"total_pages":3}` {
		t.Errorf("Pagination JSON keys diverge from S0504:\n got: %s", b)
	}

	// Item carries S0504's ID/Name/UpdatedAt identity plus the card fields.
	it := Item{ID: 7, Name: "名称", UpdatedAt: "3天前", URL: "/vod/7.html"}
	if it.ID != 7 || it.Name != "名称" || it.UpdatedAt != "3天前" || it.URL != "/vod/7.html" {
		t.Errorf("Item fields not populated as expected: %+v", it)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for map pages must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "网站地图 - 默认站",
		Description: "全部影片地图",
		Keywords:    "电影, 剧集",
		Canonical:   "https://example.test/map",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "en", Href: "https://example.test/en/map"}},
		Module:      Module,
		ChannelBase: ChannelBase,
		Items: []Item{
			{ID: 1, Name: "第一集", UpdatedAt: "3天前", URL: "/play/1-1.html", Remarks: "完结", Sub: "第 1 集", Thumb: "/pic/1.jpg"},
		},
		Pagination: Pagination{Page: 1, PerPage: 120, Total: 250, TotalPages: 3},
		Error:      "内容加载失败",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
