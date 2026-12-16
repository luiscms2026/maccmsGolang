package type_index

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderVideoNoJSFirstScreen asserts the video type browse first screen is
// a standalone HTML document whose title, SEO metadata, channel navigation and
// card grid are served server-side, without any <script> dependency.
func TestRenderVideoNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <分类> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/type/1",
		Robots:      "index,follow",
		TypeName:    "电影",
		TypeID:      1,
		NavTypes:    []NavItem{{Name: "电影", Href: "/type/1", Active: true}, {Name: "电视剧", Href: "/type/2"}},
		Items:       []Item{{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}}},
		Pagination:  Pagination{Page: 1, TotalPages: 3},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;分类&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/type/1"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-type-id="1"`) {
		t.Errorf("data-type-id missing:\n%s", got)
	}
	// Channel nav: home + rank + active current type.
	if !strings.Contains(got, `<a href="/">首页</a>`) {
		t.Errorf("home nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/label/rank">热门</a>`) {
		t.Errorf("rank nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/1" aria-current="page" class="is-active"`) {
		t.Errorf("active nav type missing aria-current:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-latest-card" href="/vod/1.html"`) {
		t.Errorf("video card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__category">电影</span>`) {
		t.Errorf("card category badge missing:\n%s", got)
	}
}

// TestRenderBookFirstScreen asserts the art/manga type browse renders the
// novel-page shape (intro header, card grid) and is JS-free.
func TestRenderBookFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Title:    "玄幻小说 - 噜噜视频",
		Module:   ModuleArt,
		TypeName: "玄幻",
		Items: []Item{{
			Item:    page.Item{Title: "斗破苍穹"},
			ID:      1,
			Meta:    "玄幻",
			Chapter: "第100章",
			Remarks: "连载中",
		}},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "NOVEL CATEGORY") {
		t.Errorf("novel eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>玄幻</h1>`) {
		t.Errorf("novel h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-card" href="/art/1.html"`) {
		t.Errorf("novel card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__meta"><span>玄幻</span></p>`) {
		t.Errorf("novel card meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__chapter">第100章</p>`) {
		t.Errorf("novel card chapter missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="novel-card__status">连载中</span>`) {
		t.Errorf("novel card remarks badge missing:\n%s", got)
	}
	if strings.Contains(got, "lulu-type") || strings.Contains(got, "lulu-browse__grid") {
		t.Errorf("book shape must not render the video browse markup:\n%s", got)
	}
}

// TestRenderMangaEyebrow asserts the manga module switches the book labels.
func TestRenderMangaEyebrow(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Module:   ModuleManga,
		TypeName: "热血",
		Items:    []Item{{Item: page.Item{Title: "航海王"}, ID: 1}},
	})

	if !strings.Contains(got, "MANGA CATEGORY") {
		t.Errorf("manga eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, "浏览「热血」分类下的漫画。") {
		t.Errorf("manga intro sentence missing:\n%s", got)
	}
	if !strings.Contains(got, `class="novel-card" href="/manga/1.html"`) {
		t.Errorf("manga card link missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card titles, tags, badges and image alt text
// are escaped, and unsafe URL schemes are neutralized by html/template's
// contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		TypeName: `<电影> & "剧"`,
		Items: []Item{
			{Item: page.Item{Title: "第一集 <b>危险</b>", URL: "/vod/1.html"}, Tags: []string{`<a>`, "&", `"`}},
			{Item: page.Item{Title: "第二集 & 续集", URL: "/vod/2?x=1&y=2"}},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}},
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
	if strings.Contains(got, `<a>`) {
		t.Errorf("raw tag text was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;a&gt;") {
		t.Errorf("escaped tag text missing:\n%s", got)
	}
	// Card badge (TypeName) must be escaped.
	if strings.Contains(got, `<span class="lulu-latest-card__category"><电影>`) {
		t.Errorf("badge was not escaped:\n%s", got)
	}
}

// TestRenderVideoEmptyState asserts an itemless video browse renders the
// server-side placeholder and does not render a pager.
func TestRenderVideoEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		TypeName:   "纪录片",
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if !strings.Contains(got, `<div class="lulu-browse__empty">暂无内容</div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("single-page browse must not render a pager:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__grid") {
		t.Errorf("empty browse must not render the grid:\n%s", got)
	}
}

// TestRenderVideoEmptyTextOverride asserts a custom empty text is used.
func TestRenderVideoEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "该分类暂无影片，稍后再来看看"})
	if !strings.Contains(got, `>该分类暂无影片，稍后再来看看<`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderBookEmptyState asserts an itemless book browse renders the module
// specific empty state.
func TestRenderBookEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Module: ModuleManga, TypeName: "热血"})

	if !strings.Contains(got, `<strong>暂无漫画</strong>`) {
		t.Errorf("manga empty title missing:\n%s", got)
	}
	if !strings.Contains(got, "换个筛选条件，或稍后再来。") {
		t.Errorf("manga empty hint missing:\n%s", got)
	}
}

// TestRenderPagerWindowAndBoundaries asserts the video pager renders prev/next,
// a clamped window of page numbers, and disables prev/next at the boundaries.
func TestRenderPagerWindowAndBoundaries(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		TypeName:   "电影",
		Items:      []Item{{Item: page.Item{Title: "第一集", URL: "/vod/1.html"}}},
		Pagination: Pagination{Page: 5, TotalPages: 10},
	})

	if !strings.Contains(got, `href="?page=4"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=6"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	// Window around page 5: 3..7.
	for _, n := range []int{3, 4, 6, 7} {
		if !strings.Contains(got, `href="?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page number %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
	if !strings.Contains(got, ">5</span><span aria-hidden=\"true\">/</span><span") {
		t.Errorf("pager summary missing:\n%s", got)
	}
}

// TestRenderPagerBoundaryDisabled asserts prev/next render as disabled buttons
// on the first/last page.
func TestRenderPagerBoundaryDisabled(t *testing.T) {
	first := render(t, Page{SiteName: "噜噜视频", TypeName: "电影",
		Items: []Item{{Item: page.Item{Title: "x", URL: "/vod/1.html"}}}, Pagination: Pagination{Page: 1, TotalPages: 3}})
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("first page prev must be disabled:\n%s", first)
	}
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?page=2"`) {
		t.Errorf("first page next link missing:\n%s", first)
	}

	last := render(t, Page{SiteName: "噜噜视频", TypeName: "电影",
		Items: []Item{{Item: page.Item{Title: "x", URL: "/vod/1.html"}}}, Pagination: Pagination{Page: 3, TotalPages: 3}})
	if !strings.Contains(last, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="?page=2"`) {
		t.Errorf("last page prev link missing:\n%s", last)
	}
	if !strings.Contains(last, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
		t.Errorf("last page next must be disabled:\n%s", last)
	}
}

// TestRenderPagerClamped asserts out-of-range page/total inputs are clamped
// (v11 browse_pager.twig clamps to [1,total]).
func TestRenderPagerClamped(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", TypeName: "电影",
		Items: []Item{{Item: page.Item{Title: "x", URL: "/vod/1.html"}}}, Pagination: Pagination{Page: 99, TotalPages: 2}})

	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("out-of-range page was not clamped to last page:\n%s", got)
	}
	if strings.Contains(got, `href="?page=3"`) {
		t.Errorf("clamped pager must not link beyond the last page:\n%s", got)
	}
}

// TestVideoCardHrefFallback locks P1-1: a card without a resolved URL derives
// its link from id (+ type_id /series/:id branch), and a card with neither URL
// nor id falls back to "#".
func TestVideoCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		TypeName:      "电影",
		TypeID:        5,
		SeriesTypeIDs: []int64{7, 8},
		Items: []Item{
			{Item: page.Item{Title: "有链接", URL: "/vod/9.html"}, ID: 9},
			{Item: page.Item{Title: "普通播放"}, ID: 42},
			{Item: page.Item{Title: "剧集"}, ID: 43, TypeID: 7},
			{Item: page.Item{Title: "无ID"}},
			{Item: page.Item{Title: "父类回退"}, ID: 44},
		},
	})

	if !strings.Contains(got, `class="lulu-latest-card" href="/vod/9.html"`) {
		t.Errorf("resolved URL must win:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-latest-card" href="/play/42/1/1.html"`) {
		t.Errorf("id-based play link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-latest-card" href="/series/43"`) {
		t.Errorf("series-type id-based link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-latest-card" href="#"`) {
		t.Errorf("no-url-no-id card must fall back to #:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-latest-card" href="/play/44/1/1.html"`) {
		t.Errorf("type_id fallback to page type id (not series) must render play link:\n%s", got)
	}
}

// TestBookCardHrefFallback locks P1-1 (book shape): a book card derives its
// link from id (url_manga/url_art), otherwise "#".
func TestBookCardHrefFallback(t *testing.T) {
	art := render(t, Page{
		SiteName: "噜噜视频",
		Module:   ModuleArt,
		TypeName: "玄幻",
		Items:    []Item{{Item: page.Item{Title: "斗破苍穹"}, ID: 10}, {Item: page.Item{Title: "无名"}}},
	})
	if !strings.Contains(art, `class="novel-card" href="/art/10.html"`) {
		t.Errorf("art id-based link missing:\n%s", art)
	}
	if !strings.Contains(art, `class="novel-card" href="#"`) {
		t.Errorf("art no-id card must fall back to #:\n%s", art)
	}

	manga := render(t, Page{
		SiteName: "噜噜视频",
		Module:   ModuleManga,
		TypeName: "热血",
		Items:    []Item{{Item: page.Item{Title: "航海王"}, ID: 10}},
	})
	if !strings.Contains(manga, `class="novel-card" href="/manga/10.html"`) {
		t.Errorf("manga id-based link missing:\n%s", manga)
	}
}

// TestVideoTagsTruncated locks P1-2: only the first 3 tags are rendered (v11
// latest_video_card.twig _tags|slice(0, 3)).
func TestVideoTagsTruncated(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		TypeName: "电影",
		Items:    []Item{{Item: page.Item{Title: "x", URL: "/vod/1.html"}, Tags: []string{"动作", "冒险", "科幻", "悬疑", "犯罪"}}},
	})

	if n := strings.Count(got, `class="lulu-latest-card__tag"`); n != 3 {
		t.Errorf("rendered tag count = %d, want 3:\n%s", n, got)
	}
	if strings.Contains(got, "悬疑") || strings.Contains(got, "犯罪") {
		t.Errorf("tags beyond the first 3 must not render:\n%s", got)
	}
}

// TestBookHotHeading locks P1-4: order=hits/hits_week fixes the book heading to
// 热门小说/热门漫画 and the intro/h2 follow it.
func TestBookHotHeading(t *testing.T) {
	art := render(t, Page{
		SiteName:   "噜噜视频",
		Module:     ModuleArt,
		TypeName:   "玄幻",
		Pagination: Pagination{Page: 1, TotalPages: 1, Order: "hits"},
	})
	if !strings.Contains(art, `<h1>热门小说</h1>`) {
		t.Errorf("art hot h1 missing:\n%s", art)
	}
	if !strings.Contains(art, "浏览「热门小说」分类下的小说。") {
		t.Errorf("art hot intro sentence missing:\n%s", art)
	}
	if !strings.Contains(art, `class="vv-section-layout__title">热门小说</h2>`) {
		t.Errorf("art hot h2 missing:\n%s", art)
	}

	manga := render(t, Page{
		SiteName:   "噜噜视频",
		Module:     ModuleManga,
		TypeName:   "热血",
		Pagination: Pagination{Page: 1, TotalPages: 1, Order: "hits_week"},
	})
	if !strings.Contains(manga, `<h1>热门漫画</h1>`) {
		t.Errorf("manga hot h1 missing:\n%s", manga)
	}

	// A non-hot order keeps the type name heading.
	timeSort := render(t, Page{
		SiteName:   "噜噜视频",
		Module:     ModuleArt,
		TypeName:   "玄幻",
		Pagination: Pagination{Page: 1, TotalPages: 1, Order: "time"},
	})
	if !strings.Contains(timeSort, `<h1>玄幻</h1>`) {
		t.Errorf("non-hot order must keep the type name heading:\n%s", timeSort)
	}
}

// TestBookPagerMacPaging locks P1-3: the book pager uses the mac_paging(half:5)
// window with first/last page links and ellipsis gaps, plus the
// novel-page__pagination class and order-preserving page hrefs.
func TestBookPagerMacPaging(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Module:     ModuleArt,
		TypeName:   "玄幻",
		Items:      []Item{{Item: page.Item{Title: "x"}, ID: 1}},
		Pagination: Pagination{Page: 1, TotalPages: 10, Order: "hits"},
	})

	if !strings.Contains(got, `class="lulu-browse__pager novel-page__pagination"`) {
		t.Errorf("book pager must carry the novel-page__pagination class:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-ellipsis" aria-hidden="true">…</span>`) {
		t.Errorf("ellipsis gap missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?order=hits&amp;page=10"`) {
		t.Errorf("last-page link missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?order=hits&amp;page=2"`) {
		t.Errorf("next-page link missing or unescaped:\n%s", got)
	}
	// Page 1 window is 1..5; no leading first-page link or leading ellipsis.
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">1</span>`) {
		t.Errorf("current page 1 marker missing:\n%s", got)
	}
}

// TestBookPageEntriesWindow locks the mac_paging(half:5) window shape directly,
// including the first/last page links and ellipsis gaps.
func TestBookPageEntriesWindow(t *testing.T) {
	cases := []struct {
		page, total int
		wantNums    []int
		wantGaps    int
	}{
		{1, 1, nil, 0},
		{1, 10, []int{1, 2, 3, 4, 5, 10}, 1},     // 1..5 … 10
		{5, 10, []int{1, 3, 4, 5, 6, 7, 10}, 2},  // 1 … 3 4 5 6 7 … 10
		{10, 10, []int{1, 5, 6, 7, 8, 9, 10}, 1}, // 1 … 5 6 7 8 9 10
		{1, 3, []int{1, 2, 3}, 0},                // no gap for small total
	}
	for _, c := range cases {
		entries := (Pagination{Page: c.page, TotalPages: c.total, Order: "hits"}).BookPageEntries()
		var nums []int
		gaps := 0
		for _, e := range entries {
			if e.Ellipsis {
				gaps++
				continue
			}
			nums = append(nums, e.Num)
			if e.Active != (e.Num == c.page) {
				t.Errorf("BookPageEntries(%d,%d): entry %d active=%v, want %v", c.page, c.total, e.Num, e.Active, e.Num == c.page)
			}
		}
		if !reflect.DeepEqual(nums, c.wantNums) {
			t.Errorf("BookPageEntries(%d,%d) nums = %v, want %v", c.page, c.total, nums, c.wantNums)
		}
		if gaps != c.wantGaps {
			t.Errorf("BookPageEntries(%d,%d) gaps = %d, want %d", c.page, c.total, gaps, c.wantGaps)
		}
	}
}

// TestPageLinksWindow locks the video browse_pager windowing algorithm: up to 5
// pages, centered on the current page, clamped to [1,total], no first/last or
// ellipsis (browse_pager.twig non-template branch).
func TestPageLinksWindow(t *testing.T) {
	cases := []struct {
		page, total int
		want        []int
	}{
		{1, 1, nil},
		{1, 3, []int{1, 2, 3}},
		{1, 10, []int{1, 2, 3, 4, 5}},
		{5, 10, []int{3, 4, 5, 6, 7}},
		{10, 10, []int{6, 7, 8, 9, 10}},
		{2, 3, []int{1, 2, 3}},
	}
	for _, c := range cases {
		got := Pagination{Page: c.page, TotalPages: c.total}.PageLinks()
		var nums []int
		for _, l := range got {
			nums = append(nums, l.Num)
		}
		if !reflect.DeepEqual(nums, c.want) {
			t.Errorf("PageLinks(%d,%d) = %v, want %v", c.page, c.total, nums, c.want)
		}
		for _, l := range got {
			if l.Active != (l.Num == c.page) {
				t.Errorf("PageLinks(%d,%d): link %d active=%v, want %v", c.page, c.total, l.Num, l.Active, l.Num == c.page)
			}
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu type browse: round-trips and carries the id/type_id/order and
// series_type_ids fields used by the link and heading fallbacks.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "电影 - 噜噜视频",
		Description:   "示例描述",
		Canonical:     "https://example.test/type/1",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		Module:        ModuleVideo,
		TypeName:      "电影",
		TypeID:        1,
		SeriesTypeIDs: []int64{7},
		NavTypes:      []NavItem{{Name: "电影", Href: "/type/1", Active: true}},
		Items: []Item{{
			Item:     page.Item{Title: "第一集", URL: "/vod/1.html"},
			ID:       42,
			TypeID:   7,
			Pic:      "/img/1.jpg",
			PicThumb: "/img/1_t.jpg",
			Tags:     []string{"动作"},
		}},
		Pagination: Pagination{Page: 1, TotalPages: 1, Order: "hits"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Lock the wire keys that drive the P1 fallbacks.
	for _, want := range []string{
		`"module":"video"`,
		`"type_name":"电影"`,
		`"type_id":1`,
		`"series_type_ids":[7]`,
		`"id":42`,
		`"type_id":7`,
		`"pic_thumb":"/img/1_t.jpg"`,
		`"order":"hits"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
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
