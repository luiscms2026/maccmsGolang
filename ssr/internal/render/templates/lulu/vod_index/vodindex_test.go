package vodindex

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

// TestRenderVodIndexNoJSFirstScreen asserts the browse page is a standalone
// HTML document whose title, SEO metadata, back bar and page heading are
// served server-side, without any <script> dependency.
func TestRenderVodIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,剧集",
		Canonical:   "https://example.test/vod",
		Robots:      "index,follow",
		PageTitle:   "视频",
		Years:       []int{2026},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,剧集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/vod"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">视频</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link missing:\n%s", got)
	}
}

// TestRenderVodIndexEscapesContent asserts card titles/meta are escaped and
// unsafe URL schemes are neutralized by html/template's contextual filtering.
func TestRenderVodIndexEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		Items: []Card{
			{Title: "第一集 <b>危险</b>", URL: "/vod/1.html", Sub: "2026 · 大陆"},
			{Title: "第二集 & 续集", URL: "/vod/2?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in card title not escaped:\n%s", got)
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
}

// TestRenderVodIndexEmptyState asserts an itemless grid renders the
// server-side placeholder instead of an empty grid, still without JavaScript.
func TestRenderVodIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频", Years: []int{2026}})

	if !strings.Contains(got, `class="k-rail-empty"`) {
		t.Errorf("empty-grid placeholder container missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-grid placeholder text missing:\n%s", got)
	}
	if strings.Contains(got, "k-browse__grid") {
		t.Errorf("empty page must not render the card grid:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderVodIndexEmptyTextOverride asserts the custom empty text wins.
func TestRenderVodIndexEmptyTextOverride(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		EmptyText: "没有更多影片了",
	})

	if !strings.Contains(got, "没有更多影片了") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderVodIndexChannelsAndYears asserts the channel nav uses the
// pre-resolved href when present and falls back to Base?tid=ID otherwise, the
// filter chips always use ?tid=ID, and the year chips use ?year=.
func TestRenderVodIndexChannelsAndYears(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Channels: []Channel{
			{Name: "电影", Href: "/type/dianying", ID: 1},
			{Name: "剧集", ID: 2},
		},
		Years: []int{2026, 2025},
	})

	if !strings.Contains(got, `href="/type/dianying"`) {
		t.Errorf("channel nav pre-resolved href missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?tid=2"`) {
		t.Errorf("channel nav ?tid fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="筛选" data-k-filter>`) {
		t.Errorf("filter chips nav missing:\n%s", got)
	}
	// The filter chips always use ?tid=, even for channels with a resolved href.
	if !strings.Contains(got, `href="/vod?tid=1"`) {
		t.Errorf("filter chip ?tid=1 missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?year=2026"`) {
		t.Errorf("year chip 2026 missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?year=2025"`) {
		t.Errorf("year chip 2025 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-chips__label">年份</span>`) {
		t.Errorf("year chips label missing:\n%s", got)
	}
}

// TestRenderVodIndexChannelTruncation asserts only the first 16 channels are
// rendered (v11 children|slice(0, 16)).
func TestRenderVodIndexChannelTruncation(t *testing.T) {
	channels := make([]Channel, 20)
	for i := range channels {
		channels[i] = Channel{Name: "频道", ID: int64(i + 1)}
	}
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Channels:  channels,
		Years:     []int{2026},
	})

	if n := strings.Count(got, `class="k-browse-chans__item"`); n != 16 {
		t.Errorf("channel nav rendered %d entries, want 16:\n%s", n, got)
	}
	if strings.Contains(got, "?tid=17") {
		t.Errorf("channel beyond the 16-entry cap was rendered:\n%s", got)
	}
}

// TestRenderVodIndexPagination asserts the infinite-scroll metadata and the
// load-more hint appear only when total_pages > 1, with the default page/per-page.
func TestRenderVodIndexPagination(t *testing.T) {
	item := []Card{{Title: "第一集", URL: "/vod/1.html"}}

	t.Run("infinite-enabled", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			PageTitle:  "视频",
			Years:      []int{2026},
			Items:      item,
			Page:       1,
			TotalPages: 3,
			PerPage:    20,
		})

		if !strings.Contains(got, `data-k-infinite data-k-endpoint="/api/vods" data-k-page="1" data-k-total="3" data-k-perpage="20" data-k-kind="card"`) {
			t.Errorf("infinite-scroll metadata missing:\n%s", got)
		}
		if !strings.Contains(got, `data-k-inf-hint`) || !strings.Contains(got, "加载中…") {
			t.Errorf("load-more hint missing:\n%s", got)
		}
	})

	t.Run("infinite-disabled", func(t *testing.T) {
		got := render(t, Page{
			SiteName:   "噜噜视频",
			PageTitle:  "视频",
			Years:      []int{2026},
			Items:      item,
			Page:       1,
			TotalPages: 1,
		})

		if strings.Contains(got, "data-k-infinite") {
			t.Errorf("infinite metadata must be absent when total_pages <= 1:\n%s", got)
		}
		if strings.Contains(got, "data-k-inf-hint") || strings.Contains(got, "加载中…") {
			t.Errorf("load-more hint must be absent when total_pages <= 1:\n%s", got)
		}
	})
}

// TestRenderVodIndexCardPosterAndBadge asserts the card poster image, alt
// (always the card name) and badge render server-side with no JavaScript
// onerror fallback.
func TestRenderVodIndexCardPosterAndBadge(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		Items: []Card{
			{Title: "第一集", URL: "/vod/1.html", Pic: "/img/1.jpg", Badge: "HD"},
			{Title: "第二集", URL: "/vod/2.html", Pic: "/img/2.jpg"},
		},
	})

	if !strings.Contains(got, `<img class="k-lcard__img" src="/img/1.jpg" alt="第一集" loading="lazy" decoding="async">`) {
		t.Errorf("card poster img missing or alt wrong:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">HD</span>`) {
		t.Errorf("card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="第二集"`) {
		t.Errorf("card alt (name) missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "onerror") {
		t.Errorf("first screen must not rely on the JS onerror fallback:\n%s", got)
	}
}

// TestRenderVodIndexCardLinkFallback locks the v11 content_card.twig link
// derivation: resolved URL wins; otherwise id + type_id -> /series/:id for a
// series type else url_play(id,1,1) (/play/{id}/1/1.html); only a card with
// neither URL nor id falls back to "#".
func TestRenderVodIndexCardLinkFallback(t *testing.T) {
	t.Run("resolved-url-wins", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items:     []Card{{Title: "甲", URL: "/vod/99.html", ID: 99, TypeID: 7}},
		})
		if !strings.Contains(got, `href="/vod/99.html"`) {
			t.Errorf("resolved URL must win over id derivation:\n%s", got)
		}
		if strings.Contains(got, `href="/play/99/1/1.html"`) {
			t.Errorf("resolved URL must not be replaced by play link:\n%s", got)
		}
	})

	t.Run("series-type", func(t *testing.T) {
		got := render(t, Page{
			SiteName:      "噜噜视频",
			PageTitle:     "视频",
			Years:         []int{2026},
			SeriesTypeIDs: []int64{7},
			Items:         []Card{{Title: "连续剧", ID: 5, TypeID: 7}},
		})
		if !strings.Contains(got, `href="/series/5"`) {
			t.Errorf("series-type card must link to /series/:id:\n%s", got)
		}
	})

	t.Run("non-series-type", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items:     []Card{{Title: "电影", ID: 5, TypeID: 3}},
		})
		if !strings.Contains(got, `href="/play/5/1/1.html"`) {
			t.Errorf("non-series card must link to url_play(id,1,1):\n%s", got)
		}
	})

	t.Run("no-id-fallback-hash", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items:     []Card{{Title: "无链接"}},
		})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("card without URL or id must fall back to href=#:\n%s", got)
		}
	})
}

