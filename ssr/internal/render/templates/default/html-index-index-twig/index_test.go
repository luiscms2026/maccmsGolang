package homeindex

import (
	"encoding/json"
	"html/template"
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

// stripJSONIslands removes the v11 `application/json` data islands so the
// no-JS assertions can prove that no *executable* script remains.
func stripJSONIslands(s string) string {
	out := s
	for {
		start := strings.Index(out, `<script type="application/json"`)
		if start < 0 {
			return out
		}
		end := strings.Index(out[start:], `</script>`)
		if end < 0 {
			return out
		}
		out = out[:start] + out[start+end+len(`</script>`):]
	}
}

// assertNoExecutableScript fails when the rendered output carries any script
// element other than the application/json data islands.
func assertNoExecutableScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "<script src") {
		t.Errorf("first screen must not load external scripts:\n%s", got)
	}
	remainder := stripJSONIslands(got)
	if strings.Contains(remainder, "<script") {
		t.Errorf("first screen must not contain executable <script>:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe javascript: URL emitted verbatim:\n%s", got)
	}
}

func sampleVodSlide() BannerSlide {
	return BannerSlide{
		Kind:  "vod",
		ID:    1,
		Name:  "第一集",
		Score: "8.5",
		Sub:   "剧情简介",
		Pic:   "/pic/1.jpg",
		Href:  "/play/1/1/1.html",
	}
}

func sampleAdSlide() BannerSlide {
	return BannerSlide{
		Kind:  "ad",
		URL:   "https://ad.example/x",
		Note:  "推广位",
		Image: "/pic/ad.jpg",
		Text:  "广告文案",
	}
}

// TestRenderHomeNoJSFirstScreen locks the default theme homepage first screen:
// a standalone document whose title/keywords/description/canonical are
// server-rendered and escaped, with no executable <script>, the v11 body class
// home-index-body and the v11 html lang.
func TestRenderHomeNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <影片> "标题" & 更多`,
		Keywords:    "关键词",
		Description: "首页描述",
		Canonical:   "https://example.test/",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoExecutableScript(t, got)
	if !strings.Contains(got, `<body class="home-index-body">`) {
		t.Errorf("v11 body class home-index-body missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}

	const escapedTitle = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 更多"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="关键词">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="首页描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderHomeTitleFallback locks the v11 title rule: seo_ai.index_name wins,
// otherwise the title falls back to site.name.
func TestRenderHomeTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "默认站", Title: "SEO标题"}).TitleOr(); got != "SEO标题" {
		t.Errorf("TitleOr(explicit) = %q, want SEO标题", got)
	}
	if got := (Page{SiteName: "默认站"}).TitleOr(); got != "默认站" {
		t.Errorf("TitleOr(fallback) = %q, want 默认站", got)
	}
	if got := (Page{}).TitleOr(); got != "" {
		t.Errorf("TitleOr(empty) = %q, want empty", got)
	}
}

// TestRenderHomeLangFallback locks the html lang fallback chain:
// Lang → DefaultLang → zh-Hans.
func TestRenderHomeLangFallback(t *testing.T) {
	cases := []struct {
		name string
		in   Page
		want string
	}{
		{"lang", Page{Lang: "en"}, "en"},
		{"default-lang", Page{DefaultLang: "ja"}, "ja"},
		{"factory", Page{}, "zh-Hans"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.LangOr(); got != tc.want {
				t.Errorf("LangOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRenderHomeAlternates locks the hreflang alternate links (v11
// page.alternates) and the data-lang-routed hook.
func TestRenderHomeAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Lang:     "en",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/"},
			{Lang: "en", Href: "/en/"},
		},
	})

	if !strings.Contains(got, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-routed html tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/">`) {
		t.Errorf("non-default-language alternate missing:\n%s", got)
	}
}

