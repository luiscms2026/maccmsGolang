package lasttwig

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, p LastPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the lulu /vod/last page is a standalone
// HTML document whose header bar, carousel and content are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, LastPage{
		SiteName:  "噜噜站",
		Canonical: "https://example.test/vod/last",
		Groups: []Group{
			{Type: TypeLink{ID: 1, Name: "电影", En: "movie"}, Items: []Item{{ID: 1, Name: "第一集"}}},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div class="lulu-latest" data-lulu-browse="latest">`) {
		t.Errorf("lulu-latest shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="lulu-latest__bar-title">最新视频</strong>`) {
		t.Errorf("header bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>最新视频 - 噜噜站</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/last">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-latest.css?v=1794754000">`) {
		t.Errorf("page_css stylesheet missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-hide-tabbar="1" data-k-hide-topnav="1"`) {
		t.Errorf("page shell hide flags missing:\n%s", got)
	}
}

// TestRenderMetadata asserts keywords/description/canonical/robots/favicon and
// hreflang alternates render as static server-side markup, and the site-name
// suffix in the title is escaped.
func TestRenderMetadata(t *testing.T) {
	got := render(t, LastPage{
		SiteName:    "噜噜站 & Co",
		Keywords:    "最新视频,最近更新",
		Description: "噜噜站全站最新视频列表",
		Canonical:   "https://example.test/vod/last",
		Robots:      "index,follow",
		Favicon:     "/favicon.ico",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/last"}, {Lang: "en", Href: "/en/vod/last"}},
	})

	if !strings.Contains(got, `<title>最新视频 - 噜噜站 &amp; Co</title>`) {
		t.Errorf("document title (escaped site name) missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="最新视频,最近更新">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="噜噜站全站最新视频列表">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/last">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" href="/favicon.ico">`) {
		t.Errorf("favicon link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/last">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/last">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card names, category badges, tags, ad labels
// are escaped, ampersands in attributes are escaped, and unsafe URL schemes are
// neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, LastPage{
		Groups: []Group{
			{Type: TypeLink{ID: 1, Name: "电影"}, Items: []Item{
				{ID: 1, Name: "第一集 <b>危险</b>", TypeID: 2, TypeName: "分类 <i>名</i>", Class: "标签 <x>,动作"},
				{ID: 2, Name: "第二集", Pic: "https://cdn.test/a.jpg?x=1&y=2", URL: "javascript:alert(1)"},
			}},
		},
		TopAds:    []Ad{{URL: "javascript:alert(1)", Image: "/ad/a.jpg", Text: "广告 <img onerror=1>"}},
		InsertAds: []Ad{{Image: "/ad/i.jpg", Text: "插播 <script>alert(1)</script>"}},
	})

	if strings.Contains(got, "<b>危险</b>") || strings.Contains(got, "<i>名</i>") || strings.Contains(got, "<x>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "分类 &lt;i&gt;名&lt;/i&gt;") {
		t.Errorf("escaped category name missing:\n%s", got)
	}
	if !strings.Contains(got, "&lt;x&gt;") {
		t.Errorf("escaped tag missing:\n%s", got)
	}
	if !strings.Contains(got, "广告 &lt;img onerror=1&gt;") {
		t.Errorf("escaped ad label missing:\n%s", got)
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

// TestRenderFlattenAndDedupe asserts groups flatten into a single list, deduping
// by non-zero id (first occurrence kept, id=0 entries never deduped).
func TestRenderFlattenAndDedupe(t *testing.T) {
	got := render(t, LastPage{
		Groups: []Group{
			{Items: []Item{{ID: 1, Name: "片一"}, {ID: 2, Name: "片二"}}},
			{Items: []Item{{ID: 1, Name: "片一重复"}, {ID: 3, Name: "片三"}}},
			{Items: []Item{{Name: "无ID甲"}, {Name: "无ID乙"}}},
		},
	})

	if !strings.Contains(got, `>片一<`) || !strings.Contains(got, `>片二<`) || !strings.Contains(got, `>片三<`) {
		t.Errorf("flattened items missing:\n%s", got)
	}
	if strings.Contains(got, `>片一重复<`) {
		t.Errorf("duplicate non-zero id was not deduped:\n%s", got)
	}
	if !strings.Contains(got, `>无ID甲<`) || !strings.Contains(got, `>无ID乙<`) {
		t.Errorf("id=0 entries must be kept (never deduped):\n%s", got)
	}
	if n := strings.Count(got, `class="lulu-latest-card"`); n != 5 {
		t.Errorf("expected 5 cards after dedupe, got %d:\n%s", n, got)
	}
}

// TestRenderPagination asserts the fixed 24-per-page paging, page clamp and the
// pager window/prev/next/summary/jump-input rendering.
func TestRenderPagination(t *testing.T) {
	items := make([]Item, 0, 60)
	for i := 1; i <= 60; i++ {
		items = append(items, Item{ID: int64(i), Name: "片" + strconv.Itoa(i)})
	}
	p := LastPage{Items: items, Page: 2}

	if got := p.TotalPages(); got != 3 {
		t.Errorf("TotalPages = %d, want 3", got)
	}
	if got := p.CurrentPage(); got != 2 {
		t.Errorf("CurrentPage = %d, want 2", got)
	}
	if got := len(p.PagedItems()); got != 24 {
		t.Errorf("PagedItems len = %d, want 24", got)
	}

	got := render(t, p)
	if !strings.Contains(got, `data-page="2" data-total="3"`) {
		t.Errorf("pager data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="?page=1"`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?page=3"`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-summary-cur">2</span>`) {
		t.Errorf("pager summary current missing:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-pg-2-3"`) {
		t.Errorf("pager jump input id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-pager-input`) {
		t.Errorf("pager jump input missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--jump" data-lulu-pager-jump>跳转</button>`) {
		t.Errorf("pager jump button missing:\n%s", got)
	}

	// Page 1 renders no prev link and a disabled prev button.
	got = render(t, LastPage{Items: items, Page: 1})
	if strings.Contains(got, `k-pager__btn--prev`) || strings.Contains(got, `lulu-browse__pager-btn--prev" href=`) {
		t.Errorf("page 1 must not render a prev link:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("page 1 must render a disabled prev button:\n%s", got)
	}

	// Out-of-range page clamps to the last page.
	if got := (LastPage{Items: items, Page: 99}).CurrentPage(); got != 3 {
		t.Errorf("CurrentPage clamp = %d, want 3", got)
	}
}

// TestRenderCardFields asserts name/pic/category/tags render server-side: pic
// falls back to pic_thumb then placeholder, the category badge resolves from
// category_names then type_name, and the class field splits into ≤3 tags.
func TestRenderCardFields(t *testing.T) {
	got := render(t, LastPage{
		Groups: []Group{
			{Items: []Item{
				{ID: 1, Name: "普通片", Pic: "/img/1.jpg", TypeID: 2, Class: "动作,冒险,热血,多余"},
				{ID: 2, NameFallback: "回退标题", TypeName: "分类名", PicThumb: "/thumb/2.jpg"},
				{ID: 3, Name: "无图片"},
			}},
		},
		CategoryNames: map[int64]string{2: "动作片"},
	})

	if !strings.Contains(got, `src="/img/1.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__category">动作片</span>`) {
		t.Errorf("category badge from category_names missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__tag">动作</span>`) {
		t.Errorf("tag 动作 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__tag">冒险</span>`) {
		t.Errorf("tag 冒险 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__tag">热血</span>`) {
		t.Errorf("tag 热血 missing:\n%s", got)
	}
	if strings.Contains(got, `<span class="lulu-latest-card__tag">多余</span>`) {
		t.Errorf("tags must be capped at 3:\n%s", got)
	}
	if !strings.Contains(got, `>回退标题<`) {
		t.Errorf("name_fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-latest-card__category">分类名</span>`) {
		t.Errorf("category badge from type_name missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic_thumb fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("poster placeholder missing:\n%s", got)
	}
}

// TestRenderCardLink asserts the card href resolution: explicit URL wins,
// series-type ids link to /series/:id, everything else to /play/:id/1/1.html,
// and a card with neither URL nor id falls back to "#".
func TestRenderCardLink(t *testing.T) {
	got := render(t, LastPage{
		SeriesTypeIDs: []int64{10},
		Groups: []Group{
			{Items: []Item{
				{ID: 1, Name: "普通"},
				{ID: 5, Name: "系列", TypeID: 10},
				{ID: 6, Name: "自定义", URL: "/custom/detail"},
				{Name: "无链接"},
			}},
		},
	})

	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("default play link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/series/5"`) {
		t.Errorf("series link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/custom/detail"`) {
		t.Errorf("explicit URL link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("no-link fallback missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an item-less page renders the server-side
// placeholder and no grid/pager, still without JavaScript. The demo carousel
// still renders (v11 last.twig renders it outside the items conditional).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, LastPage{SiteName: "噜噜站"})

	if !strings.Contains(got, `<div class="lulu-browse__empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__grid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-latest-card") {
		t.Errorf("empty page must not render cards:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if !strings.Contains(got, "banner-1.svg") {
		t.Errorf("demo carousel must still render on an empty page:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, LastPage{SiteName: "噜噜站", EmptyText: "暂无影片"})
	if !strings.Contains(got, `>暂无影片<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderCarousel asserts the top carousel renders demo fallback slides when
// there are no top ads, and the resolved top-ad slides when ads are supplied.
func TestRenderCarousel(t *testing.T) {
	got := render(t, LastPage{})

	for _, img := range []string{"banner-1.svg", "banner-2.svg", "banner-3.svg"} {
		if !strings.Contains(got, img) {
			t.Errorf("demo carousel slide %s missing:\n%s", img, got)
		}
	}
	if !strings.Contains(got, `class="lulu-browse__carousel-indicator lulu-browse__carousel-indicator--active vv-ad-carousel__indicator--active"`) {
		t.Errorf("first carousel indicator active marker missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="切换到第 1 条广告" aria-current="true"`) {
		t.Errorf("first carousel indicator aria missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="lulu-latest-adcard__img" src="/theme/lulu/asset/images/placeholder/banner-1.svg" alt="示例广告 1" loading="eager"`) {
		t.Errorf("first demo slide eager loading/alt missing:\n%s", got)
	}

	got = render(t, LastPage{
		TopAds: []Ad{{URL: "https://ad.test/a", Image: "/ad/a.jpg", Text: "广告A"}},
	})
	if !strings.Contains(got, `href="https://ad.test/a"`) {
		t.Errorf("top ad href missing:\n%s", got)
	}
	if !strings.Contains(got, `target="_blank" rel="noopener noreferrer sponsored" data-external-browser-link`) {
		t.Errorf("top ad external rel missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/ad/a.jpg"`) {
		t.Errorf("top ad image missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="切换到第 1 条广告"`) {
		t.Errorf("single top ad indicator missing:\n%s", got)
	}
	if strings.Contains(got, "banner-1.svg") {
		t.Errorf("demo slides must not render when top ads are present:\n%s", got)
	}

	// A banner ad without an image falls back to the demo slide image (lazy).
	got = render(t, LastPage{
		TopAds: []Ad{{Text: "无图广告"}},
	})
	if !strings.Contains(got, `alt="示例广告 1" loading="lazy"`) {
		t.Errorf("imageless top ad demo fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="无图广告"`) {
		t.Errorf("imageless top ad label missing:\n%s", got)
	}
}

// TestRenderInsertAds asserts icon1 ads are inserted after the 12th and 24th
// grid items only when they have an image.
func TestRenderInsertAds(t *testing.T) {
	items := make([]Item, 0, 24)
	for i := 1; i <= 24; i++ {
		items = append(items, Item{ID: int64(i), Name: "片" + strconv.Itoa(i)})
	}
	got := render(t, LastPage{
		Items:     items,
		InsertAds: []Ad{{Image: "/ad/i0.jpg", Text: "插播 <script>坏</script>"}, {Image: "/ad/i1.jpg", Text: "插播1"}},
	})

	if n := strings.Count(got, "lulu-browse__inserted-ad"); n != 2 {
		t.Errorf("expected 2 inserted ads, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `src="/ad/i0.jpg"`) || !strings.Contains(got, `src="/ad/i1.jpg"`) {
		t.Errorf("inserted ad images missing:\n%s", got)
	}
	if !strings.Contains(got, "插播 &lt;script&gt;坏&lt;/script&gt;") {
		t.Errorf("inserted ad label not escaped:\n%s", got)
	}
	if strings.Contains(got, "<script>坏</script>") {
		t.Errorf("raw inserted ad markup emitted:\n%s", got)
	}
	if n := strings.Count(got, `class="lulu-latest-card"`); n != 24 {
		t.Errorf("expected 24 cards, got %d:\n%s", n, got)
	}

	// Without an image the inserted ad is omitted.
	got = render(t, LastPage{Items: items, InsertAds: []Ad{{Text: "无图"}}})
	if strings.Contains(got, "lulu-browse__inserted-ad") {
		t.Errorf("imageless inserted ad must be omitted:\n%s", got)
	}
}

// TestItemAndAdHelpers locks the card and ad resolution helpers.
func TestItemAndAdHelpers(t *testing.T) {
	p := LastPage{SeriesTypeIDs: []int64{10}, CategoryNames: map[int64]string{2: "动作片"}}

	if got := p.CardName(Item{Name: "正名"}); got != "正名" {
		t.Errorf("CardName = %q, want 正名", got)
	}
	if got := p.CardName(Item{NameFallback: "回退"}); got != "回退" {
		t.Errorf("CardName fallback = %q, want 回退", got)
	}
	if got := p.CardPic(Item{Pic: "/a.jpg", PicThumb: "/t.jpg"}); got != "/a.jpg" {
		t.Errorf("CardPic = %q, want /a.jpg", got)
	}
	if got := p.CardPic(Item{PicThumb: "/t.jpg"}); got != "/t.jpg" {
		t.Errorf("CardPic fallback = %q, want /t.jpg", got)
	}
	if got := p.CardPicSrc(Item{Name: "片"}); got != PlaceholderPoster {
		t.Errorf("CardPicSrc placeholder = %q, want %q", got, PlaceholderPoster)
	}
	// v11 latest_video_card.twig checks `_pic != ''` only — no nopic sentinel.
	if got := p.CardPicSrc(Item{Name: "片", Pic: "nopic"}); got != "nopic" {
		t.Errorf("CardPicSrc non-empty pic = %q, want %q (no sentinel)", got, "nopic")
	}

	if got := p.CardHref(Item{ID: 7}); got != "/play/7/1/1.html" {
		t.Errorf("CardHref default = %q, want /play/7/1/1.html", got)
	}
	if got := p.CardHref(Item{ID: 7, TypeID: 10}); got != "/series/7" {
		t.Errorf("CardHref series = %q, want /series/7", got)
	}
	if got := p.CardHref(Item{ID: 7, URL: "/custom"}); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := p.CardHref(Item{}); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	if got := p.CardCategory(Item{TypeID: 2, TypeName: "忽略"}); got != "动作片" {
		t.Errorf("CardCategory map = %q, want 动作片", got)
	}
	if got := p.CardCategory(Item{TypeID: 3, TypeName: "类型名"}); got != "类型名" {
		t.Errorf("CardCategory fallback = %q, want 类型名", got)
	}
	if got := p.CardCategory(Item{}); got != "" {
		t.Errorf("CardCategory empty = %q, want empty", got)
	}

	if got := splitTags("动作, 冒险,动作，喜剧/热血|悬疑、惊悚 动作", 3); !reflect.DeepEqual(got, []string{"动作", "冒险", "喜剧"}) {
		t.Errorf("splitTags = %v, want [动作 冒险 喜剧]", got)
	}
	if got := splitTags("", 3); got != nil {
		t.Errorf("splitTags empty = %v, want nil", got)
	}

	if got := (Ad{URL: "/u", Link: "/l"}).Href(); got != "/u" {
		t.Errorf("Ad.Href url = %q, want /u", got)
	}
	if got := (Ad{Link: "/l"}).Href(); got != "/l" {
		t.Errorf("Ad.Href link = %q, want /l", got)
	}
	if got := (Ad{Text: "文案", Note: "备注"}).Label(); got != "文案" {
		t.Errorf("Ad.Label text = %q, want 文案", got)
	}
	if got := (Ad{Note: "备注"}).Label(); got != "备注" {
		t.Errorf("Ad.Label note = %q, want 备注", got)
	}
	if got := (Ad{}).Label(); got != DefaultAdLabel {
		t.Errorf("Ad.Label empty = %q, want %q", got, DefaultAdLabel)
	}
}

// TestPageHelpers locks the page-level defaults, pager window and doc title.
func TestPageHelpers(t *testing.T) {
	if got := (LastPage{SiteName: "噜噜站"}).DocTitle(); got != "最新视频 - 噜噜站" {
		t.Errorf("DocTitle with site = %q, want 最新视频 - 噜噜站", got)
	}
	if got := (LastPage{}).DocTitle(); got != "最新视频 - " {
		t.Errorf("DocTitle without site = %q, want 最新视频 -  (v11 keeps the separator)", got)
	}

	items := make([]Item, 0, 50)
	for i := 1; i <= 50; i++ {
		items = append(items, Item{ID: int64(i)})
	}
	p := LastPage{Items: items, Page: 1}
	if got := p.TotalPages(); got != 3 {
		t.Errorf("TotalPages = %d, want 3", got)
	}
	if got := p.PagerWindow(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("PagerWindow page1 = %v, want [1 2 3]", got)
	}
	if got := (LastPage{Items: items, Page: 2}).PagerWindow(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("PagerWindow page2 = %v, want [1 2 3]", got)
	}
	if got := p.PageURL(3); got != "?page=3" {
		t.Errorf("PageURL = %q, want ?page=3", got)
	}
	if got := p.PagerUID(); got != "lulu-pg-1-3" {
		t.Errorf("PagerUID = %q, want lulu-pg-1-3", got)
	}
	if !p.HasNext() || p.HasPrev() {
		t.Errorf("page1 HasNext/HasPrev wrong: next=%v prev=%v", p.HasNext(), p.HasPrev())
	}
	if got := p.NextPage(); got != 2 {
		t.Errorf("NextPage = %d, want 2", got)
	}
	if got := p.IndicatorNums(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("IndicatorNums (no ads) = %v, want [1 2 3]", got)
	}
	if got := (LastPage{TopAds: []Ad{{}, {}}}).IndicatorNums(); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("IndicatorNums (2 ads) = %v, want [1 2]", got)
	}
}

// TestLastPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a lossless round-trip.
func TestLastPageJSONContract(t *testing.T) {
	const wire = `{
	  "site_name":"噜噜站",
	  "keywords":"最新视频,最近更新",
	  "description":"噜噜站全站最新视频列表",
	  "canonical":"/vod/last",
	  "robots":"index,follow",
	  "lang":"zh-Hans",
	  "alternates":[{"lang":"zh-Hans","href":"/vod/last"}],
	  "groups":[{"type":{"id":1,"name":"电影","en":"movie"},"items":[{"id":1,"name":"片一","type_id":2,"type_name":"动作片","class":"动作,冒险"},{"id":2,"name":"片二","pic_thumb":"/t/2.jpg"}]}],
	  "category_names":{"2":"动作片"},
	  "series_type_ids":[10],
	  "top_ads":[{"url":"https://ad.test/a","image":"/ad/a.jpg","text":"广告A"}],
	  "insert_ads":[{"image":"/ad/i.jpg"}],
	  "page":2,
	  "per_page":24,
	  "empty_text":"暂无内容"
	}`

	var p LastPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "噜噜站" || p.Lang != "zh-Hans" || p.Page != 2 || p.PerPage != 24 {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if len(p.Groups) != 1 || p.Groups[0].Type.ID != 1 || p.Groups[0].Type.En != "movie" {
		t.Errorf("groups not decoded: %+v", p.Groups)
	}
	if len(p.Groups[0].Items) != 2 || p.Groups[0].Items[0].ID != 1 || p.Groups[0].Items[0].Class != "动作,冒险" {
		t.Errorf("items not decoded: %+v", p.Groups[0].Items)
	}
	if p.Groups[0].Items[1].PicThumb != "/t/2.jpg" {
		t.Errorf("pic_thumb not decoded: %+v", p.Groups[0].Items[1])
	}
	if p.CategoryNames[2] != "动作片" || len(p.SeriesTypeIDs) != 1 || p.SeriesTypeIDs[0] != 10 {
		t.Errorf("category_names/series_type_ids not decoded: %+v", p)
	}
	if len(p.TopAds) != 1 || p.TopAds[0].URL != "https://ad.test/a" || len(p.InsertAds) != 1 {
		t.Errorf("ads not decoded: %+v / %+v", p.TopAds, p.InsertAds)
	}
	if len(p.Alternates) != 1 || p.Alternates[0].Lang != "zh-Hans" {
		t.Errorf("alternates not decoded: %+v", p.Alternates)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"canonical"`, `"alternates"`,
		`"groups"`, `"type"`, `"items"`, `"pic_thumb"`, `"type_id"`,
		`"category_names"`, `"series_type_ids"`, `"top_ads"`, `"insert_ads"`,
		`"page"`, `"per_page"`, `"empty_text"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"LastPage"`, `"NameFallback"`, `"TypeName"`, `"CategoryNames"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back LastPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("last.html"), which is the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/lulu/html-vod-last-twig/*.html.
func TestTemplateName(t *testing.T) {
	if lastTmpl.Name() != "last.html" {
		t.Errorf("template base name = %q, want %q", lastTmpl.Name(), "last.html")
	}
	if lastTmpl.Lookup("last.html") == nil {
		t.Errorf("Lookup(%q) is nil", "last.html")
	}
	if lastTmpl.Lookup("insertad") == nil {
		t.Errorf("insertad sub-template missing")
	}
}