// TestRenderVodIndexCardPlaceholder asserts the v11 no-pic sentinels render the
// placeholder image (an <img> is always emitted) and a normal pic is emitted
// verbatim.
func TestRenderVodIndexCardPlaceholder(t *testing.T) {
	const ph = `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`

	t.Run("empty-pic", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items:     []Card{{Title: "无图", URL: "/vod/1.html"}},
		})
		if !strings.Contains(got, ph) {
			t.Errorf("empty pic must render the placeholder img:\n%s", got)
		}
	})

	t.Run("nopic-sentinel", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items: []Card{
				{Title: "a", Pic: "nopic.jpg"},
				{Title: "b", Pic: "no_pic.jpg"},
				{Title: "c", Pic: "[db:xx]"},
			},
		})
		if n := strings.Count(got, ph); n != 3 {
			t.Errorf("nopic sentinels must all render the placeholder, got %d:\n%s", n, got)
		}
	})

	t.Run("normal-pic", func(t *testing.T) {
		got := render(t, Page{
			SiteName:  "噜噜视频",
			PageTitle: "视频",
			Years:     []int{2026},
			Items:     []Card{{Title: "a", Pic: "/img/a.jpg"}},
		})
		if !strings.Contains(got, `src="/img/a.jpg"`) {
			t.Errorf("normal pic must be emitted:\n%s", got)
		}
		if strings.Contains(got, ph) {
			t.Errorf("normal pic must not render the placeholder:\n%s", got)
		}
	})
}