// TestRenderHomeBanner locks the server-rendered banner: interleaved vod and
// ad slides with the v11 banstem class names, the play/fav actions, the score
// default and escaped names, all without JavaScript.
func TestRenderHomeBanner(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Banner: Banner{
			Enabled: true,
			MS:      "small",
			StylePC: "1",
			StyleH5: "2",
			BGPic:   "/pic/bg.jpg",
			Slides:  []BannerSlide{sampleVodSlide(), sampleAdSlide()},
		},
	})

	assertNoExecutableScript(t, got)
	if !strings.Contains(got, `class="banstem hot_banner banner_ms_small banstem-style-pc-1 banstem-style-h5-2"`) {
		t.Errorf("banner shell classes missing:\n%s", got)
	}
	if !strings.Contains(got, `id="jsHomeBannerList"`) {
		t.Errorf("banner list hook missing:\n%s", got)
	}
	// Vod slide.
	if !strings.Contains(got, `class="banstem_full_link" href="/play/1/1/1.html"`) {
		t.Errorf("vod slide full link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="banstem_title">第一集</h2>`) {
		t.Errorf("vod slide title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="banstem_score_num">8.5</span>`) {
		t.Errorf("vod slide score missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_vod_bofang">播放</span>`) {
		t.Errorf("vod slide play action missing:\n%s", got)
	}
	// Ad slide.
	if !strings.Contains(got, `class="balist_item swiper-slide balist_item_ad"`) {
		t.Errorf("ad slide class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_ads_gg" class="banstem_ad_badge">广告</span>`) {
		t.Errorf("ad badge missing:\n%s", got)
	}
	if !strings.Contains(got, `target="_blank" rel="nofollow noopener"`) {
		t.Errorf("ad link rel/target missing:\n%s", got)
	}
	// Swiper arrows are neutralized to no-op anchors in the no-JS slice.
	if !strings.Contains(got, `<a class="swiper-button-prev" href="#">`) ||
		!strings.Contains(got, `<a class="swiper-button-next" href="#">`) {
		t.Errorf("neutralized swiper arrows missing:\n%s", got)
	}
}

// TestRenderHomeBannerScoreDefault locks the v11 score default and the numeric
// comparison: empty, "0", "0.0" and "-1" all render 7.0; a positive numeric
// score renders verbatim.
func TestRenderHomeBannerScoreDefault(t *testing.T) {
	for _, in := range []string{"", "0", "0.0", "-1"} {
		if got := (BannerSlide{Kind: "vod", Score: in}).ScoreOr(); got != "7.0" {
			t.Errorf("ScoreOr(%q) = %q, want 7.0", in, got)
		}
	}
	if got := (BannerSlide{Kind: "vod", Score: "8.5"}).ScoreOr(); got != "8.5" {
		t.Errorf("ScoreOr(8.5) = %q, want 8.5", got)
	}
	if got := (BannerSlide{Kind: "vod", Score: "0.5"}).ScoreOr(); got != "0.5" {
		t.Errorf("ScoreOr(0.5) = %q, want 0.5", got)
	}
}

// TestRenderHomeBannerDescFallback locks the v11 description chain:
// sub → remarks → 暂无简介 (with data-lang), using Twig non-empty-string
// truthiness (a whitespace-only sub is truthy).
func TestRenderHomeBannerDescFallback(t *testing.T) {
	cases := []struct {
		name string
		in   BannerSlide
		want string
	}{
		{"sub", BannerSlide{Kind: "vod", Sub: "副标题", Remarks: "备注"}, "副标题"},
		{"remarks", BannerSlide{Kind: "vod", Remarks: "备注"}, "备注"},
		{"none", BannerSlide{Kind: "vod"}, "暂无简介"},
		{"whitespace-sub", BannerSlide{Kind: "vod", Sub: " "}, " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.DescOr(); got != tc.want {
				t.Errorf("DescOr() = %q, want %q", got, tc.want)
			}
		})
	}
	if got := (BannerSlide{Kind: "vod"}).DescLang(); got != "no_string_vod_jj" {
		t.Errorf("DescLang(empty) = %q, want no_string_vod_jj", got)
	}
	if got := (BannerSlide{Kind: "vod", Sub: "副标题"}).DescLang(); got != "" {
		t.Errorf("DescLang(sub) = %q, want empty", got)
	}
	if got := (BannerSlide{Kind: "vod", Sub: " "}).DescLang(); got != "" {
		t.Errorf("DescLang(whitespace sub) = %q, want empty (whitespace is truthy)", got)
	}
}

