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

// TestRenderMapNoJSFirstScreen asserts the map page is a standalone HTML
// document whose title, SEO metadata, back bar, heading and total count are
// served server-side, without any <script> dependency.
func TestRenderMapNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <地图> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "地图,剧集",
		Canonical:   "https://example.test/map",
		Robots:      "index,follow",
		Pagination:  Pagination{Page: 1, PerPage: PerPage, Total: 250, TotalPages: 3},
		Items:       []Item{{ID: 1, Name: "第一集"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;地图&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="地图,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/map"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__bar-title">站点地图</span>`) {
		t.Errorf("back-bar map title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-map__title">最近更新</h1>`) {
		t.Errorf("map heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-map__total">共 250 部</span>`) {
		t.Errorf("total count missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link missing:\n%s", got)
	}
}

// TestRenderMapEscapesContent asserts row names/types/times are escaped and
// unsafe URL schemes are neutralized by html/template's contextual filtering.
// A row with an id derives its href from the id (never from Link), so the
// unsafe-scheme cases use id-less rows to exercise the Link fallback.
func TestRenderMapEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 3, TotalPages: 1},
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", TypeName: "分类 & 标签", TimeLabel: "刚刚"},
			{Name: "第二集 & 续集", Link: "/vod/2?x=1&y=2"},
			{Name: "危险协议", Link: "javascript:alert(1)"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded row markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped row name missing:\n%s", got)
	}
	if !strings.Contains(got, "分类 &amp; 标签") {
		t.Errorf("escaped type name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in row name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in row href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderMapEmptyState asserts an itemless map renders the server-side
// placeholder (k-rail-empty + 暂无内容) and no list, still without JavaScript.
func TestRenderMapEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `class="k-rail-empty"`) {
		t.Errorf("empty-state placeholder container missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-state placeholder text missing:\n%s", got)
	}
	if strings.Contains(got, "k-map__list") {
		t.Errorf("empty page must not render the list:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Empty database still renders a map with 0 total (not an error).
	if !strings.Contains(got, `共 0 部`) {
		t.Errorf("empty map total missing:\n%s", got)
	}
}

// TestRenderMapEmptyTextOverride asserts the custom empty text wins.
func TestRenderMapEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无更新内容"})

	if !strings.Contains(got, "暂无更新内容") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderMapRowLinkDerivation locks the v11 map/index.twig link derivation:
// the id wins first (series type → /series/:id, else url_play(id,1,1)); the
// pre-resolved link (it.link) is only consulted when the row has no id; a row
// with neither id nor link falls back to "#".
func TestRenderMapRowLinkDerivation(t *testing.T) {
	t.Run("series-type-id-wins-over-link", func(t *testing.T) {
		got := render(t, Page{
			SiteName:      "噜噜视频",
			SeriesTypeIDs: []int64{7},
			Pagination:    Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:         []Item{{ID: 99, Name: "甲", TypeID: 7, Link: "/pre/vod-99.html"}},
		})
		if !strings.Contains(got, `href="/series/99"`) {
			t.Errorf("series-type row must link to /series/:id even when Link is set:\n%s", got)
		}
		if strings.Contains(got, `href="/pre/vod-99.html"`) {
			t.Errorf("id derivation must not be replaced by the pre-resolved link:\n%s", got)
		}
	})

	t.Run("non-series-id-wins-over-link", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:      []Item{{ID: 99, Name: "甲", TypeID: 3, Link: "/pre/vod-99.html"}},
		})
		if !strings.Contains(got, `href="/play/99/1/1.html"`) {
			t.Errorf("non-series row must link to url_play(id,1,1) even when Link is set:\n%s", got)
		}
		if strings.Contains(got, `href="/pre/vod-99.html"`) {
			t.Errorf("id derivation must not be replaced by the pre-resolved link:\n%s", got)
		}
	})

	t.Run("series-type", func(t *testing.T) {
		got := render(t, Page{
			SiteName:      "噜噜视频",
			SeriesTypeIDs: []int64{7},
			Pagination:    Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:         []Item{{ID: 5, Name: "连续剧", TypeID: 7}},
		})
		if !strings.Contains(got, `href="/series/5"`) {
			t.Errorf("series-type row must link to /series/:id:\n%s", got)
		}
	})

	t.Run("non-series-type", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:      []Item{{ID: 5, Name: "电影", TypeID: 3}},
		})
		if !strings.Contains(got, `href="/play/5/1/1.html"`) {
			t.Errorf("non-series row must link to url_play(id,1,1):\n%s", got)
		}
	})

	t.Run("link-only-when-no-id", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:      []Item{{Name: "外部", Link: "/vod/ext.html"}},
		})
		if !strings.Contains(got, `href="/vod/ext.html"`) {
			t.Errorf("id-less row must use its pre-resolved link:\n%s", got)
		}
	})

	t.Run("no-id-fallback-hash", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
			Items:      []Item{{Name: "无链接"}},
		})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("row without link or id must fall back to href=#:\n%s", got)
		}
	})
}