// TestRenderVodIndexCardNameSubFallback asserts name_fallback, pic_thumb and the
// year·area sub derivation (v11 content_card.twig _name/_pic/_sub).
func TestRenderVodIndexCardNameSubFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		Items: []Card{
			// name fallback + sub derived from year·area
			{NameFallback: "无名", PicThumb: "/img/thumb.jpg", Year: 2026, Area: "大陆"},
			// sub == name -> derived
			{Title: "同名", Sub: "同名", Year: 2025},
			// explicit sub distinct from name -> kept
			{Title: "有副标题", Sub: "第一季"},
		},
	})

	if !strings.Contains(got, `alt="无名"`) || !strings.Contains(got, `>无名</span>`) {
		t.Errorf("name_fallback must be used as name/alt:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/thumb.jpg"`) {
		t.Errorf("pic_thumb must be used when pic is empty:\n%s", got)
	}
	if !strings.Contains(got, "2026 · 大陆") {
		t.Errorf("year · area sub derivation missing:\n%s", got)
	}
	if !strings.Contains(got, ">2025</span>") {
		t.Errorf("sub==name must derive year:\n%s", got)
	}
	if !strings.Contains(got, "第一季") {
		t.Errorf("explicit distinct sub must be kept:\n%s", got)
	}
}

// TestRenderVodIndexCoverRatioStyle asserts the cover_ratio.style_attr aspect
// ratio is rendered on the poster when the card's type has a configured ratio.
func TestRenderVodIndexCoverRatioStyle(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		TypeCovers: []TypeCover{
			{TypeID: 3, W: 2, H: 3},
		},
		Items: []Card{
			{Title: "有比例", TypeID: 3},
			{Title: "无比例", TypeID: 9},
		},
	})

	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("poster cover ratio style missing:\n%s", got)
	}
	if strings.Count(got, `k-lcard__poster" style=`) != 1 {
		t.Errorf("only the card with a configured cover ratio may carry the style:\n%s", got)
	}
}

// TestRenderVodIndexMetadata asserts the v11 base.twig document-shell metadata
// (referrer, theme-color, favicon, hreflang alternates) renders, and the
// channel nav aria-label is the v11 i18n ais_filters value ("筛选").
func TestRenderVodIndexMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频",
		Years:     []int{2026},
		Favicon:   "/theme/lulu/asset/logo.png",
		Channels:  []Channel{{Name: "电影", ID: 1}},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/vod"},
			{Lang: "en", Href: "/en/vod"},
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
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod">`) {
		t.Errorf("alternate en missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="k-browse-chans" aria-label="筛选">`) {
		t.Errorf("channel nav aria-label must be the v11 ais_filters value 筛选:\n%s", got)
	}
}

