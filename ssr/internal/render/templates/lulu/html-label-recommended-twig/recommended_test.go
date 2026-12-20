package recommendedtwig

import (
	"encoding/json"
	"reflect"
	"strconv"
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

// TestRenderRecommendedNoJSFirstScreen asserts the recommended first screen is
// a standalone HTML document whose title/SEO metadata, compact header (back/
// title/search/theme-toggle), top carousel, video-card grid (with ad slots),
// pager and popup ad section are served server-side, with no blocking or
// inline <script> (the page relies on the theme global JS pipeline, which this
// slice does not embed).
func TestRenderRecommendedNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `高分推荐 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "高分,推荐",
		Canonical:   "https://example.test/recommended",
		Robots:      "index,follow",
		PageTitle:   "高分推荐",
		Items: []Card{{
			ID:   1,
			Name: "第一集",
			URL:  "/vod/1.html",
		}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
		TopSlides:  []Ad{{Text: "广告一", Image: "/ad/1.jpg", URL: "https://example.test/ad1"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}

	// Title is escaped by html/template.
	const escaped = "高分推荐 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="高分,推荐">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/recommended"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}

	// Compact header: back link with chevronL icon, page title, search link,
	// theme-toggle button.
	if !strings.Contains(got, `class="lulu-rec__compact-btn is-back" href="/" aria-label="返回" title="返回"`) {
		t.Errorf("back button missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="lulu-rec__compact-title">高分推荐</strong>`) {
		t.Errorf("header title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-rec__compact-btn" href="/search" aria-label="搜索" title="搜索"`) {
		t.Errorf("search button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-theme-toggle aria-label="切换暗色主题" title="切换暗色主题"`) {
		t.Errorf("theme-toggle button missing:\n%s", got)
	}

	// Root wrapper carries the page id.
	if !strings.Contains(got, `<div class="lulu-recommended browse-page" data-lulu-page="recommended">`) {
		t.Errorf("page root wrapper missing:\n%s", got)
	}

	// Video card rendered server-side.
	if !strings.Contains(got, `class="vv-video-card" href="/vod/1.html"`) {
		t.Errorf("video card link missing:\n%s", got)
	}

	// Top carousel slide rendered server-side.
	if !strings.Contains(got, `class="vv-ad-carousel__slide" data-carousel-physical-index="0"`) {
		t.Errorf("carousel slide missing:\n%s", got)
	}

	// No script tag at all (theme global JS is out of scope).
	if strings.Contains(got, "<script") {
		t.Errorf("must not emit a <script> tag:\n%s", got)
	}

	// Popup ad section rendered.
	if !strings.Contains(got, `<section class="vv-ad-slot" data-slot-code="弹窗广告" data-size-preset="popup" data-aspect-ratio="0.75" aria-label="弹窗广告"></section>`) {
		t.Errorf("popup ad section missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card names, tags, category badges, areas,
// ad notes, page title and error text are escaped, and unsafe URL schemes are
// neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜 <视频> & \"站\"",
		PageTitle: `高分推荐 & "排行"`,
		Items: []Card{
			{
				ID:       1,
				Name:     `第一集 <script>alert(1)</script>`,
				TypeName: `<电影> & "剧"`,
				Tags:     []string{`<b>恶意</b>`, `&符号`},
				URL:      "/vod/1.html",
			},
			{
				ID:   2,
				Name: "第二集 & 续集",
				URL:  "/vod/2?x=1&y=2",
			},
			{
				ID:   3,
				Name: "危险协议",
				URL:  "javascript:alert(1)",
			},
		},
		TopSlides:  []Ad{{Text: `广告 <b>位</b>`, Image: "/ad/1.jpg", URL: "https://example.test/ad"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("embedded script payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in card name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in card href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// Category badge (from type_name) must be escaped.
	if strings.Contains(got, `<电影> & "剧"`) {
		t.Errorf("category badge was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;电影&gt; &amp; &#34;剧&#34;`) {
		t.Errorf("escaped category badge missing:\n%s", got)
	}
	// Tag text must be escaped.
	if strings.Contains(got, `<b>恶意</b>`) {
		t.Errorf("tag payload was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&lt;b&gt;恶意&lt;/b&gt;`) {
		t.Errorf("escaped tag text missing:\n%s", got)
	}
	// Ad note must be escaped.
	if strings.Contains(got, `广告 <b>位</b>`) {
		t.Errorf("ad note was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `广告 &lt;b&gt;位&lt;/b&gt;`) {
		t.Errorf("escaped ad note missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless recommended page renders the
// server-side empty state (v11 trend_empty) and neither the grid nor the pager.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "高分推荐",
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})

	if !strings.Contains(got, `<div class="lulu-rec__empty">暂无排行内容</div>`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "vv-video-list__items") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
}

// TestRenderEmptyTextOverride asserts a custom empty text is used.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无推荐数据"})
	if !strings.Contains(got, `>暂无推荐数据<`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderErrorState asserts the error state suppresses all normal content,
// carries role=alert and escapes the error message.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "高分推荐",
		Error:     `上游 <服务> "不可用"`,
		Items:     []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must carry role=alert:\n%s", got)
	}
	if !strings.Contains(got, "页面加载失败") {
		t.Errorf("error title missing:\n%s", got)
	}
	if !strings.Contains(got, `上游 &lt;服务&gt; &#34;不可用&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "vv-video-card") {
		t.Errorf("error state must suppress the card grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-rec__compact") {
		t.Errorf("error state must suppress the header:\n%s", got)
	}
}

// TestRenderCardDisplayNameFallback locks the v11 _name chain: name → vod_name
// → title → empty.
func TestRenderCardDisplayNameFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "原名", URL: "/vod/1.html"},
			{ID: 2, VodName: "别名", URL: "/vod/2.html"},
			{ID: 3, AltTitle: "标题名", URL: "/vod/3.html"},
			{ID: 4, URL: "/vod/4.html"},
		},
	})

	if !strings.Contains(got, `>原名<`) {
		t.Errorf("name fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `>别名<`) {
		t.Errorf("vod_name fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `>标题名<`) {
		t.Errorf("title fallback missing:\n%s", got)
	}
}

// TestRenderCardPosterFallback locks the v11 _pic chain: pic → vod_pic →
// pic_thumb → placeholder.
func TestRenderCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "a", Pic: "/img/1.jpg", URL: "/vod/1.html"},
			{ID: 2, Name: "b", VodPic: "/img/2.jpg", URL: "/vod/2.html"},
			{ID: 3, Name: "c", PicThumb: "/img/3_t.jpg", URL: "/vod/3.html"},
			{ID: 4, Name: "d", URL: "/vod/4.html"},
		},
	})

	for _, want := range []string{"/img/1.jpg", "/img/2.jpg", "/img/3_t.jpg"} {
		if !strings.Contains(got, `src="`+want+`"`) {
			t.Errorf("poster %s missing:\n%s", want, got)
		}
	}
	if n := strings.Count(got, PlaceholderPoster); n != 1 {
		t.Errorf("placeholder poster count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderCardCategoryFallback locks the v11 _cat chain: type_name → type →
// first class token (no trim) → area → none.
func TestRenderCardCategoryFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "a", TypeName: "电影", URL: "/vod/1.html"},
			{ID: 2, Name: "b", Type: "电视剧", URL: "/vod/2.html"},
			{ID: 3, Name: "c", Class: "动作,犯罪", URL: "/vod/3.html"},
			{ID: 4, Name: "d", Class: ",犯罪", Area: "美国", URL: "/vod/4.html"},
			{ID: 5, Name: "e", URL: "/vod/5.html"},
		},
	})

	for _, want := range []string{"电影", "电视剧", "动作", "美国"} {
		if !strings.Contains(got, `<span class="vv-video-card__category">`+want+`</span>`) {
			t.Errorf("category badge %s missing:\n%s", want, got)
		}
	}
	// The fifth card has no category source → no badge.
	if n := strings.Count(got, `<span class="vv-video-card__category">`); n != 4 {
		t.Errorf("category badge count = %d, want 4:\n%s", n, got)
	}
}

// TestRenderCardTagPipeline locks the v11 _tags pipeline: pre-resolved tags
// (sliced to 2), else class tokens (trimmed, non-empty, sliced to 2), else
// [area, year] (non-empty/non-zero, sliced to 2); no default fallback.
func TestRenderCardTagPipeline(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{ID: 1, Name: "a", URL: "/vod/1.html", Tags: []string{"独家", "自制", "第三个"}},
			{ID: 2, Name: "b", URL: "/vod/2.html", Class: "动作, 犯罪, 悬疑"},
			{ID: 3, Name: "c", URL: "/vod/3.html", Area: "美国", Year: 2024},
			{ID: 4, Name: "d", URL: "/vod/4.html"},
		},
	})

	// Item 1: tags sliced to 2.
	for _, want := range []string{"独家", "自制"} {
		if !strings.Contains(got, `<span class="vv-video-card__tag">`+want+`</span>`) {
			t.Errorf("tag %s missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, `>第三个<`) {
		t.Errorf("tag beyond the first 2 must not render:\n%s", got)
	}
	// Item 2: class tokens trimmed/sliced to 2.
	for _, want := range []string{"动作", "犯罪"} {
		if !strings.Contains(got, `<span class="vv-video-card__tag">`+want+`</span>`) {
			t.Errorf("class token %s missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, `>悬疑<`) {
		t.Errorf("class token beyond the first 2 must not render:\n%s", got)
	}
	// Item 3: [area, year].
	if !strings.Contains(got, `<span class="vv-video-card__tag">美国</span>`) ||
		!strings.Contains(got, `<span class="vv-video-card__tag">2024</span>`) {
		t.Errorf("[area, year] tags missing:\n%s", got)
	}
	// Item 4: no tags → no vv-video-card__tags wrapper.
	if n := strings.Count(got, `<span class="vv-video-card__tags">`); n != 3 {
		t.Errorf("tag wrapper count = %d, want 3:\n%s", n, got)
	}
}

// TestRenderCardHrefFallback locks the v11 _href chain: href, then url, then
// /series/{id} for series types, then /play/{id}/1/1.html, then "#".
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		SeriesTypeIDs: []int64{7},
		Items: []Card{
			{ID: 9, Name: "有href", Href: "/custom"},
			{ID: 10, Name: "有url", URL: "/vod/10.html"},
			{ID: 42, Name: "普通播放"},
			{ID: 43, Name: "剧集", TypeID: 7},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `class="vv-video-card" href="/custom"`) {
		t.Errorf("href must win:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card" href="/vod/10.html"`) {
		t.Errorf("url must win over id:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card" href="/play/42/1/1.html"`) {
		t.Errorf("id-based play link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card" href="/series/43"`) {
		t.Errorf("series-type id-based link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card" href="#"`) {
		t.Errorf("no-url-no-id card must fall back to #:\n%s", got)
	}
}

// TestRenderAdInsertion locks the v11 grid-ad insertion: a slot renders after
// every 4th card, cycling through InsertAds, and a placeholder slot renders
// when no grid ads are configured.
func TestRenderAdInsertion(t *testing.T) {
	items := make([]Card, 20)
	for i := range items {
		items[i] = Card{ID: int64(i + 1), Name: "片", URL: "/vod/" + strconv.Itoa(i+1) + ".html"}
	}
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Items:     items,
		InsertAds: []Ad{{URL: "https://example.test/ad", Image: "/ad/1.jpg", Text: "广告位"}},
	})

	// 20 items → 5 ad slots (after items 4/8/12/16/20), all cycled to the
	// single configured ad.
	if n := strings.Count(got, "browse-page__inserted-ad"); n != 5 {
		t.Errorf("inserted ad slot count = %d, want 5:\n%s", n, got)
	}
	if !strings.Contains(got, `<strong class="vv-ad-card__title">广告位</strong>`) {
		t.Errorf("inserted ad title missing:\n%s", got)
	}
	// Layout index of the first inserted ad slot (after item index 3):
	// _layout_ad = 3 + 0 + 1 = 4.
	if !strings.Contains(got, `data-layout-index="4"`) {
		t.Errorf("inserted ad layout index missing:\n%s", got)
	}

	// No ads configured → the slot still renders as lulu-rec__ad-ph placeholder.
	noAds := render(t, Page{SiteName: "噜噜视频", Items: items[:10]})
	if !strings.Contains(noAds, `lulu-rec__ad-ph`) {
		t.Errorf("no-ad page must render placeholder ad slots:\n%s", noAds)
	}
	if n := strings.Count(noAds, "lulu-rec__ad-ph"); n != 2 {
		t.Errorf("placeholder ad slot count = %d, want 2:\n%s", n, noAds)
	}
	if strings.Contains(noAds, "vv-ad-card__action\" href=") {
		t.Errorf("no-ad page must not render a real ad link:\n%s", noAds)
	}
}

// TestRenderTopSlideshow locks the top carousel: slides render when configured,
// the placeholder renders otherwise.
func TestRenderTopSlideshow(t *testing.T) {
	withSlides := render(t, Page{
		SiteName:  "噜噜视频",
		TopSlides: []Ad{{Text: "广告一", Image: "/ad/1.jpg", URL: "https://example.test/ad1"}},
	})
	if !strings.Contains(withSlides, `class="vv-ad-carousel" aria-roledescription="carousel"`) {
		t.Errorf("carousel missing:\n%s", withSlides)
	}
	if !strings.Contains(withSlides, `class="vv-ad-card__action" href="https://example.test/ad1"`) {
		t.Errorf("slide link missing:\n%s", withSlides)
	}
	if !strings.Contains(withSlides, `target="_blank" rel="noopener noreferrer sponsored"`) {
		t.Errorf("external slide rel/target missing:\n%s", withSlides)
	}
	// Empty image slide renders the --empty placeholder variant.
	emptyImg := render(t, Page{
		SiteName:  "噜噜视频",
		TopSlides: []Ad{{Text: "广告二"}},
	})
	if !strings.Contains(emptyImg, `vv-image vv-image--empty vv-ad-card__image`) {
		t.Errorf("empty-image slide must use --empty variant:\n%s", emptyImg)
	}

	noSlides := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(noSlides, `<div class="lulu-rec__slideshow-ph" aria-hidden="true">`) {
		t.Errorf("no-slides placeholder missing:\n%s", noSlides)
	}
	if strings.Contains(noSlides, "vv-ad-carousel") {
		t.Errorf("no-slides page must not render the carousel:\n%s", noSlides)
	}
}

// TestRenderPagerWindowAndBoundaries locks the browse_pager mac_paging branch:
// prev/next links use "{PageBase}?page=N", the window renders with leading/
// trailing "1"/"total" + ellipsis, the jump input renders, and prev/next are
// disabled at the boundaries.
func TestRenderPagerWindowAndBoundaries(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 5, TotalPages: 10},
	})

	// prev/next resolve against page_base.
	if !strings.Contains(got, `href="/recommended?page=4"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/recommended?page=6"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	// Window [3..7] with leading "1 …" and trailing "… 10".
	for _, want := range []string{
		`href="/recommended?page=1">1</a>`,
		`href="/recommended?page=3">3</a>`,
		`href="/recommended?page=7">7</a>`,
		`href="/recommended?page=10">10</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager link %s missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
	if n := strings.Count(got, `lulu-browse__pager-ellipsis`); n != 2 {
		t.Errorf("ellipsis count = %d, want 2:\n%s", n, got)
	}
	// pager data attributes + url template + jump input.
	if !strings.Contains(got, `data-page="5" data-total="10"`) {
		t.Errorf("pager data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/recommended?page=PAGELINK"`) {
		t.Errorf("pager url template missing:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-pg-5-10"`) {
		t.Errorf("pager jump input id missing:\n%s", got)
	}

	first := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("first page prev must be disabled:\n%s", first)
	}
	last := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{ID: 1, Name: "x", URL: "/vod/1.html"}},
		Pagination: Pagination{Page: 3, TotalPages: 3},
	})
	if !strings.Contains(last, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
		t.Errorf("last page next must be disabled:\n%s", last)
	}
}

// TestRenderDocumentTitleFallback locks the <title> composition: explicit Title
// wins, then PageTitle - SiteName, then PageTitle alone.
func TestRenderDocumentTitleFallback(t *testing.T) {
	explicit := render(t, Page{SiteName: "噜噜视频", PageTitle: "高分推荐", Title: "自定义标题"})
	if !strings.Contains(explicit, "<title>自定义标题</title>") {
		t.Errorf("explicit title missing:\n%s", explicit)
	}
	composed := render(t, Page{SiteName: "噜噜视频", PageTitle: "高分推荐"})
	if !strings.Contains(composed, "<title>高分推荐 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", composed)
	}
	bare := render(t, Page{})
	if !strings.Contains(bare, "<title>高分推荐</title>") {
		t.Errorf("bare title missing:\n%s", bare)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu recommended page: round-trips and carries the id/vod_id/
// type_id/href/url/pic/vod_pic/pic_thumb/type_name/class/area/year/tags and
// series_type_ids fields used by the fallbacks.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "高分推荐 - 噜噜视频",
		Description:   "示例描述",
		Keywords:      "高分推荐",
		Canonical:     "https://example.test/recommended",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		PageTitle:     "高分推荐",
		SeriesTypeIDs: []int64{7},
		Items: []Card{{
			ID:       42,
			VodID:    42,
			TypeID:   7,
			Name:     "第一集",
			VodName:  "第一集别名",
			AltTitle: "第一集标题",
			Pic:      "/img/1.jpg",
			VodPic:   "/img/1_v.jpg",
			PicThumb: "/img/1_t.jpg",
			TypeName: "电影",
			Class:    "动作,犯罪",
			Area:     "美国",
			Year:     2024,
			Tags:     []string{"美国", "2024"},
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 40, TotalPages: 2},
		PageBase:   "/recommended",
		TopSlides:  []Ad{{URL: "https://example.test/ad", Image: "/ad/1.jpg", Text: "广告"}},
		InsertAds:  []Ad{{URL: "https://example.test/ad", Image: "/ad/1.jpg", Text: "广告位"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"title":"高分推荐 - 噜噜视频"`,
		`"canonical":"https://example.test/recommended"`,
		`"series_type_ids":[7]`,
		`"id":42`,
		`"vod_id":42`,
		`"type_id":7`,
		`"pic_thumb":"/img/1_t.jpg"`,
		`"type_name":"电影"`,
		`"class":"动作,犯罪"`,
		`"year":2024`,
		`"tags":["美国","2024"]`,
		`"per_page":20`,
		`"total":40`,
		`"total_pages":2`,
		`"page_base":"/recommended"`,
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

// TestPagerWindowAlgorithm locks the v11 pageParam window (pageSize=1, half=5),
// including the v11 tail quirk (6 numbers when past page total-5).
func TestPagerWindowAlgorithm(t *testing.T) {
	cases := []struct {
		page, total int
		want        []int
	}{
		{1, 1, nil},
		{1, 3, []int{1, 2, 3}},
		{1, 10, []int{1, 2, 3, 4, 5}},
		{2, 10, []int{1, 2, 3, 4, 5}},
		{3, 10, []int{1, 2, 3, 4, 5}},
		{4, 10, []int{2, 3, 4, 5, 6}},
		{5, 10, []int{3, 4, 5, 6, 7}},
		{6, 10, []int{5, 6, 7, 8, 9, 10}}, // v11 tail quirk: 6 numbers
		{7, 10, []int{5, 6, 7, 8, 9, 10}},
		{10, 10, []int{5, 6, 7, 8, 9, 10}},
	}
	for _, c := range cases {
		got := (Page{Pagination: Pagination{Page: c.page, TotalPages: c.total}}).PagerNums()
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("PagerNums(page=%d,total=%d) = %v, want %v", c.page, c.total, got, c.want)
		}
	}
}
