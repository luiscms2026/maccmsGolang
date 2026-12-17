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

// TestRenderLiveNoJSFirstScreen asserts the live list page is a standalone
// HTML document whose title, SEO metadata, listing header, category filter and
// card grid are served server-side, without any <script> dependency.
func TestRenderLiveNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <直播> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "直播,频道",
		Canonical:   "https://example.test/live",
		Robots:      "index,follow",
		CateID:      1,
		Categories:  []Category{{ID: 1, Name: "新闻"}},
		Pagination:  Pagination{Page: 1, PerPage: PerPage, Total: 1, TotalPages: 1},
		Items:       []Item{{ID: 1, Name: "第一频道", Hits: 123456, HitsDay: 9876}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;直播&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="直播,频道">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/live"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, "热门直播") {
		t.Errorf("listing heading 热门直播 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="live-page__category-btn is-active"`) {
		t.Errorf("active category button missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-video-card live-page__card"`) {
		t.Errorf("live card missing:\n%s", got)
	}
	if !strings.Contains(got, `class="live-page__result-summary"`) {
		t.Errorf("result summary missing:\n%s", got)
	}
}

// TestRenderLiveEscapesContent asserts channel/category/ad labels are escaped
// and unsafe URL schemes are neutralized by html/template's contextual
// filtering.
func TestRenderLiveEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		CateID:     1,
		Categories: []Category{{ID: 1, Name: "新闻 & 财经"}},
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 2, TotalPages: 1},
		Items: []Item{
			{ID: 1, Name: "第一直播 <b>危险</b>", URL: "/live/1?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
		IconAds: []AdRow{{URL: "https://ad.test/1", Text: `推广 <img onerror=1>`, Image: "https://ad.test/1.jpg"}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded channel markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一直播 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped channel name missing:\n%s", got)
	}
	if !strings.Contains(got, "新闻 &amp; 财经") {
		t.Errorf("ampersand in category name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in channel href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if strings.Contains(got, "<img onerror=1>") {
		t.Errorf("embedded ad label markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "推广 &lt;img onerror=1&gt;") {
		t.Errorf("escaped ad label missing:\n%s", got)
	}
}

// TestRenderLiveEmptyState asserts an itemless page renders the server-side
// placeholder (live-page__missing + 暂无直播频道) and no list, still without
// JavaScript.
func TestRenderLiveEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `class="live-page__missing"`) {
		t.Errorf("empty-state placeholder container missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无直播频道") {
		t.Errorf("empty-state placeholder text missing:\n%s", got)
	}
	if strings.Contains(got, "vv-video-list__items") {
		t.Errorf("empty page must not render the list:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	// Empty database still renders the 0 个直播间 count and page 1 summary.
	if !strings.Contains(got, "0 个直播间") {
		t.Errorf("empty page count missing:\n%s", got)
	}
	if !strings.Contains(got, "第 1 页 · 本页 0 个直播间") {
		t.Errorf("empty page summary missing:\n%s", got)
	}
}

// TestRenderLiveCategoryFilter locks the v11 category filter: each category
// links to {base}?cate_id={id}, the active one is marked is-active with
// aria-pressed=true, and a category-less page renders the 全部 fallback.
func TestRenderLiveCategoryFilter(t *testing.T) {
	t.Run("with-categories", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			CateID:     2,
			Categories: []Category{{ID: 1, Name: "新闻"}, {ID: 2, Name: "体育"}, {ID: 3, Name: "游戏"}},
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 1},
		})
		if !strings.Contains(got, `href="/live?cate_id=1"`) {
			t.Errorf("category 1 link missing:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=3"`) {
			t.Errorf("category 3 link missing:\n%s", got)
		}
		if !strings.Contains(got, `class="live-page__category-btn is-active"`) ||
			!strings.Contains(got, `href="/live?cate_id=2"`) {
			t.Errorf("active category 2 link missing:\n%s", got)
		}
		if !strings.Contains(got, `aria-pressed="true"`) {
			t.Errorf("active category aria-pressed missing:\n%s", got)
		}
		if n := strings.Count(got, "is-active"); n != 1 {
			t.Errorf("is-active rendered %d times, want 1:\n%s", n, got)
		}
	})

	t.Run("no-categories", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, `class="live-page__category-btn is-active" aria-pressed="true">全部</span>`) {
			t.Errorf("no-category 全部 fallback missing:\n%s", got)
		}
	})
}