// TestRenderMapIndexNumbering asserts the per-row index is the 1-based global
// position: loop.index + (page-1)*per_page. With PerPage=120, page 2 starts
// at 121 (v11 map/index.twig).
func TestRenderMapIndexNumbering(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 2, PerPage: PerPage, Total: 250, TotalPages: 3},
		Items: []Item{
			{ID: 1, Name: "a"},
			{ID: 2, Name: "b"},
		},
	})

	if !strings.Contains(got, `<span class="k-map__idx" aria-hidden="true">121</span>`) {
		t.Errorf("page-2 first index must be 121:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-map__idx" aria-hidden="true">122</span>`) {
		t.Errorf("page-2 second index must be 122:\n%s", got)
	}
}

// TestRenderMapRowTypeAndTime asserts the type name and time label render only
// when present, matching the v11 map/index.twig guards (a row with neither
// type nor time renders those spans not at all).
func TestRenderMapRowTypeAndTime(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 2, TotalPages: 1},
		Items: []Item{
			{ID: 1, Name: "有类型有时间", TypeName: "电影", TimeLabel: "3 天前"},
			{ID: 2, Name: "无类型无时间"},
		},
	})

	if !strings.Contains(got, `<span class="k-map__type">电影</span>`) {
		t.Errorf("type name missing:\n%s", got)
	}
	if !strings.Contains(got, `<time class="k-map__time">3 天前</time>`) {
		t.Errorf("time label missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-map__type"`); n != 1 {
		t.Errorf("type name rendered %d times, want 1 (only when present):\n%s", n, got)
	}
	if n := strings.Count(got, `class="k-map__time"`); n != 1 {
		t.Errorf("time label rendered %d times, want 1 (only when present):\n%s", n, got)
	}
}

// TestRenderMapPager asserts the server-rendered pager (prev/next + the v11
// mac_paging half=5 window with 1/…/total gaps) appears only when
// total_pages > 1, uses hardcoded /map?page=N links, disables prev on the
// first page and next on the last page.
func TestRenderMapPager(t *testing.T) {
	t.Run("single-page-no-pager", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 5, TotalPages: 1},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if strings.Contains(got, "lulu-browse__pager") {
			t.Errorf("single page must not render the pager:\n%s", got)
		}
	})

	t.Run("first-page-window", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 250, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
			t.Errorf("page 1 must render a disabled prev button:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=2"`) {
			t.Errorf("page 1 must render a next link to page 2:\n%s", got)
		}
		// v11 mac_paging cur<=2 → window 1..5; no leading gap, then "… 10".
		if !strings.Contains(got, `href="/map?page=5">5</a>`) {
			t.Errorf("page 1 window must reach page 5:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=10">10</a>`) {
			t.Errorf("page 1 must render the trailing page-10 link:\n%s", got)
		}
		if strings.Contains(got, `href="/map?page=1">1</a>`) {
			t.Errorf("page 1 must not render a leading 1 link (page 1 is current):\n%s", got)
		}
	})

	t.Run("page-4-window-no-leading-ellipsis", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 4, PerPage: PerPage, Total: 250, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		// v11: window 2..6, page_num_min=2 → leading "1" with no "…" between
		// it and the window, then trailing "… 10". So exactly one ellipsis.
		if !strings.Contains(got, `href="/map?page=1">1</a>`) {
			t.Errorf("page 4 must render the leading page-1 link:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=2">2</a>`) {
			t.Errorf("page 4 window must reach page 2:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=10">10</a>`) {
			t.Errorf("page 4 must render the trailing page-10 link:\n%s", got)
		}
		if n := strings.Count(got, `class="lulu-browse__pager-ellipsis"`); n != 1 {
			t.Errorf("page 4 must render exactly one ellipsis (trailing), got %d:\n%s", n, got)
		}
	})

	t.Run("middle-page-window", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 5, PerPage: PerPage, Total: 250, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `href="/map?page=4"`) {
			t.Errorf("prev link to page 4 missing:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=6"`) {
			t.Errorf("next link to page 6 missing:\n%s", got)
		}
		if !strings.Contains(got, `class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
			t.Errorf("current page must be marked is-on with aria-current:\n%s", got)
		}
		// window 3..7, page_num_min=3 → leading "1 …", trailing "… 10".
		if !strings.Contains(got, `href="/map?page=1">1</a>`) || !strings.Contains(got, `href="/map?page=10">10</a>`) {
			t.Errorf("first/last page links with ellipsis gaps missing:\n%s", got)
		}
	})

	t.Run("last-page-next-disabled", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 10, PerPage: PerPage, Total: 250, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
			t.Errorf("last page must render a disabled next button:\n%s", got)
		}
		if !strings.Contains(got, `href="/map?page=9"`) {
			t.Errorf("last page must render a prev link to page 9:\n%s", got)
		}
		// window 5..10, page_num_max=10 → no trailing gap, leading "1 …".
		if !strings.Contains(got, `href="/map?page=1">1</a>`) {
			t.Errorf("last page must render the leading page-1 link:\n%s", got)
		}
		if strings.Contains(got, `href="/map?page=10">10</a>`) {
			t.Errorf("last page must not render a trailing 10 link (page 10 is current):\n%s", got)
		}
	})
}