// TestRenderHomeHotVod locks the 热门推荐 block: the first tab heading, the
// poster-card rail (with num_N class, hover overlay, fav button and the
// data-lang 暂无 subtitle), the text rail and the additional category tabs, all
// server-rendered and escaped, without JavaScript.
func TestRenderHomeHotVod(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		HotVod: HotVod{
			Enabled: true,
			Tabs: []HotVodTab{
				{ID: 7, Name: "电影"},
				{ID: 8, Name: "电视剧"},
			},
			FocusVods: []FocusVod{
				{ID: 1, Name: "焦点片", Remarks: "更新至10集", Pic: "/pic/f.jpg", IsEnd: true},
			},
			FocusTextVods: []FocusTextVod{
				{ID: 2, Name: "文字条目", Date: "12-20", Remarks: "全20集"},
			},
		},
	})

	assertNoExecutableScript(t, got)
	if !strings.Contains(got, `id="latest-focus"`) {
		t.Errorf("hot-vod block id missing:\n%s", got)
	}
	if !strings.Contains(got, `<span style="margin: 0;" data-lang="string_hot_tj">热门推荐</span>`) {
		t.Errorf("default hot-vod tab heading missing:\n%s", got)
	}
	// Additional tabs: first additional tab is latest2 (v11 loop.index + 1).
	if !strings.Contains(got, `id="latest2"`) || !strings.Contains(got, `id="latest3"`) {
		t.Errorf("additional tab ids missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_hot_dy">热门</span> 电影`) {
		t.Errorf("additional tab label missing:\n%s", got)
	}
	// Poster card: num_0 class, hover overlay and fav button.
	if !strings.Contains(got, `<li class="vodlist_item num_0">`) {
		t.Errorf("focus poster num_0 class missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="vod_info vod_info_wrap show-pc" data-num="num_0"`) {
		t.Errorf("focus poster hover overlay missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac_ulog vod_fav" data-type="2" data-mid="1"`) {
		t.Errorf("focus poster fav button missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">更新至10集</span>`) {
		t.Errorf("focus poster remarks missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mac_badge_serial mac_badge_end"><span data-lang="string_vod_close">已完结</span></span>`) {
		t.Errorf("focus poster end badge missing:\n%s", got)
	}
	// Text rail.
	if !strings.Contains(got, `<span>12-20.</span>`) {
		t.Errorf("focus text date missing:\n%s", got)
	}
	if !strings.Contains(got, `>文字条目</a>/ 全20集`) {
		t.Errorf("focus text item missing:\n%s", got)
	}
}

// TestRenderHomeHotVodEmptySub locks the v11 empty-subtitle placeholder: when
// sub and remarks are both empty the vodlist_sub renders a
// `data-lang="string_type_no_data"` 暂无 span.
func TestRenderHomeHotVodEmptySub(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		HotVod: HotVod{
			Enabled:   true,
			FocusVods: []FocusVod{{ID: 1, Name: "无副标题"}},
		},
	})

	if !strings.Contains(got, `<span data-lang="string_type_no_data">暂无</span>`) {
		t.Errorf("empty-subtitle data-lang placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="vodlist_sub">`) {
		t.Errorf("vodlist_sub missing:\n%s", got)
	}
}

// TestRenderHomeHotVodBadgeToggle locks the v11 theme('badge').serial_btn
// toggle: an explicit false hides the serial badge; nil (default) shows it.
func TestRenderHomeHotVodBadgeToggle(t *testing.T) {
	off := false
	got := render(t, Page{
		SiteName: "默认站",
		HotVod: HotVod{
			Enabled:     true,
			SerialBadge: &off,
			FocusVods:   []FocusVod{{ID: 1, Name: "无角标"}},
		},
	})
	if strings.Contains(got, "mac_badge_bottom_right") {
		t.Errorf("serial badge rendered despite serial_btn=false:\n%s", got)
	}

	gotOn := render(t, Page{
		SiteName: "默认站",
		HotVod: HotVod{
			Enabled:   true,
			FocusVods: []FocusVod{{ID: 1, Name: "有角标"}},
		},
	})
	if !strings.Contains(gotOn, "mac_badge_bottom_right") {
		t.Errorf("serial badge missing under the default serial_btn=true:\n%s", gotOn)
	}
}

// TestRenderHomeTopicSection locks the v11 topic_list section: the
// #js-home-topic-list hook with data-start="0" and 5 two-line skeleton cards,
// plus the topic-cards application/json data island.
func TestRenderHomeTopicSection(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Sections: []Section{{
			Kind: SectionTopic,
			TopicCards: []TopicCard{
				{TopicID: 3, Title: "专题A", Sub: "副题"},
				{TopicID: 4, Title: `专题"B"`, Sub: "x"},
			},
		}},
	})

	if !strings.Contains(got, `id="js-home-topic-list" data-section="home-topic" data-api-action="topic/get_recommend" data-num="5" data-start="0"`) {
		t.Errorf("topic list hook missing:\n%s", got)
	}
	if strings.Count(got, `<li class="home-skeleton-card">`) != 5 {
		t.Errorf("topic skeleton count = %d, want 5:\n%s",
			strings.Count(got, `<li class="home-skeleton-card">`), got)
	}
	if !strings.Contains(got, `<script type="application/json" id="js-home-topic-cards-json">`) {
		t.Errorf("topic cards JSON island missing:\n%s", got)
	}
	// The JSON must round-trip and escape hostile content.
	var cards []TopicCard
	idx := strings.Index(got, `id="js-home-topic-cards-json">`)
	if idx < 0 {
		t.Fatalf("no JSON island")
	}
	payload := got[idx+len(`id="js-home-topic-cards-json">`):]
	end := strings.Index(payload, `</script>`)
	if end < 0 {
		t.Fatalf("unterminated JSON island")
	}
	if err := json.Unmarshal([]byte(payload[:end]), &cards); err != nil {
		t.Fatalf("topic JSON island is not valid JSON: %v\npayload=%q", err, payload[:end])
	}
	if len(cards) != 2 || cards[0].TopicID != 3 || cards[1].Title != `专题"B"` {
		t.Errorf("topic JSON round-trip mismatch: %+v", cards)
	}
	// Executable scripts must still be absent (the JSON island is data).
	assertNoExecutableScript(t, got)
}