// TestRenderLiveCardFields asserts the 在线/热度 counters, the placeholder
// cover for a no-pic channel, the eager/lazy loading split and the card link
// derivation.
func TestRenderLiveCardFields(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 3, TotalPages: 1},
		Items: []Item{
			{ID: 1, Name: "有图频道", Pic: "https://cdn.test/1.jpg", Hits: 123456, HitsDay: 9876},
			{ID: 2, Name: "无图频道", Hits: 9999, HitsDay: 42},
			{ID: 3, Name: "占位图频道", Pic: "[db:nopic]", Hits: 15000, HitsDay: 0},
		},
	})

	if !strings.Contains(got, "9876 在线") {
		t.Errorf("audience counter missing:\n%s", got)
	}
	if !strings.Contains(got, "热度 12.3万") {
		t.Errorf("heat text (12.3万) missing:\n%s", got)
	}
	if !strings.Contains(got, "热度 9999") {
		t.Errorf("raw heat text (9999) missing:\n%s", got)
	}
	if !strings.Contains(got, "热度 1.5万") {
		t.Errorf("heat text (1.5万) missing:\n%s", got)
	}
	if !strings.Contains(got, "42 在线") {
		t.Errorf("second audience counter missing:\n%s", got)
	}
	if !strings.Contains(got, "0 在线") {
		t.Errorf("zero audience counter missing:\n%s", got)
	}
	// Placeholder for no-pic channels.
	if !strings.Contains(got, `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("no-pic placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://cdn.test/1.jpg"`) {
		t.Errorf("resolved pic missing:\n%s", got)
	}
	// First 4 cards eager, the rest lazy.
	if !strings.Contains(got, `loading="eager"`) {
		t.Errorf("eager loading missing:\n%s", got)
	}
	if !strings.Contains(got, `loading="lazy"`) {
		t.Errorf("lazy loading missing:\n%s", got)
	}
	if !strings.Contains(got, `data-state="empty"`) {
		t.Errorf("empty data-state missing:\n%s", got)
	}
	if !strings.Contains(got, `data-state="loaded"`) {
		t.Errorf("loaded data-state missing:\n%s", got)
	}
	// Card links fall back to the v11 factory url_rule.live /live/{id}.html.
	if !strings.Contains(got, `href="/live/1.html"`) {
		t.Errorf("card link fallback /live/1.html missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/3.html"`) {
		t.Errorf("card link fallback /live/3.html missing:\n%s", got)
	}
}

// TestRenderLiveLinkDerivation locks the card link rule: a pre-resolved URL
// wins; otherwise an id links to the factory-default /live/{id}.html; neither
// falls back to "#".
func TestRenderLiveLinkDerivation(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 3, TotalPages: 1},
		Items: []Item{
			{ID: 9, Name: "预解析", URL: "/pre/live-9.html"},
			{ID: 10, Name: "派生"},
			{Name: "无链接"},
		},
	})
	if !strings.Contains(got, `href="/pre/live-9.html"`) {
		t.Errorf("pre-resolved URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/10.html"`) {
		t.Errorf("id-derived link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("no-id-no-url fallback # missing:\n%s", got)
	}
}

// TestRenderLivePager asserts the server-rendered pager (prev/next + the v11
// mac_paging half=5 window with 1/…/total gaps) appears only when
// total_pages > 1 and keeps the selected cate_id in every link.
func TestRenderLivePager(t *testing.T) {
	t.Run("single-page-no-pager", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			CateID:     1,
			Categories: []Category{{ID: 1, Name: "新闻"}},
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 5, TotalPages: 1},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if strings.Contains(got, "lulu-browse__pager") {
			t.Errorf("single page must not render the pager:\n%s", got)
		}
	})

	t.Run("first-page-window-with-cate", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			CateID:     1,
			Categories: []Category{{ID: 1, Name: "新闻"}},
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 480, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
			t.Errorf("page 1 must render a disabled prev button:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=2"`) {
			t.Errorf("page 1 must render a next link with cate_id:\n%s", got)
		}
		if !strings.Contains(got, `data-page-url="/live?cate_id=1&amp;page=PAGELINK"`) {
			t.Errorf("pager nav must carry the v11 data-page-url:\n%s", got)
		}
		if !strings.Contains(got, `data-page-sp="-"`) {
			t.Errorf("pager nav must carry data-page-sp=\"-\":\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=5">5</a>`) {
			t.Errorf("page 1 window must reach page 5:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=10">10</a>`) {
			t.Errorf("page 1 must render the trailing page-10 link:\n%s", got)
		}
	})

	t.Run("middle-page-window", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			CateID:     1,
			Categories: []Category{{ID: 1, Name: "新闻"}},
			Pagination: Pagination{Page: 5, PerPage: PerPage, Total: 480, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=4"`) {
			t.Errorf("prev link to page 4 missing:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=6"`) {
			t.Errorf("next link to page 6 missing:\n%s", got)
		}
		if !strings.Contains(got, `class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
			t.Errorf("current page must be marked is-on with aria-current:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?cate_id=1&amp;page=1">1</a>`) || !strings.Contains(got, `href="/live?cate_id=1&amp;page=10">10</a>`) {
			t.Errorf("first/last page links with ellipsis gaps missing:\n%s", got)
		}
	})

	t.Run("no-cate-pager", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 2, PerPage: PerPage, Total: 480, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `href="/live?page=1"`) {
			t.Errorf("no-cate pager must drop the cate_id prefix:\n%s", got)
		}
		if strings.Contains(got, "cate_id=") {
			t.Errorf("no-cate pager must not emit cate_id:\n%s", got)
		}
		if !strings.Contains(got, `data-page-url="/live?page=PAGELINK"`) {
			t.Errorf("no-cate data-page-url missing:\n%s", got)
		}
	})

	t.Run("last-page-next-disabled", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			Pagination: Pagination{Page: 10, PerPage: PerPage, Total: 480, TotalPages: 10},
			Items:      []Item{{ID: 1, Name: "a"}},
		})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
			t.Errorf("last page must render a disabled next button:\n%s", got)
		}
		if !strings.Contains(got, `href="/live?page=9"`) {
			t.Errorf("last page must render a prev link to page 9:\n%s", got)
		}
	})
}

// TestRenderLivePagerClampsOvershoot locks the v11 browse_pager.twig
// `_cur > _total → _cur = _total` clamp: an out-of-range ?page=N request
// renders the last page (summary 3/3, input value 3, no next, prev to 2).
func TestRenderLivePagerClampsOvershoot(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		CateID:     1,
		Categories: []Category{{ID: 1, Name: "新闻"}},
		Pagination: Pagination{Page: 99, PerPage: PerPage, Total: 144, TotalPages: 3},
		Items:      []Item{{ID: 1, Name: "a"}},
	})

	if !strings.Contains(got, `href="/live?cate_id=1&amp;page=2"`) {
		t.Errorf("overshoot prev link to page 2 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
		t.Errorf("overshoot must render a disabled next button:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-summary-cur">3</span>`) {
		t.Errorf("overshoot summary cur must be clamped to 3:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-pg-3-3"`) {
		t.Errorf("overshoot jump input id must be lulu-pg-3-3:\n%s", got)
	}
	if !strings.Contains(got, `value="3"`) {
		t.Errorf("overshoot jump input value must be clamped to 3:\n%s", got)
	}
	if !strings.Contains(got, `data-page="3"`) || !strings.Contains(got, `data-total="3"`) {
		t.Errorf("overshoot pager data-page/data-total must be clamped:\n%s", got)
	}
	if strings.Contains(got, "99") {
		t.Errorf("raw out-of-range page must not leak into the markup:\n%s", got)
	}
}

// TestRenderLivePagerJumpMarkup asserts the v11 browse_pager.twig jump
// input/button render as server-side markup (static, not JS-dependent).
func TestRenderLivePagerJumpMarkup(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		CateID:     3,
		Categories: []Category{{ID: 3, Name: "游戏"}},
		Pagination: Pagination{Page: 2, PerPage: PerPage, Total: 144, TotalPages: 3},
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
}

// TestRenderLiveAds locks the v11 theme_ads.twig / ad_slot_rows behaviour: the
// promo grid falls back to six placeholders when there are no icon ads, icon
// ads render when present, the floating pair uses the first two icon ads (or
// two placeholders), and the banner1 slot renders the footer strip.
func TestRenderLiveAds(t *testing.T) {
	t.Run("no-ads-placeholders", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, `class="live-page__promo-item is-placeholder"`) {
			t.Errorf("promo placeholder items missing:\n%s", got)
		}
		for _, poster := range []string{"poster-2.svg", "poster-3.svg", "poster-4.svg", "poster-5.svg", "poster-6.svg", "poster-7.svg"} {
			if !strings.Contains(got, "images/placeholder/"+poster) {
				t.Errorf("promo placeholder %s missing:\n%s", poster, got)
			}
		}
		if !strings.Contains(got, `class="floating-ad-pair__item is-left"`) || !strings.Contains(got, `class="floating-ad-pair__item is-right"`) {
			t.Errorf("floating ad pair placeholders missing:\n%s", got)
		}
		if strings.Contains(got, "k-ads-all") {
			t.Errorf("empty top-ads slot must not render:\n%s", got)
		}
		if strings.Contains(got, "k-ads-banner1") {
			t.Errorf("empty banner slot must not render:\n%s", got)
		}
	})

	t.Run("with-ads", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			TopAdsHTML: `<div class="top">顶层广告</div>`,
			IconAds:    []AdRow{{URL: "https://ad.test/1", Text: "图标一", Image: "https://ad.test/1.jpg"}},
			BannerAds:  []AdRow{{URL: "https://ad.test/b", Note: "横幅", Image: "https://ad.test/b.jpg"}},
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 1},
		})
		if !strings.Contains(got, `class="k-ads-all"`) || !strings.Contains(got, "顶层广告") {
			t.Errorf("top ads slot missing:\n%s", got)
		}
		if !strings.Contains(got, `class="k-ads-banner1"`) || !strings.Contains(got, "横幅") {
			t.Errorf("banner ads slot missing:\n%s", got)
		}
		if !strings.Contains(got, `class="live-page__promo-item"`) || !strings.Contains(got, "图标一") {
			t.Errorf("icon ad promo item missing:\n%s", got)
		}
		// One icon ad → left real ad + right placeholder.
		if !strings.Contains(got, `class="floating-ad-pair__item is-left"`) || !strings.Contains(got, `class="floating-ad-pair__item is-right"`) {
			t.Errorf("floating ad pair missing:\n%s", got)
		}
		if n := strings.Count(got, "floating-ad-pair__item"); n != 2 {
			t.Errorf("one icon ad must render exactly two floating items, got %d:\n%s", n, got)
		}
	})

	t.Run("two-icon-ads", func(t *testing.T) {
		got := render(t, Page{
			SiteName: "噜噜视频",
			IconAds: []AdRow{
				{URL: "https://a.test/1", Text: "左", Image: "https://a.test/1.jpg"},
				{URL: "https://a.test/2", Text: "右", Image: "https://a.test/2.jpg"},
				{URL: "https://a.test/3", Text: "三", Image: "https://a.test/3.jpg"},
			},
			Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 1},
		})
		// The promo grid renders every icon ad (v11 `for ad in _icons`), but the
		// floating pair is capped at the first two (v11 `_float_ads|slice(0, 2)`).
		if n := strings.Count(got, `class="live-page__promo-item"`); n != 3 {
			t.Errorf("promo grid must render all 3 icon ads, got %d:\n%s", n, got)
		}
		if !strings.Contains(got, "https://a.test/3.jpg") {
			t.Errorf("third icon ad must still appear in the promo grid:\n%s", got)
		}
		if n := strings.Count(got, `floating-ad-pair__item`); n != 2 {
			t.Errorf("floating pair must be capped at 2 items, got %d:\n%s", n, got)
		}
		if !strings.Contains(got, "https://a.test/1.jpg") || !strings.Contains(got, "https://a.test/2.jpg") {
			t.Errorf("first two icon ads must render:\n%s", got)
		}
	})
}

// TestRenderLiveBannerPicture locks the v11 theme_ads.twig banner1 /
// ThemeAdsService::rowHtml behaviour: the banner title/alt use row.note (not
// row.text), a differing mobile image produces a <picture> with a mobile
// source, and a validated height drives the inline style.
func TestRenderLiveBannerPicture(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		BannerAds: []AdRow{{
			URL:         "https://ad.test/b",
			Note:        "横幅广告",
			Image:       "https://ad.test/b.jpg",
			ImageMobile: "https://ad.test/b-m.jpg",
			Height:      "300px",
		}},
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 1},
	})

	if !strings.Contains(got, `title="横幅广告"`) {
		t.Errorf("banner title must use row.note:\n%s", got)
	}
	if !strings.Contains(got, `alt="横幅广告"`) {
		t.Errorf("banner alt must use row.note:\n%s", got)
	}
	if !strings.Contains(got, `<picture><source media="(max-width: 640px)" srcset="https://ad.test/b-m.jpg">`) {
		t.Errorf("banner <picture> mobile source missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://ad.test/b.jpg"`) {
		t.Errorf("banner desktop img missing:\n%s", got)
	}
	if !strings.Contains(got, `style="width:100%;height:300px;object-fit:cover;display:block;"`) {
		t.Errorf("banner height style missing:\n%s", got)
	}

	// Invalid height falls back to height:auto; same image renders no <picture>.
	got2 := render(t, Page{
		SiteName: "噜噜视频",
		BannerAds: []AdRow{{
			Note:   "无移动图",
			Image:  "https://ad.test/x.jpg",
			Height: "junk;background:url(x)",
		}},
		Pagination: Pagination{Page: 1, PerPage: PerPage, Total: 0, TotalPages: 1},
	})
	if strings.Contains(got2, "<picture>") {
		t.Errorf("same-image banner must not render a <picture>:\n%s", got2)
	}
	if !strings.Contains(got2, `style="width:100%;height:auto;object-fit:cover;display:block;"`) {
		t.Errorf("invalid banner height must fall back to height:auto:\n%s", got2)
	}
	if strings.Contains(got2, "junk") {
		t.Errorf("invalid banner height must not leak into the style:\n%s", got2)
	}
}

// TestRenderLiveMetadata asserts the v11 base.twig document-shell metadata
// (favicon, hreflang alternate) renders. live is single-language: the API
// supplies at most one alternate (the default language), and the renderer
// passes it through verbatim — it does not invent extra-language alternates.
func TestRenderLiveMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Favicon:  "/theme/lulu/asset/logo.png",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/live"},
		},
	})

	if !strings.Contains(got, `<link rel="icon" href="/theme/lulu/asset/logo.png">`) {
		t.Errorf("favicon link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/live">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	// No alternate when none is supplied.
	got2 := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got2, `rel="alternate"`) {
		t.Errorf("no-alternate page must not emit an alternate:\n%s", got2)
	}
}

// TestRenderLiveLangPrefixedBase asserts a lang-prefixed base flows into every
// category/pager link but NOT the channel detail link — v11 url_live(id)
// always produces the factory /live/{id}.html shape regardless of the route's
// lang prefix.
func TestRenderLiveLangPrefixedBase(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Lang:       "en",
		Base:       "/en/live",
		CateID:     1,
		Categories: []Category{{ID: 1, Name: "News"}},
		Pagination: Pagination{Page: 2, PerPage: PerPage, Total: 96, TotalPages: 2},
		Items:      []Item{{ID: 7, Name: "Ch-7"}},
	})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("lang-prefixed document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/en/live?cate_id=1"`) {
		t.Errorf("lang-prefixed category link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/7.html"`) {
		t.Errorf("card detail link must be the factory /live/7.html (not lang-prefixed):\n%s", got)
	}
	if strings.Contains(got, `href="/en/live/7`) {
		t.Errorf("card detail link must not be lang-prefixed:\n%s", got)
	}
	if !strings.Contains(got, `href="/en/live?cate_id=1&amp;page=1"`) {
		t.Errorf("lang-prefixed pager link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/en/live?cate_id=1&amp;page=PAGELINK"`) {
		t.Errorf("lang-prefixed data-page-url missing:\n%s", got)
	}
}

// TestDocTitle locks the <title> composition rule (v11 "{pt_live} - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{SiteName: "噜噜视频"}, "直播 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{}, "直播 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestHeatText locks the v11 heat formatting: hits ≥ 10000 → "{hits/10000 保留
// 1位小数}万" rounded half-up (PHP number_format), else the raw count. 12500 →
// "1.3万" (not Go banker's "1.2万").
func TestHeatText(t *testing.T) {
	cases := []struct {
		hits uint32
		want string
	}{
		{0, "0"},
		{9999, "9999"},
		{10000, "1.0万"},
		{12499, "1.2万"},
		{12500, "1.3万"}, // half-up, not banker's rounding
		{15000, "1.5万"},
		{19999, "2.0万"},
		{123456, "12.3万"},
		{100000, "10.0万"},
		{4294967295, "429496.7万"},
	}
	for _, c := range cases {
		if got := heatText(c.hits); got != c.want {
			t.Errorf("heatText(%d) = %q, want %q", c.hits, got, c.want)
		}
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
		{
			name:   "overshoot-clamped",
			p:      Pagination{Page: 99, TotalPages: 3},
			window: []int{1, 2, 3},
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

// TestPaginationHelpers locks prev/next clamping, the has-pages gate and the
// out-of-range page clamp.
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
	if got := p.CurPage(); got != 5 {
		t.Errorf("CurPage = %d, want 5", got)
	}
	if got := p.TotalPage(); got != 10 {
		t.Errorf("Total = %d, want 10", got)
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

	// Out-of-range page clamps to the last page, matching browse_pager.twig.
	over := Pagination{Page: 99, TotalPages: 3}
	if over.CurPage() != 3 {
		t.Errorf("overshoot CurPage = %d, want 3", over.CurPage())
	}
	if over.PrevPage() != 2 {
		t.Errorf("overshoot PrevPage = %d, want 2", over.PrevPage())
	}
	if over.NextPage() != 3 {
		t.Errorf("overshoot NextPage = %d, want 3", over.NextPage())
	}
	if over.TotalPage() != 3 {
		t.Errorf("overshoot Total = %d, want 3", over.TotalPage())
	}
}

// TestDefaultLiveURL locks the v11 factory url_rule.live shape /live/{id}.html.
func TestDefaultLiveURL(t *testing.T) {
	if got := DefaultLiveURL(7); got != "/live/7.html" {
		t.Errorf("DefaultLiveURL(7) = %q, want /live/7.html", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must
// produce for the lulu live list page.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "直播 - 噜噜视频",
		Description: "全部直播频道",
		Canonical:   "https://example.test/live",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Base:        "/live",
		CateID:      1,
		Categories:  []Category{{ID: 1, Name: "新闻", En: "news", Pic: "/pic/1.jpg"}},
		Items: []Item{{
			ID: 7, CateID: 1, Name: "频道七", Sub: "副题", En: "ch7", Pic: "/pic/7.jpg",
			Blurb: "简介", Hits: 123456, HitsDay: 9876, HitsWeek: 77, HitsMonth: 88,
			UpdatedAt: "2026-12-17 10:00:00", URL: "/live/7.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 48, Total: 480, TotalPages: 10},
		TopAdsHTML: `<div>ad</div>`,
		IconAds: []AdRow{{
			URL: "https://ad.test/1", Text: "图标", Note: "备注",
			Image: "https://ad.test/1.jpg", ImageMobile: "https://ad.test/1-m.jpg", Height: "200px",
		}},
		BannerAds: []AdRow{{URL: "https://ad.test/2", Note: "横幅", Image: "https://ad.test/2.jpg"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"直播 - 噜噜视频"`,
		`"canonical":"https://example.test/live"`,
		`"base":"/live"`,
		`"cate_id":1`,
		`"name":"新闻"`,
		`"en":"news"`,
		`"pic":"/pic/1.jpg"`,
		`"id":7`,
		`"name":"频道七"`,
		`"sub":"副题"`,
		`"blurb":"简介"`,
		`"hits":123456`,
		`"hits_day":9876`,
		`"hits_week":77`,
		`"hits_month":88`,
		`"updated_at":"2026-12-17 10:00:00"`,
		`"url":"/live/7.html"`,
		`"page":1`,
		`"per_page":48`,
		`"total":480`,
		`"total_pages":10`,
		`"top_ads_html":"\u003cdiv\u003ead\u003c/div\u003e"`,
		`"icon_ads"`,
		`"banner_ads"`,
		`"image_mobile":"https://ad.test/1-m.jpg"`,
		`"height":"200px"`,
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

// TestFloatAds locks the v11 floating-ad slice(0, 2) cap.
func TestFloatAds(t *testing.T) {
	one := Page{IconAds: []AdRow{{URL: "u1"}}}
	if got := one.FloatAds(); len(got) != 1 {
		t.Errorf("FloatAds len = %d, want 1", len(got))
	}
	three := Page{IconAds: []AdRow{{URL: "u1"}, {URL: "u2"}, {URL: "u3"}}}
	if got := three.FloatAds(); len(got) != 2 || got[0].URL != "u1" || got[1].URL != "u2" {
		t.Errorf("FloatAds = %+v, want first two", got)
	}
	if got := (Page{}).FloatAds(); got != nil {
		t.Errorf("FloatAds empty = %+v, want nil", got)
	}
}

// TestIconLabel locks the v11 icon1 label chain (text → note → 推广位).
func TestIconLabel(t *testing.T) {
	p := Page{}
	cases := []struct {
		name string
		a    AdRow
		want string
	}{
		{"text", AdRow{Text: "标题"}, "标题"},
		{"note-fallback", AdRow{Note: "备注"}, "备注"},
		{"slot-fallback", AdRow{}, "推广位"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.IconLabel(c.a); got != c.want {
				t.Errorf("IconLabel() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestBannerNote locks the v11 banner1 caption (note → 广告, never row.text).
func TestBannerNote(t *testing.T) {
	p := Page{}
	if got := p.BannerNote(AdRow{Note: "备注", Text: "忽略"}); got != "备注" {
		t.Errorf("BannerNote() = %q, want 备注", got)
	}
	if got := p.BannerNote(AdRow{Text: "忽略"}); got != "广告" {
		t.Errorf("BannerNote(empty) = %q, want 广告", got)
	}
}

// TestBannerPictureHelpers locks the v11 rowHtml pc/mobile source resolution.
func TestBannerPictureHelpers(t *testing.T) {
	p := Page{}
	both := AdRow{Image: "pc.jpg", ImageMobile: "m.jpg"}
	if !p.BannerUsesPicture(both) {
		t.Errorf("BannerUsesPicture(Image != ImageMobile) = false, want true")
	}
	if got := p.BannerImgSrc(both); got != "pc.jpg" {
		t.Errorf("BannerImgSrc = %q, want pc.jpg", got)
	}
	if got := p.BannerMobileSrc(both); got != "m.jpg" {
		t.Errorf("BannerMobileSrc = %q, want m.jpg", got)
	}

	mobileOnly := AdRow{ImageMobile: "m.jpg"}
	if p.BannerUsesPicture(mobileOnly) {
		t.Errorf("BannerUsesPicture(mobile-only) = true, want false")
	}
	if got := p.BannerImgSrc(mobileOnly); got != "m.jpg" {
		t.Errorf("BannerImgSrc(mobile-only) = %q, want m.jpg", got)
	}

	same := AdRow{Image: "pc.jpg", ImageMobile: "pc.jpg"}
	if p.BannerUsesPicture(same) {
		t.Errorf("BannerUsesPicture(same) = true, want false")
	}
}