// TestRenderMapPagerJumpMarkup asserts the v11 browse_pager.twig jump
// input/button render as server-side markup (static, not JS-dependent).
func TestRenderMapPagerJumpMarkup(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 2, PerPage: PerPage, Total: 250, TotalPages: 3},
		Items:      []Item{{ID: 1, Name: "a"}},
	})

	if !strings.Contains(got, `class="lulu-browse__pager-jump"`) {
		t.Errorf("pager jump block missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-input"`) {
		t.Errorf("pager jump input missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-pager-jump`) {
		t.Errorf("pager jump button missing:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-pg-2-3"`) {
		t.Errorf("pager jump input id must be lulu-pg-{page}-{total}:\n%s", got)
	}
	if !strings.Contains(got, `max="3"`) || !strings.Contains(got, `value="2"`) {
		t.Errorf("pager jump input must carry max=total and value=page:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/map?page=PAGELINK"`) {
		t.Errorf("pager nav must carry the v11 data-page-url:\n%s", got)
	}
}

// TestRenderMapPagerHardcodedBase asserts the pager links are v11-hardcoded to
// /map?page=N even for a lang-prefixed route (map/index.twig page_url
// '/map?page=PAGELINK').
func TestRenderMapPagerHardcodedBase(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Lang:        "en",
		ChannelBase: "/en/map",
		Pagination:  Pagination{Page: 1, PerPage: PerPage, Total: 250, TotalPages: 3},
		Items:       []Item{{ID: 1, Name: "a"}},
	})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("lang-prefixed document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/map?page=2"`) {
		t.Errorf("pager link must stay v11-hardcoded /map?page=N:\n%s", got)
	}
	if strings.Contains(got, `href="/en/map?page=2"`) {
		t.Errorf("pager link must not be lang-prefixed:\n%s", got)
	}
}

// TestRenderMapLiveTabbarSwitch locks the 直播 tabbar switch (issue #2322):
// the entry appears when enabled (explicitly or by default) and disappears
// when disabled. The map page sets tab_active='home', so the home tab renders
// is-active + aria-current.
func TestRenderMapLiveTabbarSwitch(t *testing.T) {
	const liveHref = `href="/live" data-k-nav="live"`

	t.Run("default-nil-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, liveHref) {
			t.Errorf("default (nil) LiveEnabled must show the live tabbar entry:\n%s", got)
		}
		if !strings.Contains(got, "k-tabbar--live") {
			t.Errorf("default (nil) LiveEnabled must mark the tabbar k-tabbar--live:\n%s", got)
		}
		if !strings.Contains(got, `href="/" aria-current="page" class="is-active" data-k-nav="home"`) {
			t.Errorf("map page home tab must be active (v11 tab_active='home'):\n%s", got)
		}
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", LiveEnabled: LiveOff()})
		if strings.Contains(got, liveHref) {
			t.Errorf("LiveEnabled=false must hide the live tabbar entry:\n%s", got)
		}
		if strings.Contains(got, "直播") {
			t.Errorf("LiveEnabled=false must not render the 直播 label:\n%s", got)
		}
		if strings.Contains(got, "k-tabbar--live") {
			t.Errorf("LiveEnabled=false must not mark the tabbar k-tabbar--live:\n%s", got)
		}
	})
}

// TestRenderMapTabbarFaithful asserts the v11 bottom_tabbar labels
// (首页/直播/短视频/AI/小说/漫画) with a data-k-nav key and an icon span on
// every tab.
func TestRenderMapTabbarFaithful(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, tab := range []string{"首页", "直播", "短视频", "AI", "小说/漫画"} {
		if !strings.Contains(got, tab) {
			t.Errorf("tabbar label %q missing:\n%s", tab, got)
		}
	}
	for _, key := range []string{`data-k-nav="home"`, `data-k-nav="live"`, `data-k-nav="shorts"`, `data-k-nav="ai"`, `data-k-nav="novels"`} {
		if !strings.Contains(got, key) {
			t.Errorf("tabbar %s missing:\n%s", key, got)
		}
	}
	if n := strings.Count(got, `class="k-tabbar__icon"`); n != 5 {
		t.Errorf("tabbar icon spans: got %d, want 5:\n%s", n, got)
	}
}

// TestRenderMapMetadata asserts the v11 base.twig document-shell metadata
// (referrer, theme-color, favicon, hreflang alternates) renders.
func TestRenderMapMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Favicon:  "/theme/lulu/asset/logo.png",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/map"},
			{Lang: "en", Href: "/en/map"},
		},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" href="/theme/lulu/asset/logo.png">`) {
		t.Errorf("favicon link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/map">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/map">`) {
		t.Errorf("alternate en missing:\n%s", got)
	}
}

