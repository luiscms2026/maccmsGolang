package mangashow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated show page for positive-path assertions.
func fullPage() ShowPage {
	return ShowPage{
		SiteName:    "噜噜漫画",
		Description: "合成漫画站描述",
		Keywords:    "热血,冒险",
		Canonical:   "https://example.test/manga/show",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Favicon:     "https://example.test/favicon.ico",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/manga/show"},
			{Lang: "en", Href: "/en/manga/show"},
		},
		Items: []Card{
			{ID: 1, Name: "测试漫画一", PicThumb: "https://example.test/m/1.jpg", Remarks: "连载中", Meta: "热血", LatestChapter: "第9话"},
			{ID: 2, Name: "测试漫画二", Pic: "https://example.test/m/2.jpg"},
			{ID: 3, Name: "测试漫画三"},
			{ID: 4, Name: "测试漫画四", PicThumb: "https://example.test/m/4.jpg"},
			{ID: 5, Name: "测试漫画五", PicThumb: "https://example.test/m/5.jpg"},
			{ID: 6, Name: "测试漫画六", PicThumb: "https://example.test/m/6.jpg"},
			{ID: 7, Name: "测试漫画七", PicThumb: "https://example.test/m/7.jpg"},
			{ID: 8, Name: "测试漫画八", PicThumb: "https://example.test/m/8.jpg"},
			{ID: 9, Name: "测试漫画九", PicThumb: "https://example.test/m/9.jpg"},
		},
		Pagination: Pagination{Page: 3, TotalPages: 20},
	}
}

func TestRenderMangaShowNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span>MANGA CATEGORY</span>`) {
		t.Errorf("intro eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>漫画</h1>`) {
		t.Errorf("h1 heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>浏览「漫画」分类下的漫画。</p>`) {
		t.Errorf("intro description missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="vv-section-layout__eyebrow">漫画</div>`) {
		t.Errorf("section eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-sec-list" class="vv-section-layout__title">漫画</h2>`) {
		t.Errorf("section title missing:\n%s", got)
	}
}

func TestRenderMangaShowMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>漫画 - 噜噜漫画</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成漫画站描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="热血,冒险">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/manga/show">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga/show">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" href="https://example.test/favicon.ico">`) {
		t.Errorf("favicon missing:\n%s", got)
	}
}

func TestRenderMangaShowHotHeading(t *testing.T) {
	p := fullPage()
	p.Pagination.Order = "hits_week"
	got := render(t, p)

	if !strings.Contains(got, "<title>热门漫画 - 噜噜漫画</title>") {
		t.Errorf("hot title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>热门漫画</h1>`) {
		t.Errorf("hot h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>浏览「热门漫画」分类下的漫画。</p>`) {
		t.Errorf("hot intro description missing:\n%s", got)
	}
	// A hot sort hides the tabbar (show.twig hide_tabbar = true).
	if !strings.Contains(got, `data-k-hide-tabbar="1"`) {
		t.Errorf("hot sort must mark the tabbar hidden:\n%s", got)
	}
}

func TestRenderMangaShowTypeNameHeading(t *testing.T) {
	p := fullPage()
	p.TypeName = "校园"
	got := render(t, p)

	if !strings.Contains(got, "<title>校园 - 噜噜漫画</title>") {
		t.Errorf("type-name title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>校园</h1>`) {
		t.Errorf("type-name h1 missing:\n%s", got)
	}
}

func TestRenderMangaShowCards(t *testing.T) {
	got := render(t, fullPage())

	// The grid + cards render with the manga detail links, data-layout-index
	// and first-8-cards eager loading.
	if !strings.Contains(got, `<div class="vv-collection-layout vv-collection-layout--grid novel-page__card-grid" data-layout="grid" role="list" aria-label="漫画"`) {
		t.Errorf("card grid missing:\n%s", got)
	}
	for _, want := range []string{
		`<div class="vv-collection-layout__item" role="listitem" data-layout-index="0">`,
		`<a class="novel-card" href="/manga/1.html" aria-label="查看测试漫画一详情">`,
		`src="https://example.test/m/1.jpg" alt="测试漫画一" loading="eager" decoding="async"`,
		`<span class="novel-card__status">连载中</span>`,
		`<strong>测试漫画一</strong>`,
		`<p class="novel-card__meta"><span>热血</span></p>`,
		`<p class="novel-card__chapter">第9话</p>`,
		// The 9th item (0-based index 8) is lazy.
		`data-layout-index="8"`,
		`src="https://example.test/m/9.jpg" alt="测试漫画九" loading="lazy" decoding="async"`,
		// Card 3 has no pic → manga placeholder, and falls back to the id link.
		`<a class="novel-card" href="/manga/3.html" aria-label="查看测试漫画三详情">`,
		`src="/theme/lulu/asset/images/placeholder/manga-cover.svg" alt="测试漫画三" loading="eager" decoding="async"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("card fragment %q missing:\n%s", want, got)
		}
	}
}

func TestRenderMangaShowCardNoMetaNoChapter(t *testing.T) {
	// A card without Meta/LatestChapter renders only name + badge (the manga
	// list items do not carry classes/latest_chapter).
	got := render(t, ShowPage{
		Items: []Card{{ID: 2, Name: "纯名漫画", Pic: "https://example.test/m/2.jpg"}},
	})

	if strings.Contains(got, "novel-card__meta") {
		t.Errorf("card without meta must not render the meta line:\n%s", got)
	}
	if strings.Contains(got, "novel-card__chapter") {
		t.Errorf("card without latest chapter must not render the chapter line:\n%s", got)
	}
	if !strings.Contains(got, `<strong>纯名漫画</strong>`) {
		t.Errorf("card name missing:\n%s", got)
	}
}

func TestRenderMangaShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{})

	if !strings.Contains(got, `<div class="novel-page__empty" role="status">`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无漫画</strong>`) {
		t.Errorf("empty state title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>换个筛选条件，或稍后再来。</span>`) {
		t.Errorf("empty state hint missing:\n%s", got)
	}
	if strings.Contains(got, "novel-card") {
		t.Errorf("empty state must not render cards:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty state must not render the pager:\n%s", got)
	}
	// Default heading/title fallbacks.
	if !strings.Contains(got, "<title>漫画 - </title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>漫画</h1>`) {
		t.Errorf("empty h1 fallback missing:\n%s", got)
	}
}

func TestRenderMangaShowPager(t *testing.T) {
	got := render(t, fullPage()) // page 3 of 20

	if !strings.Contains(got, `<nav class="lulu-browse__pager novel-page__pagination" aria-label="分页导航" data-lulu-pager data-page="3" data-total="20">`) {
		t.Errorf("pager nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="?page=2" aria-label="上一页">上一页</a>`) {
		t.Errorf("pager prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?page=4" aria-label="下一页">下一页</a>`) {
		t.Errorf("pager next link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-summary-cur">3</span><span aria-hidden="true">/</span><span class="lulu-browse__pager-summary-total">20</span>`) {
		t.Errorf("pager summary missing:\n%s", got)
	}
	// The current page is an aria-current span, not a link.
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">3</span>`) {
		t.Errorf("pager current page marker missing:\n%s", got)
	}
	// The mac_paging(half:5) window for page 3 of 20 spans 1..5, and the
	// trailing ellipsis + last-page link follow.
	if !strings.Contains(got, `<span class="lulu-browse__pager-ellipsis" aria-hidden="true">…</span>`) {
		t.Errorf("pager ellipsis missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-num" role="listitem" href="?page=20">20</a>`) {
		t.Errorf("pager last-page link missing:\n%s", got)
	}
}

func TestRenderMangaShowPagerOrderPrefix(t *testing.T) {
	p := fullPage()
	p.Pagination.Order = "hits"
	p.Pagination.Page = 2
	p.Pagination.TotalPages = 3
	got := render(t, p)

	if !strings.Contains(got, `href="?order=hits&amp;page=1"`) {
		t.Errorf("order-prefixed prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?order=hits&amp;page=3"`) {
		t.Errorf("order-prefixed next link missing:\n%s", got)
	}
}

func TestRenderMangaShowPagerSinglePage(t *testing.T) {
	p := fullPage()
	p.Pagination = Pagination{Page: 1, TotalPages: 1}
	got := render(t, p)

	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("single page must not render the pager:\n%s", got)
	}
}

func TestRenderMangaShowTabbar(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<nav id="k-tabbar" class="k-tabbar k-tabbar--live" aria-label="底部导航">`) {
		t.Errorf("tabbar missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/art" data-k-nav="novels" aria-current="page" class="is-active">`) {
		t.Errorf("novels tabbar entry must be active:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/live" data-k-nav="live">`) {
		t.Errorf("live tabbar entry missing:\n%s", got)
	}
}

func TestRenderMangaShowTabbarLiveHidden(t *testing.T) {
	p := fullPage()
	p.LiveEnabled = LiveOff()
	got := render(t, p)

	if strings.Contains(got, `data-k-nav="live"`) {
		t.Errorf("disabled live entry must not render:\n%s", got)
	}
	if strings.Contains(got, "k-tabbar--live") {
		t.Errorf("disabled live entry must drop the k-tabbar--live class:\n%s", got)
	}
}

func TestRenderMangaShowEscapes(t *testing.T) {
	const evil = `合成 <漫画> "标题" & 详情`
	got := render(t, ShowPage{
		SiteName:    "噜噜漫画",
		Description: "描述 <script>alert(1)</script>",
		Keywords:    `热血"冒险`,
		Canonical:   "https://example.test/manga/show?a=1&b=2",
		Items: []Card{{
			ID:            1,
			Name:          evil,
			Remarks:       "<b>连载</b>",
			Meta:          "热血<漫画>",
			LatestChapter: "第<script>9</script>话",
		}},
	})

	const escapedName = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	// <h1> heading (default 漫画) is static; the card name is escaped.
	if !strings.Contains(got, "<strong>"+escapedName+"</strong>") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw markup in card name was not escaped:\n%s", got)
	}
	// aria-label and alt carry the escaped name.
	if !strings.Contains(got, `aria-label="查看`+escapedName+`详情"`) {
		t.Errorf("escaped aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="`+escapedName+`"`) {
		t.Errorf("escaped alt missing:\n%s", got)
	}
	// Description/keywords/canonical escaping.
	if !strings.Contains(got, `<meta name="description" content="描述 &lt;script&gt;alert(1)&lt;/script&gt;">`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="热血&#34;冒险">`) {
		t.Errorf("escaped keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/show?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
}

func TestRenderMangaShowUnsafeScheme(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "噜噜漫画",
		Items:    []Card{{ID: 1, Name: "漫画", PicThumb: "javascript:alert(1)"}},
	})

	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in a URL attribute:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestMangaShowHelpers(t *testing.T) {
	p := fullPage()

	if got, want := p.Heading(), "漫画"; got != want {
		t.Errorf("Heading() = %q, want %q", got, want)
	}
	if got, want := p.DocTitle(), "漫画 - 噜噜漫画"; got != want {
		t.Errorf("DocTitle() = %q, want %q", got, want)
	}
	if p.IsHotOrder() {
		t.Errorf("default page must not be a hot sort")
	}
	if p.HideTabbar() {
		t.Errorf("default page must show the tabbar")
	}

	p.Pagination.Order = "hits"
	if !p.IsHotOrder() {
		t.Errorf("hits order must be a hot sort")
	}
	if !p.HideTabbar() {
		t.Errorf("hot sort must hide the tabbar")
	}
	if got, want := p.Heading(), "热门漫画"; got != want {
		t.Errorf("hot Heading() = %q, want %q", got, want)
	}

	p = ShowPage{TypeName: "校园"}
	if got, want := p.Heading(), "校园"; got != want {
		t.Errorf("type-name Heading() = %q, want %q", got, want)
	}
	if got, want := p.DocTitle(), "校园 - "; got != want {
		t.Errorf("type-name DocTitle() without site = %q, want %q", got, want)
	}

	if got, want := (ShowPage{}).Heading(), "漫画"; got != want {
		t.Errorf("empty Heading() = %q, want %q", got, want)
	}
	if got, want := (ShowPage{}).DocTitle(), "漫画 - "; got != want {
		t.Errorf("empty DocTitle() = %q, want %q", got, want)
	}
	if got, want := (ShowPage{}).LangOr(), "zh-Hans"; got != want {
		t.Errorf("LangOr() = %q, want %q", got, want)
	}
}

func TestMangaShowCardHelpers(t *testing.T) {
	if got, want := (Card{ID: 1, Name: "漫画"}).Href(), "/manga/1.html"; got != want {
		t.Errorf("Href() = %q, want %q", got, want)
	}
	if got, want := (Card{URL: "/m/42.html"}).Href(), "/m/42.html"; got != want {
		t.Errorf("Href() with URL = %q, want %q", got, want)
	}
	if got, want := (Card{}).Href(), "#"; got != want {
		t.Errorf("Href() empty = %q, want %q", got, want)
	}
	if got, want := (Card{Name: "漫画"}).DisplayName(), "漫画"; got != want {
		t.Errorf("DisplayName() = %q, want %q", got, want)
	}
	if got, want := (Card{}).DisplayName(), "未命名漫画"; got != want {
		t.Errorf("DisplayName() empty = %q, want %q", got, want)
	}
	if got, want := (Card{PicThumb: "a.jpg", Pic: "b.jpg"}).CoverSrc(), "a.jpg"; got != want {
		t.Errorf("CoverSrc() must prefer pic_thumb: %q", got)
	}
	if got, want := (Card{Pic: "b.jpg"}).CoverSrc(), "b.jpg"; got != want {
		t.Errorf("CoverSrc() pic fallback = %q, want %q", got, want)
	}
	if got, want := (Card{}).CoverSrc(), placeholderManga; got != want {
		t.Errorf("CoverSrc() empty = %q, want %q", got, want)
	}
	if got, want := (Card{PicThumb: "nopic.jpg"}).CoverSrc(), placeholderManga; got != want {
		t.Errorf("CoverSrc() no-pic sentinel = %q, want %q", got, want)
	}
	if got, want := (Card{PicThumb: "[db:1]"}).CoverSrc(), placeholderManga; got != want {
		t.Errorf("CoverSrc() [db: sentinel = %q, want %q", got, want)
	}
}

func TestMangaShowPaginationHelpers(t *testing.T) {
	// Page 3 of 20, no order.
	pg := Pagination{Page: 3, TotalPages: 20}
	if got, want := pg.CurPage(), 3; got != want {
		t.Errorf("CurPage() = %d, want %d", got, want)
	}
	if got, want := pg.Total(), 20; got != want {
		t.Errorf("Total() = %d, want %d", got, want)
	}
	if !pg.HasPrev() || !pg.HasNext() {
		t.Errorf("page 3/20 must have prev and next")
	}
	if got, want := pg.PrevHref(), "?page=2"; got != want {
		t.Errorf("PrevHref() = %q, want %q", got, want)
	}
	if got, want := pg.NextHref(), "?page=4"; got != want {
		t.Errorf("NextHref() = %q, want %q", got, want)
	}

	// Clamping.
	pg = Pagination{Page: 99, TotalPages: 3}
	if got, want := pg.CurPage(), 3; got != want {
		t.Errorf("CurPage() clamp = %d, want 3", got)
	}
	if pg.HasNext() {
		t.Errorf("clamped last page must not have next")
	}

	// Order prefix.
	pg = Pagination{Page: 2, TotalPages: 3, Order: "hits"}
	if got, want := pg.PrevHref(), "?order=hits&page=1"; got != want {
		t.Errorf("PrevHref() ordered = %q, want %q", got, want)
	}

	// mac_paging window: page 3 of 20 yields 1..5.
	nums, min, max := macPagingWindow(20, 3, 5)
	if min != 1 || max != 5 || len(nums) != 5 {
		t.Errorf("macPagingWindow(20,3,5) = %v (min %d max %d), want 1..5", nums, min, max)
	}
	// Last page of 20 yields the tail window 15..20 (v11 mac_paging sets
	// pageNumRight = total - half = 15, so the tail holds half+1 = 6 numbers).
	nums, min, max = macPagingWindow(20, 20, 5)
	if min != 15 || max != 20 || len(nums) != 6 {
		t.Errorf("macPagingWindow(20,20,5) = %v (min %d max %d), want 15..20", nums, min, max)
	}
	// Small total yields the whole range.
	nums, _, _ = macPagingWindow(3, 2, 5)
	if len(nums) != 3 || nums[0] != 1 || nums[2] != 3 {
		t.Errorf("macPagingWindow(3,2,5) = %v, want [1 2 3]", nums)
	}
}

func TestMangaShowJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜漫画","description":"合成漫画站描述","keywords":"热血,冒险","canonical":"https://example.test/manga/show","robots":"index,follow","lang":"zh-Hans","favicon":"https://example.test/favicon.ico","alternates":[{"lang":"zh-Hans","href":"/manga/show"},{"lang":"en","href":"/en/manga/show"}],"items":[{"id":1,"name":"测试漫画一","pic_thumb":"https://example.test/m/1.jpg","remarks":"连载中","meta":"热血","latest_chapter":"第9话"},{"id":2,"name":"测试漫画二","pic":"https://example.test/m/2.jpg"},{"id":3,"name":"测试漫画三"},{"id":4,"name":"测试漫画四","pic_thumb":"https://example.test/m/4.jpg"},{"id":5,"name":"测试漫画五","pic_thumb":"https://example.test/m/5.jpg"},{"id":6,"name":"测试漫画六","pic_thumb":"https://example.test/m/6.jpg"},{"id":7,"name":"测试漫画七","pic_thumb":"https://example.test/m/7.jpg"},{"id":8,"name":"测试漫画八","pic_thumb":"https://example.test/m/8.jpg"},{"id":9,"name":"测试漫画九","pic_thumb":"https://example.test/m/9.jpg"}],"pagination":{"page":3,"total_pages":20}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestMangaShowJSONOmittedWhenEmpty(t *testing.T) {
	p := ShowPage{Items: []Card{{ID: 1, Name: "漫画"}}, Pagination: Pagination{Page: 1, TotalPages: 1}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{
		`"site_name"`, `"type_name"`, `"page_title"`, `"description"`, `"keywords"`,
		`"canonical"`, `"robots"`, `"lang"`, `"favicon"`, `"alternates"`,
		`"url"`, `"pic"`, `"pic_thumb"`, `"remarks"`, `"meta"`, `"latest_chapter"`,
		`"order"`, `"live_enabled"`,
	} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	if !strings.Contains(got, `"page":1`) || !strings.Contains(got, `"total_pages":1`) {
		t.Errorf("set pagination fields must be present, got: %s", got)
	}
}