// TestRenderHomeVodLatestSection locks the v11 vod_latest section: a single
// #js-home-type-sections wrapper carrying data-section/action, one block per
// category with the home-icon10 default icon and 最新 prefix.
func TestRenderHomeVodLatestSection(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Sections: []Section{{
			Kind: SectionVodLatest,
			Cats: []VodLatestCat{
				{ID: 7, Name: "电影", MoreHref: "/type/dianying", Num: 4},
				{ID: 8, Name: "电视剧", MoreHref: "/type/dianshiju", Num: 6},
			},
		}},
	})

	if strings.Count(got, `id="js-home-type-sections" data-section="home-types" data-api-action="vod/get_latest_by_type"`) != 1 {
		t.Errorf("single #js-home-type-sections wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `id="js-home-type-block-0"`) || !strings.Contains(got, `id="js-home-type-block-1"`) {
		t.Errorf("per-category block ids missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2><span data-lang="string_zuixin">最新</span><span>电影</span></h2>`) {
		t.Errorf("vod category heading missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/default/images/la/home-icon10.png"`) {
		t.Errorf("vod default light icon missing:\n%s", got)
	}
	if !strings.Contains(got, `data-type-id="7" data-num="4"`) {
		t.Errorf("first category data hooks missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/dianying" class="pc_more">`) {
		t.Errorf("category more link missing:\n%s", got)
	}
	// 4 + 6 = 10 three-line skeleton cards.
	if strings.Count(got, `<li class="home-skeleton-card">`) != 10 {
		t.Errorf("vod skeleton count = %d, want 10:\n%s",
			strings.Count(got, `<li class="home-skeleton-card">`), got)
	}
}

// TestRenderHomeVodLatestNumZero locks the v11 hnum=0 quirk: vod_latest hnum 0
// renders 20 skeletons, a positive hnum renders as-is.
func TestRenderHomeVodLatestNumZero(t *testing.T) {
	if got := (VodLatestCat{Num: 0}).NumOr(); got != 20 {
		t.Errorf("NumOr(0) = %d, want 20", got)
	}
	if got := (VodLatestCat{Num: 6}).NumOr(); got != 6 {
		t.Errorf("NumOr(6) = %d, want 6", got)
	}
	if got := (VodLatestCat{Num: 12}).NumOr(); got != 12 {
		t.Errorf("NumOr(12) = %d, want 12", got)
	}
}

// TestRenderHomeListSections locks the manga/art/actor/live/rank section
// shells: each kind gets its own v11 id, data-* hooks, default icon/title and
// data-lang keys.
func TestRenderHomeListSections(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Sections: []Section{
			{Kind: SectionManga, MoreHref: "/type/manhua"},
			{Kind: SectionArt},
			{Kind: SectionActor, DataHomeSrc: "/actor?ids=1,2&order=time"},
			{Kind: SectionLive},
			{Kind: SectionRank, RankHBy: "hits", RankNum: "10", RankTitle: "人气榜", MoreHref: "/label/rank"},
		},
	})

	// manga.
	if !strings.Contains(got, `id="js-home-manga-list" data-section="home-manga" data-api-action="manga/get_latest"`) {
		t.Errorf("manga hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_zuixin">最新</span><span data-lang="ui_fe14807693">漫画</span>`) {
		t.Errorf("manga heading missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/default/images/la/home-icon5.png"`) {
		t.Errorf("manga default icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/manhua" class="pc_more">`) {
		t.Errorf("manga more link missing:\n%s", got)
	}
	// art: subtype dl + string_art title.
	if !strings.Contains(got, `id="js-home-art-list" data-section="home-art" data-api-action="art/get_latest"`) {
		t.Errorf("art hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_zuixin">最新</span><span data-lang="string_art">小说</span>`) {
		t.Errorf("art heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<dl class="home-unified-art-subtypes" id="js-home-art-subtypes"></dl>`) {
		t.Errorf("art subtype dl missing:\n%s", got)
	}
	// actor: box mingxing, data-home-src, /actor more link.
	if !strings.Contains(got, `<div class="box mingxing" id="js-home-actor-list" data-section="home-actor" data-api-action="actor/get_recommend" data-home-src="/actor?ids=1,2&amp;order=time">`) {
		t.Errorf("actor hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_c911182867">推荐明星</span>`) {
		t.Errorf("actor heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor" class="pc_more">`) {
		t.Errorf("actor more link missing:\n%s", got)
	}
	// live: js-home-live-title + data-lang.
	if !strings.Contains(got, `id="js-home-live-list" data-section="home-live" data-api-action="live/get_list"`) {
		t.Errorf("live hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="js-home-live-title" data-lang="live/show_title">直播</span>`) {
		t.Errorf("live heading missing:\n%s", got)
	}
	// rank: rank-lazy-root with data-rank-* attributes.
	if !strings.Contains(got, `id="js-home-rank-lazy-root" data-section="home-rank" data-api-action="vod/get_rank" data-start="0" data-rank-hby="hits" data-rank-num="10" data-rank-title="人气榜"`) {
		t.Errorf("rank hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="string_type_hot_rank">热播排行榜</span>`) {
		t.Errorf("rank heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="home-skeleton-rank-box">`) {
		t.Errorf("rank skeleton structure missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="pc_more" href="/label/rank">`) {
		t.Errorf("rank more link missing:\n%s", got)
	}
}

// TestRenderHomeSectionNumOr locks the v11 manga/art/live skeleton rule:
// only 12 survives, everything else (6, 0, -1) renders 6.
func TestRenderHomeSectionNumOr(t *testing.T) {
	for _, tc := range []struct {
		in   int
		want int
	}{{12, 12}, {6, 6}, {0, 6}, {-1, 6}, {20, 6}} {
		if got := (Section{Num: tc.in}).NumOr(); got != tc.want {
			t.Errorf("NumOr(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// TestRenderHomeRankDefaults locks the v11 rank hby/num defaults.
func TestRenderHomeRankDefaults(t *testing.T) {
	if got := (Section{}).RankHByOr(); got != "all" {
		t.Errorf("RankHByOr() = %q, want all", got)
	}
	if got := (Section{RankHBy: "hits"}).RankHByOr(); got != "hits" {
		t.Errorf("RankHByOr(hits) = %q, want hits", got)
	}
	if got := (Section{}).RankNumOr(); got != "6" {
		t.Errorf("RankNumOr() = %q, want 6", got)
	}
	if got := (Section{RankNum: "10"}).RankNumOr(); got != "10" {
		t.Errorf("RankNumOr(10) = %q, want 10", got)
	}
}

// TestRenderHomeTagwall locks the tagwall section shell when hot words are
// present: the data-hot hook, the v11 /search search-url and the empty
// (JS-filled) lanes.
func TestRenderHomeTagwall(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", HotWords: "热门词1 热门词2"})

	if !strings.Contains(got, `class="vod-play-tagwall pannel clearfix js-vod-tagwall"`) {
		t.Errorf("tagwall section missing:\n%s", got)
	}
	if !strings.Contains(got, `data-search-url="/search"`) {
		t.Errorf("tagwall data-search-url must be /search (v11 url_search):\n%s", got)
	}
	if strings.Contains(got, "/vod/search") {
		t.Errorf("tagwall must not use /vod/search:\n%s", got)
	}
	if !strings.Contains(got, `data-hot="热门词1 热门词2"`) {
		t.Errorf("tagwall data-hot hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-tagwall-lane="hot"`) {
		t.Errorf("tagwall hot lane missing:\n%s", got)
	}
	assertNoExecutableScript(t, got)
}

// TestRenderHomeXSSEscaping is the negative case: hostile input in the site
// name, banner, focus and topic fields must be escaped, never emitted as live
// markup or a script.
func TestRenderHomeXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<script>alert(1)</script>`,
		Banner: Banner{
			Enabled: true,
			Slides: []BannerSlide{
				{Kind: "vod", ID: 1, Name: `片名<img src=x onerror=alert(2)>`, Pic: "/p.jpg"},
				{Kind: "ad", URL: "https://e.test/", Note: `广告<b>bold</b>`, Image: "/a.jpg"},
			},
		},
		HotVod: HotVod{
			Enabled:       true,
			FocusVods:     []FocusVod{{ID: 2, Name: `焦点<img src=x onerror=alert(3)>`, Actor: `演员<script>alert(5)</script>`}},
			FocusTextVods: []FocusTextVod{{ID: 3, Name: `文字<script>alert(4)</script>`, Remarks: `<b>备注</b>`}},
		},
		Sections: []Section{{
			Kind:       SectionTopic,
			TopicCards: []TopicCard{{TopicID: 1, Title: `</script><img src=x onerror=alert(6)>`, Sub: `<b>s</b>`}},
		}},
	})

	assertNoExecutableScript(t, got)
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile input produced a live <img> tag:\n%s", got)
	}
	if strings.Contains(got, "<b>bold</b>") || strings.Contains(got, "<b>备注</b>") || strings.Contains(got, "<b>s</b>") {
		t.Errorf("hostile input produced live markup:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "片名&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("banner vod name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "文字&lt;script&gt;alert(4)&lt;/script&gt;") {
		t.Errorf("focus text name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "演员&lt;script&gt;alert(5)&lt;/script&gt;") {
		t.Errorf("focus actor script was not escaped:\n%s", got)
	}
}

// TestRenderHomeEmptyState is the negative case: a page with no banner, no hot
// vod, no sections and no hot words must render the server-side empty
// placeholder, without JavaScript.
func TestRenderHomeEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<p class="nodata-txt">暂无内容</p>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "home-skeleton-card") || strings.Contains(got, "latest-focus") {
		t.Errorf("empty state must not render content blocks:\n%s", got)
	}
	assertNoExecutableScript(t, got)
}

// TestRenderHomeErrorState locks the server-rendered error state: when Error is
// set the page renders a friendly notice (role=alert) instead of the content,
// escapes the message and stays JavaScript-free.
func TestRenderHomeErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Banner:   Banner{Enabled: true, Slides: []BannerSlide{sampleVodSlide()}},
		Error:    `首页数据加载失败 <retry> & 请稍后再试`,
	})

	if !strings.Contains(got, `class="home-index__error" role="alert"`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `首页数据加载失败 &lt;retry&gt; &amp; 请稍后再试`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "jsHomeBannerList") {
		t.Errorf("error state must not render the banner:\n%s", got)
	}
	assertNoExecutableScript(t, got)
}

// TestRenderHomeLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderHomeLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/?a=1&b=2",
		Banner: Banner{
			Enabled: true,
			Slides: []BannerSlide{
				{Kind: "vod", ID: 1, Name: "带参数", Href: "/p/1?x=1&y=2"},
				{Kind: "vod", ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
				{Kind: "ad", URL: "javascript:alert(2)", Note: "危险广告"},
			},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in banner href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderHomeBannerBGStyleNotZgotmplZ is the regression for the style
// attribute P1: the admin-configured banner bgstyle CSS value must be emitted
// verbatim in the background-image style (v11 `_bn.bgstyle`), not filtered to
// ZgotmplZ by html/template's CSS value filter.
func TestRenderHomeBannerBGStyleNotZgotmplZ(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Banner: Banner{
			Enabled: true,
			BGStyle: "url(/banner.jpg) center/cover no-repeat",
			Slides:  []BannerSlide{sampleVodSlide()},
		},
	})

	if strings.Contains(got, "ZgotmplZ") {
		t.Errorf("banner bgstyle was filtered to ZgotmplZ:\n%s", got)
	}
	if !strings.Contains(got, `data-bgstyle="url(/banner.jpg) center/cover no-repeat"`) {
		t.Errorf("banner data-bgstyle hook missing:\n%s", got)
	}
	if !strings.Contains(got, `style="background-image:url(/banner.jpg) center/cover no-repeat;"`) {
		t.Errorf("banner bgstyle style attribute missing:\n%s", got)
	}
}

// TestRenderHomePosterStyleNotZgotmplZ is the regression for the style
// attribute P1: the poster_type_slot CSS value (v11 poster_style, e.g.
// `--tpl-poster-h-ratio:16/9;--tpl-poster-h-pad:calc(100%*9/16);...`) must be
// emitted verbatim for the vod_latest category blocks and the manga/art
// sections, not filtered to ZgotmplZ.
func TestRenderHomePosterStyleNotZgotmplZ(t *testing.T) {
	const posterStyle = "--tpl-poster-h-ratio:16/9;--tpl-poster-h-pad:calc(100%*9/16);--tpl-poster-v-ratio:16/9;--tpl-poster-v-pad:calc(100%*9/16)"
	got := render(t, Page{
		SiteName: "默认站",
		Sections: []Section{
			{Kind: SectionVodLatest, Cats: []VodLatestCat{{ID: 7, Name: "电影", PosterClass: "mac-poster--h", PosterStyle: posterStyle}}},
			{Kind: SectionManga, PosterClass: "mac-poster--h", PosterStyle: posterStyle},
			{Kind: SectionArt, PosterClass: "mac-poster--h", PosterStyle: posterStyle},
		},
	})

	if strings.Contains(got, "ZgotmplZ") {
		t.Errorf("poster style was filtered to ZgotmplZ:\n%s", got)
	}
	if !strings.Contains(got, `class="box latest-tab-box hu-section-wrap mac-poster--h" id="js-home-type-block-0" style="`+posterStyle+`"`) {
		t.Errorf("vod_latest category poster style attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `id="js-home-manga-list" data-section="home-manga" data-api-action="manga/get_latest" style="`+posterStyle+`"`) {
		t.Errorf("manga poster style attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `id="js-home-art-list" data-section="home-art" data-api-action="art/get_latest" style="`+posterStyle+`"`) {
		t.Errorf("art poster style attribute missing:\n%s", got)
	}
}

// TestPosterStyleCSSHelpers locks the trusted-CSS helpers: they return the
// admin-configured CSS value verbatim as template.CSS (so html/template does
// not filter it), and an empty input yields an empty trusted value.
func TestPosterStyleCSSHelpers(t *testing.T) {
	const posterStyle = "--tpl-poster-h-ratio:16/9;--tpl-poster-h-pad:calc(100%*9/16)"
	if got := (VodLatestCat{PosterStyle: posterStyle}).PosterStyleCSS(); got != template.CSS(posterStyle) {
		t.Errorf("VodLatestCat.PosterStyleCSS() = %q, want %q", got, template.CSS(posterStyle))
	}
	if got := (Section{PosterStyle: posterStyle}).PosterStyleCSS(); got != template.CSS(posterStyle) {
		t.Errorf("Section.PosterStyleCSS() = %q, want %q", got, template.CSS(posterStyle))
	}
	if got := (Banner{BGStyle: "url(/b.jpg) center/cover no-repeat"}).BGStyleCSS(); got != template.CSS("url(/b.jpg) center/cover no-repeat") {
		t.Errorf("Banner.BGStyleCSS() = %q", got)
	}
	if got := (VodLatestCat{}).PosterStyleCSS(); got != "" {
		t.Errorf("PosterStyleCSS(empty) = %q, want empty", got)
	}
	if got := (Banner{}).BGStyleCSS(); got != "" {
		t.Errorf("BGStyleCSS(empty) = %q, want empty", got)
	}
}

// TestRenderHomeTemplateName locks the lookup name: ParseFS names the template
// by its base name ("index.html"), the name the shared renderer must dispatch
// to once the embed glob includes templates/default/html-index-index-twig/*.
func TestRenderHomeTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestBannerSlideHrefFallback locks the banner link fallback: explicit Href
// wins, then the v11 factory default url_vod(id) /vod/{id}.html, then "#".
func TestBannerSlideHrefFallback(t *testing.T) {
	cases := []struct {
		name string
		in   BannerSlide
		want string
	}{
		{"explicit", BannerSlide{Kind: "vod", ID: 1, Href: "/vod/1.html"}, "/vod/1.html"},
		{"vod-fallback", BannerSlide{Kind: "vod", ID: 1}, "/vod/1.html"},
		{"none", BannerSlide{Kind: "vod"}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.HrefOr(); got != tc.want {
				t.Errorf("HrefOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFocusVodHelpers locks the focus card subtitle and link fallbacks.
func TestFocusVodHelpers(t *testing.T) {
	if got := (FocusVod{Sub: "副标题", Remarks: "备注"}).SubOr(); got != "副标题" {
		t.Errorf("SubOr(sub) = %q, want 副标题", got)
	}
	if got := (FocusVod{Remarks: "备注"}).SubOr(); got != "备注" {
		t.Errorf("SubOr(remarks) = %q, want 备注", got)
	}
	if got := (FocusVod{}).SubOr(); got != "" {
		t.Errorf("SubOr(empty) = %q, want empty", got)
	}
	if got := (FocusVod{}).HasSubText(); got != false {
		t.Errorf("HasSubText(empty) = %v, want false", got)
	}
	if got := (FocusVod{Remarks: "备注"}).HasSubText(); got != true {
		t.Errorf("HasSubText(remarks) = %v, want true", got)
	}
	if got := (FocusVod{ID: 5, Href: "/vod/5.html"}).HrefOr(); got != "/vod/5.html" {
		t.Errorf("HrefOr(explicit) = %q", got)
	}
	if got := (FocusVod{ID: 5}).HrefOr(); got != "/vod/5.html" {
		t.Errorf("HrefOr(fallback) = %q, want /vod/5.html", got)
	}
	if got := (FocusVod{}).HrefOr(); got != "#" {
		t.Errorf("HrefOr(empty) = %q, want #", got)
	}
}

// TestFocusTextVodHelpers locks the text-rail date and link fallbacks.
func TestFocusTextVodHelpers(t *testing.T) {
	if got := (FocusTextVod{Date: "12-20"}).DateOr(); got != "12-20" {
		t.Errorf("DateOr() = %q, want 12-20", got)
	}
	if got := (FocusTextVod{}).DateOr(); got != "--" {
		t.Errorf("DateOr(empty) = %q, want --", got)
	}
	if got := (FocusTextVod{ID: 3}).HrefOr(); got != "/vod/3.html" {
		t.Errorf("HrefOr(fallback) = %q, want /vod/3.html", got)
	}
	if got := (FocusTextVod{}).HrefOr(); got != "#" {
		t.Errorf("HrefOr(empty) = %q, want #", got)
	}
}

// TestHotVodTitle locks the hot-vod title default and its data-lang key.
func TestHotVodTitle(t *testing.T) {
	if got := (HotVod{}).TitleOr(); got != "热门推荐" {
		t.Errorf("TitleOr(empty) = %q, want 热门推荐", got)
	}
	if got := (HotVod{Title: "热播"}).TitleOr(); got != "热播" {
		t.Errorf("TitleOr(custom) = %q, want 热播", got)
	}
	if got := (HotVod{}).TitleLang(); got != "string_hot_tj" {
		t.Errorf("TitleLang(empty) = %q, want string_hot_tj", got)
	}
	if got := (HotVod{Title: "热门推荐"}).TitleLang(); got != "string_hot_tj" {
		t.Errorf("TitleLang(default) = %q, want string_hot_tj", got)
	}
	if got := (HotVod{Title: "热播"}).TitleLang(); got != "" {
		t.Errorf("TitleLang(custom) = %q, want empty", got)
	}
}

// TestHotVodToggles locks the serial_badge / cover_sub defaults (nil → true).
func TestHotVodToggles(t *testing.T) {
	if got := (HotVod{}).SerialBadgeOn(); got != true {
		t.Errorf("SerialBadgeOn(nil) = %v, want true", got)
	}
	if got := (HotVod{}).CoverSubOn(); got != true {
		t.Errorf("CoverSubOn(nil) = %v, want true", got)
	}
	off := false
	if got := (HotVod{SerialBadge: &off}).SerialBadgeOn(); got != false {
		t.Errorf("SerialBadgeOn(false) = %v, want false", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the homepage must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	off := false
	p := Page{
		SiteName:    "默认站",
		Title:       "默认站",
		Description: "首页描述",
		Keywords:    "关键词",
		Canonical:   "https://example.test/",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/"}},
		Banner: Banner{
			Enabled: true,
			MS:      "small",
			StylePC: "1",
			StyleH5: "1",
			Slides:  []BannerSlide{sampleVodSlide(), sampleAdSlide()},
		},
		HotVod: HotVod{
			Enabled:       true,
			SerialBadge:   &off,
			Tabs:          []HotVodTab{{ID: 7, Name: "电影"}},
			FocusVods:     []FocusVod{{ID: 1, Name: "焦点片", Remarks: "更新至10集", IsEnd: true, Tags: []string{"动作", "2024"}, Actor: "某演员"}},
			FocusTextVods: []FocusTextVod{{ID: 2, Name: "文字条目", Date: "12-20", Remarks: "全20集"}},
		},
		HotWords: "热门词",
		Sections: []Section{{
			Kind: SectionVodLatest,
			Cats: []VodLatestCat{{ID: 7, Name: "电影", MoreHref: "/type/dianying", Num: 4}},
		}},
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