// TestDocTitle locks the <title> composition rule (v11 "{map_title} - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", MapTitle: "站点地图", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{MapTitle: "站点地图", SiteName: "噜噜视频"}, "站点地图 - 噜噜视频"},
		{"default-map-title", Page{SiteName: "噜噜视频"}, "站点地图 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{MapTitle: "站点地图"}, "站点地图 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestTotalCount locks the v11 `pagination.total|default(items|length)`:
// pagination.total is always set (Map.php paginationOf), so it is always the
// real total (0 for empty) and the item-count fallback never triggers.
func TestTotalCount(t *testing.T) {
	if got := (Page{Pagination: Pagination{Total: 250}, Items: []Item{{}, {}}}).TotalCount(); got != 250 {
		t.Errorf("TotalCount with total = %d, want 250", got)
	}
	if got := (Page{Items: []Item{{}, {}, {}}}).TotalCount(); got != 0 {
		t.Errorf("TotalCount without total = %d, want 0 (no item-count fallback)", got)
	}
	if got := (Page{}).TotalCount(); got != 0 {
		t.Errorf("TotalCount empty = %d, want 0", got)
	}
}

// TestIdx locks the 1-based global index: i + 1 + (page-1)*per_page.
func TestIdx(t *testing.T) {
	p := Page{Pagination: Pagination{Page: 2, PerPage: PerPage}}
	if got := p.Idx(0); got != 121 {
		t.Errorf("Idx(0) on page 2 = %d, want 121", got)
	}
	if got := p.Idx(119); got != 240 {
		t.Errorf("Idx(119) on page 2 = %d, want 240", got)
	}
	p = Page{Pagination: Pagination{Page: 1, PerPage: PerPage}}
	if got := p.Idx(0); got != 1 {
		t.Errorf("Idx(0) on page 1 = %d, want 1", got)
	}
}

// TestPaginationWindow locks the v11 PageBuilderMacPaging::pageParam
// (half=5, pageSize=1) window and the browse_pager.twig 1/…/total gap rules.
func TestPaginationWindow(t *testing.T) {
	cases := []struct {
		name          string
		p             Pagination
		window        []int
		first, firstE bool
		last, lastE   bool
	}{
		{
			name:   "middle",
			p:      Pagination{Page: 5, TotalPages: 10},
			window: []int{3, 4, 5, 6, 7},
			first:  true, firstE: true,
			last: true, lastE: true,
		},
		{
			name:   "cur-le-2",
			p:      Pagination{Page: 1, TotalPages: 10},
			window: []int{1, 2, 3, 4, 5},
			first:  false, firstE: false,
			last: true, lastE: true,
		},
		{
			name:   "page-4-min-2",
			p:      Pagination{Page: 4, TotalPages: 10},
			window: []int{2, 3, 4, 5, 6},
			first:  true, firstE: false,
			last: true, lastE: true,
		},
		{
			name:   "cur-gt-total-5",
			p:      Pagination{Page: 10, TotalPages: 10},
			window: []int{5, 6, 7, 8, 9, 10},
			first:  true, firstE: true,
			last: false, lastE: false,
		},
		{
			name:   "small-total",
			p:      Pagination{Page: 1, TotalPages: 3},
			window: []int{1, 2, 3},
			first:  false, firstE: false,
			last: false, lastE: false,
		},
		{
			name:   "single",
			p:      Pagination{Page: 1, TotalPages: 1},
			window: []int{1},
			first:  false, firstE: false,
			last: false, lastE: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.Window(); !reflect.DeepEqual(got, c.window) {
				t.Errorf("Window() = %v, want %v", got, c.window)
			}
			if got := c.p.ShowFirstPage(); got != c.first {
				t.Errorf("ShowFirstPage() = %v, want %v", got, c.first)
			}
			if got := c.p.ShowFirstEllipsis(); got != c.firstE {
				t.Errorf("ShowFirstEllipsis() = %v, want %v", got, c.firstE)
			}
			if got := c.p.ShowLastPage(); got != c.last {
				t.Errorf("ShowLastPage() = %v, want %v", got, c.last)
			}
			if got := c.p.ShowLastEllipsis(); got != c.lastE {
				t.Errorf("ShowLastEllipsis() = %v, want %v", got, c.lastE)
			}
		})
	}
}