// TestRenderVodIndexLiveTabbarSwitch locks the 直播 tabbar switch semantics
// (issue #2322): the entry appears when enabled (explicitly or by default) and
// disappears when disabled. The browse page has no active tab (v11 tab_active
// is empty), so no tab renders is-active.
func TestRenderVodIndexLiveTabbarSwitch(t *testing.T) {
	const liveHref = `href="/live" data-k-nav="live"`

	t.Run("default-nil-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频", Years: []int{2026}})
		if !strings.Contains(got, liveHref) {
			t.Errorf("default (nil) LiveEnabled must show the live tabbar entry:\n%s", got)
		}
		if !strings.Contains(got, "k-tabbar--live") {
			t.Errorf("default (nil) LiveEnabled must mark the tabbar k-tabbar--live:\n%s", got)
		}
		if strings.Contains(got, "is-active") {
			t.Errorf("browse page tabbar must have no active tab (v11 tab_active empty):\n%s", got)
		}
	})

	t.Run("explicit-true-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频", Years: []int{2026}, LiveEnabled: LiveOn()})
		if !strings.Contains(got, liveHref) {
			t.Errorf("LiveEnabled=true must show the live tabbar entry:\n%s", got)
		}
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频", Years: []int{2026}, LiveEnabled: LiveOff()})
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

// TestRenderVodIndexTabbarFaithful asserts the v11 bottom_tabbar labels
// (首页/直播/短视频/AI/小说/漫画) with a data-k-nav key and an icon span on
// every tab.
func TestRenderVodIndexTabbarFaithful(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频", Years: []int{2026}})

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
	if strings.Contains(got, "短剧") || strings.Contains(got, `>小说</small>`) {
		t.Errorf("tabbar must use v11 labels 短视频 / 小说/漫画, not 短剧 / 小说:\n%s", got)
	}
}

// TestDefaultYears asserts the v11 year range (current down to current-9).
func TestDefaultYears(t *testing.T) {
	got := defaultYears(2026)
	want := []int{2026, 2025, 2024, 2023, 2022, 2021, 2020, 2019, 2018, 2017}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("defaultYears(2026) = %v, want %v", got, want)
	}
}

// TestRenderVodIndexYearsDefault asserts an empty Years input renders the
// current-decade range (length 10, no duplicate).
func TestRenderVodIndexYearsDefault(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "视频"})
	if n := strings.Count(got, "?year="); n != 10 {
		t.Errorf("empty Years must render the 10-year default range, got %d year links:\n%s", n, got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu vod browse page: field names, and the resolved card link/name
// derivation inputs. It round-trips a fully-populated model.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "视频 - 噜噜视频",
		Description:   "全部视频",
		Keywords:      "电影,剧集",
		Canonical:     "https://example.test/vod",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		Favicon:       "/theme/lulu/asset/logo.png",
		Alternates:    []Alternate{{Lang: "en", Href: "/en/vod"}},
		PageTitle:     "视频",
		Base:          "/vod",
		Channels:      []Channel{{Name: "电影", Href: "/type/1", ID: 1}},
		Years:         []int{2026, 2025},
		SeriesTypeIDs: []int64{7},
		TypeCovers:    []TypeCover{{TypeID: 7, W: 2, H: 3}},
		Items: []Card{
			{Title: "第一集", URL: "/vod/1.html", ID: 1, TypeID: 7, Pic: "/img/1.jpg", Badge: "HD", Sub: "2026 · 大陆"},
		},
		Page:        1,
		TotalPages:  3,
		PerPage:     20,
		EmptyText:   "暂无内容",
		LiveEnabled: LiveOn(),
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"series_type_ids":[7]`,
		`"type_covers":[{"type_id":7,"w":2,"h":3}]`,
		`"id":1`,
		`"type_id":7`,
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
// omitted from the wire, decodes to nil, and still resolves to "shown" via
// LiveShown — the faithful translation of v11's live_enabled default of true.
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

// TestDocTitle locks the <title> composition rule (v11 block title).
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "视频", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "视频", SiteName: "噜噜视频"}, "视频 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "视频 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "视频"}, "视频"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestIsNoPic locks the v11 _is_nopic sentinel detection.
func TestIsNoPic(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"   ", true},
		{"[db:xx]", true},
		{"nopic", true},
		{"no_pic", true},
		{"nopic.jpg", true},
		{"no_pic.png", true},
		{"/img/nopic.jpg", true},
		{"/img/NO_PIC.JPG", true},
		{"https://x/nopic.webp?w=1", true},
		{"/img/a.jpg", false},
		{"https://x/b.webp", false},
	}
	for _, c := range cases {
		if got := isNoPic(c.in); got != c.want {
			t.Errorf("isNoPic(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