// TestPaginationHelpers locks prev/next clamping and the has-pages gate.
func TestPaginationHelpers(t *testing.T) {
	p := Pagination{Page: 5, TotalPages: 10}
	if !p.HasPages() {
		t.Errorf("HasPages = false, want true")
	}
	if got := p.PrevPage(); got != 4 {
		t.Errorf("PrevPage = %d, want 4", got)
	}
	if got := p.NextPage(); got != 6 {
		t.Errorf("NextPage = %d, want 6", got)
	}

	first := Pagination{Page: 1, TotalPages: 3}
	if first.PrevPage() != 1 {
		t.Errorf("first PrevPage = %d, want 1", first.PrevPage())
	}
	last := Pagination{Page: 3, TotalPages: 3}
	if last.NextPage() != 3 {
		t.Errorf("last NextPage = %d, want 3", last.NextPage())
	}
	single := Pagination{Page: 1, TotalPages: 1}
	if single.HasPages() {
		t.Errorf("single page HasPages = true, want false")
	}
}

// TestPageJSONContract locks the wire shape the internal page API must
// produce for the lulu map page, including the map service model alignment
// (item id/name/updated_at and pagination page/per_page/total/total_pages).
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "站点地图 - 噜噜视频",
		Description:   "全部影片",
		Canonical:     "https://example.test/map",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		MapTitle:      "站点地图",
		RecentTitle:   "最近更新",
		SeriesTypeIDs: []int64{7},
		ChannelBase:   "/map",
		Items: []Item{
			{ID: 1, Name: "第一集", TypeID: 7, TypeName: "剧集", TimeLabel: "3 天前"},
		},
		Pagination:  Pagination{Page: 1, PerPage: 120, Total: 250, TotalPages: 3},
		LiveEnabled: LiveOn(),
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"map_title":"站点地图"`,
		`"recent_title":"最近更新"`,
		`"series_type_ids":[7]`,
		`"channel_base":"/map"`,
		`"id":1`,
		`"name":"第一集"`,
		`"type_id":7`,
		`"type_name":"剧集"`,
		`"time_label":"3 天前"`,
		`"page":1`,
		`"per_page":120`,
		`"total":250`,
		`"total_pages":3`,
		`"live_enabled":true`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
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

// TestPageJSONLiveDefaultOmitted locks the default: an unset live switch is
// omitted from the wire, decodes to nil, and still resolves to "shown".
func TestPageJSONLiveDefaultOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "live_enabled") {
		t.Errorf("nil LiveEnabled must be omitted, got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.LiveEnabled != nil {
		t.Errorf("unmarshaled live_enabled should be nil, got %v", back.LiveEnabled)
	}
	if !back.LiveShown() {
		t.Errorf("default (nil) LiveEnabled must show the live entry")
	}
}
