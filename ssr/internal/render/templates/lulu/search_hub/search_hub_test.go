package searchhub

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

// TestRenderHubNoJSFirstScreen asserts the hub page is a standalone HTML
// document whose search form, back bar and filter chips are served
// server-side with no <script> dependency.
func TestRenderHubNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-shub__form" id="searchHubForm" method="get" action="/search" role="search">`) {
		t.Errorf("search form missing:\n%s", got)
	}
	if !strings.Contains(got, `type="search" name="wd" id="searchHubWd"`) {
		t.Errorf("wd input missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="搜索"`) {
		t.Errorf("search aria-label missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit" class="k-shub__submit">搜索</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">搜索</span>`) {
		t.Errorf("back-bar title missing:\n%s", got)
	}
}

// TestRenderHubEscapesKeywordAndHotWord asserts the echoed keyword and the hot
// word chips are escaped and URL-encoded.
func TestRenderHubEscapesKeywordAndHotWord(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		WD:       `合成 <电影> "标题" & 详情`,
		HotWords: []string{`<script>alert(1)</script>`, "a & b"},
	})

	const esc = "合成 &lt;电影&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, `value="`+esc+`"`) {
		t.Errorf("escaped keyword missing from input value:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("hot word script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=%3Cscript%3Ealert%281%29%3C%2Fscript%3E">`) {
		t.Errorf("hot word href not URL-encoded:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped hot word text missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=a%20%26%20b"`) {
		t.Errorf("hot word ampersand not URL-encoded:\n%s", got)
	}
}

// TestRenderHubCardsEscaped asserts card titles, badges, subs and links are
// escaped server-side and unsafe URL schemes are neutralized.
func TestRenderHubCardsEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{Title: "第一集 <b>危险</b>", URL: "/play/1/1/1.html", Badge: `<i>更新</i>`, Sub: "2024 & 更多"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-lcard__badge">&lt;i&gt;更新&lt;/i&gt;</span>`) {
		t.Errorf("escaped card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-lcard__meta">2024 &amp; 更多</span>`) {
		t.Errorf("escaped card sub missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("resolved card link missing:\n%s", got)
	}
}

// TestRenderHubEmptyState asserts the server-rendered empty state when the vod
// wall has no items (the v11 缺数据空态 negative case).
func TestRenderHubEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "k-shub__grid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderHubEmptyTextOverride asserts an explicit EmptyText is echoed.
func TestRenderHubEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "片库为空"})
	if !strings.Contains(got, `<div class="k-rail-empty">片库为空</div>`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderHubMetadata asserts the document metadata is emitted: referrer,
// theme-color, keywords, description, canonical, robots, hreflang alternates
// and the lulu-search stylesheet.
func TestRenderHubMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Keywords:    "电影,搜索",
		Description: "示例描述",
		Canonical:   "https://example.test/search/hub",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search/hub"}},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,搜索">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="示例描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/search/hub">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="https://example.test/zh-Hant/search/hub">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-search.css">`) {
		t.Errorf("lulu-search stylesheet link missing:\n%s", got)
	}
}

// TestRenderHubAskAI asserts the 「问AI」 checkbox renders with data-ai-url and
// label when AskAI is set, and is absent when nil.
func TestRenderHubAskAI(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		AskAI:    &AskAI{URL: "/ai-chat", Label: "问AI"},
	})

	if !strings.Contains(got, `data-ai-url="/ai-chat"`) {
		t.Errorf("data-ai-url missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="checkbox" id="searchHubAskAi" autocomplete="off">`) {
		t.Errorf("ask-ai checkbox missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>问AI</span>`) {
		t.Errorf("ask-ai label missing:\n%s", got)
	}

	got = render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, "searchHubAskAi") {
		t.Errorf("ask-ai must be absent when AskAI is nil:\n%s", got)
	}
	if strings.Contains(got, "data-ai-url") {
		t.Errorf("data-ai-url must be absent when AskAI is nil:\n%s", got)
	}
}

// TestRenderHubHotWordsCap12 asserts hot chips are capped at 12 (v11 slice(0,12)).
func TestRenderHubHotWordsCap12(t *testing.T) {
	words := make([]string, 15)
	for i := range words {
		words[i] = "词" + string(rune('a'+i))
	}
	if got := (Page{HotWords: words}).HotWordsN(); len(got) != 12 {
		t.Errorf("HotWordsN length = %d, want 12", len(got))
	}
	got := render(t, Page{SiteName: "噜噜视频", HotWords: words})
	if n := strings.Count(got, `href="/search?wd=`); n != 12 {
		t.Errorf("rendered hot links = %d, want 12:\n%s", n, got)
	}
}

// TestRenderHubHotNavAbsentWhenEmpty asserts the hot nav is omitted when there
// are no hot words (v11 `{% if _hot|length %}`).
func TestRenderHubHotNavAbsentWhenEmpty(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, "k-shub__hot") {
		t.Errorf("hot nav must be absent when hot words are empty:\n%s", got)
	}
	if strings.Contains(got, "大家都在搜") {
		t.Errorf("hot label must be absent when hot words are empty:\n%s", got)
	}
}

// TestRenderHubFilterChips asserts the fixed filter chips (全部/今年/去年/电影/
// 剧集/综艺) render with the current and previous year.
func TestRenderHubFilterChips(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<a href="/vod" aria-current="true">全部</a>`) {
		t.Errorf("全部 filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/movie.html">电影</a>`) {
		t.Errorf("电影 filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/tv.html">剧集</a>`) {
		t.Errorf("剧集 filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/variety.html">综艺</a>`) {
		t.Errorf("综艺 filter chip missing:\n%s", got)
	}
	// The year chips are computed from the wall clock; assert the hrefs agree
	// with the model's own FilterYear/FilterPrevYear.
	y := (Page{}).FilterYear()
	py := (Page{}).FilterPrevYear()
	if !strings.Contains(got, `href="/vod?year=`+strconv.Itoa(y)+`"`) {
		t.Errorf("current-year chip missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod?year=`+strconv.Itoa(py)+`"`) {
		t.Errorf("previous-year chip missing:\n%s", got)
	}
}

// TestRenderHubInfinite asserts the infinite-scroll metadata renders only when
// total_pages > 1, plus the load-more hint.
func TestRenderHubInfinite(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Page:       1,
		TotalPages: 3,
		PerPage:    24,
		Items:      []Card{{Title: "x", URL: "/play/1/1/1.html"}},
	})

	if !strings.Contains(got, `data-k-infinite data-k-endpoint="/api/vods" data-k-page="1" data-k-total="3" data-k-perpage="24" data-k-kind="card"`) {
		t.Errorf("infinite metadata missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-loadmore"><span class="k-page__hint" data-k-inf-hint>加载中…</span></div>`) {
		t.Errorf("load-more hint missing:\n%s", got)
	}

	single := render(t, Page{SiteName: "噜噜视频", Items: []Card{{Title: "x", URL: "/play/1/1/1.html"}}})
	if strings.Contains(single, "data-k-infinite") {
		t.Errorf("infinite metadata must be absent on a single page:\n%s", single)
	}
	if strings.Contains(single, "k-loadmore") {
		t.Errorf("load-more hint must be absent on a single page:\n%s", single)
	}
}

// TestCardHrefFallback locks the v11 content_card.twig card-link resolution:
// explicit URL, then /series/:id for series types, then url_play(id,1,1), and
// "#" only when the card has no id.
func TestCardHrefFallback(t *testing.T) {
	p := Page{SeriesTypeIDs: []int64{5, 7}}
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"explicit url wins", Card{URL: "/custom/1", ID: 1}, "/custom/1"},
		{"vod by id", Card{ID: 1}, "/play/1/1/1.html"},
		{"series vod", Card{ID: 8, TypeID: 5}, "/series/8"},
		{"series vod other id", Card{ID: 9, TypeID: 7}, "/series/9"},
		{"vod not in series list", Card{ID: 10, TypeID: 99}, "/play/10/1/1.html"},
		{"series type id zero", Card{ID: 11, TypeID: 0}, "/play/11/1/1.html"},
		{"no id", Card{}, "#"},
	}
	for _, tc := range cases {
		if got := p.CardHref(tc.c); got != tc.want {
			t.Errorf("%s: CardHref(%+v) = %q, want %q", tc.name, tc.c, got, tc.want)
		}
	}
}

// TestRenderHubCardLinkFallback asserts v11-shaped items (id without url, as
// VodPublicService::list produces) render reachable /play/{id}/1/1.html links
// instead of href="#".
func TestRenderHubCardLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{Title: "影片", ID: 42},
			{Title: "剧集", ID: 43, TypeID: 5},
		},
		SeriesTypeIDs: []int64{5},
	})

	if strings.Contains(got, `href="#"`) {
		t.Errorf("v11-shaped items must not render href=#:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/42/1/1.html"`) {
		t.Errorf("vod fallback link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/series/43"`) {
		t.Errorf("series fallback link missing:\n%s", got)
	}
}

// TestCardSub asserts the v11 _sub derivation: Sub (or Blurb) wins when present
// and distinct from the name, else year · area / year / area.
func TestCardSub(t *testing.T) {
	p := Page{}
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"sub wins", Card{Title: "t", Sub: "简介"}, "简介"},
		{"blurb fallback", Card{Title: "t", Blurb: "简介2"}, "简介2"},
		{"sub equals name falls back", Card{Title: "同名", Sub: "同名", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{"year and area", Card{Title: "t", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{"year only", Card{Title: "t", Year: 2024}, "2024"},
		{"area only", Card{Title: "t", Area: "大陆"}, "大陆"},
		{"nothing", Card{Title: "t"}, ""},
	}
	for _, tc := range cases {
		if got := p.CardSub(tc.c); got != tc.want {
			t.Errorf("%s: CardSub(%+v) = %q, want %q", tc.name, tc.c, got, tc.want)
		}
	}
}

// TestCardPicSrcPlaceholder asserts the placeholder asset and the v11 nopic
// sentinels.
func TestCardPicSrcPlaceholder(t *testing.T) {
	p := Page{}
	if got := p.CardPicSrc(Card{}); got != defaultAssetBase+"/images/placeholder/poster-1.svg" {
		t.Errorf("empty pic = %q, want poster placeholder", got)
	}
	if got := p.CardPicSrc(Card{Pic: "/pic/1.jpg"}); got != "/pic/1.jpg" {
		t.Errorf("explicit pic = %q, want /pic/1.jpg", got)
	}
	if got := p.CardPicSrc(Card{PicThumb: "/thumb/1.jpg"}); got != "/thumb/1.jpg" {
		t.Errorf("pic_thumb fallback = %q, want /thumb/1.jpg", got)
	}
	if got := p.CardPicSrc(Card{Pic: "nopic.jpg"}); got != defaultAssetBase+"/images/placeholder/poster-1.svg" {
		t.Errorf("nopic.jpg must render placeholder, got %q", got)
	}
	if got := p.CardPicSrc(Card{Pic: "[db:xxx]", CardModule: "manga"}); got != defaultAssetBase+"/images/placeholder/manga-cover.svg" {
		t.Errorf("[db: marker + manga module must render manga placeholder, got %q", got)
	}
	if got := p.CardPicSrc(Card{Pic: "no_pic.webp"}); got != defaultAssetBase+"/images/placeholder/poster-1.svg" {
		t.Errorf("no_pic.webp must render placeholder, got %q", got)
	}
}

// TestPosterStyle asserts the cover_ratio style_attr value from TypeCovers, and
// empty when the type has no configured ratio.
func TestPosterStyle(t *testing.T) {
	p := Page{TypeCovers: []TypeCover{{TypeID: 5, W: 3, H: 4}}}
	if got := p.PosterStyle(Card{TypeID: 5}); got != "aspect-ratio: 3 / 4; --k-cover-ratio: 3 / 4; height: auto;" {
		t.Errorf("PosterStyle(type 5) = %q, want ratio 3/4", got)
	}
	if got := p.PosterStyle(Card{TypeID: 9}); got != "" {
		t.Errorf("PosterStyle(unconfigured type) = %q, want empty", got)
	}
	// TypeID1 fallback (v11 _type_id order).
	if got := p.PosterStyle(Card{TypeID: 0, TypeID1: 5}); got != "aspect-ratio: 3 / 4; --k-cover-ratio: 3 / 4; height: auto;" {
		t.Errorf("PosterStyle(type_id_1=5) = %q, want ratio 3/4", got)
	}
	// Invalid ratio is ignored.
	bad := Page{TypeCovers: []TypeCover{{TypeID: 5, W: 0, H: 4}}}
	if got := bad.PosterStyle(Card{TypeID: 5}); got != "" {
		t.Errorf("PosterStyle(w=0) = %q, want empty", got)
	}
}

// TestDocTitle asserts the computed title follows v11: "搜索 - {site}",
// preferring the brand; an empty site yields just "搜索".
func TestDocTitle(t *testing.T) {
	if got := (Page{SiteName: "站点", Brand: "品牌"}).DocTitle(); got != "搜索 - 品牌" {
		t.Errorf("DocTitle(brand) = %q, want %q", got, "搜索 - 品牌")
	}
	if got := (Page{SiteName: "站点"}).DocTitle(); got != "搜索 - 站点" {
		t.Errorf("DocTitle(site) = %q, want %q", got, "搜索 - 站点")
	}
	if got := (Page{}).DocTitle(); got != "搜索" {
		t.Errorf("DocTitle(empty) = %q, want %q", got, "搜索")
	}
}

// TestSearchHubPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and declaration order.
func TestSearchHubPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Brand:         "噜噜",
		Keywords:      "电影",
		Description:   "示例描述",
		Canonical:     "https://example.test/search/hub",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		Alternates:    []Alternate{{Lang: "zh-Hant", Href: "https://example.test/zh-Hant/search/hub"}},
		AskAI:         &AskAI{URL: "/ai-chat", Label: "问AI"},
		WD:            "",
		HotWords:      []string{"热词"},
		SeriesTypeIDs: []int64{5},
		TypeCovers:    []TypeCover{{TypeID: 5, W: 3, H: 4}},
		Items:         []Card{{Title: "第一集", URL: "/play/1/1/1.html", ID: 1, TypeID: 5}},
		Page:          1,
		TotalPages:    3,
		PerPage:       24,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","brand":"噜噜","keywords":"电影","description":"示例描述","canonical":"https://example.test/search/hub","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hant","href":"https://example.test/zh-Hant/search/hub"}],"ask_ai":{"url":"/ai-chat","label":"问AI"},"hot_words":["热词"],"series_type_ids":[5],"type_covers":[{"type_id":5,"w":3,"h":4}],"items":[{"title":"第一集","url":"/play/1/1/1.html","id":1,"type_id":5}],"page":1,"total_pages":3,"per_page":24}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestSearchHubPageJSONZeroOmitted asserts zero values are omitted from the wire.
func TestSearchHubPageJSONZeroOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, k := range []string{"brand", "keywords", "description", "canonical", "robots", "lang", "alternates", "ask_ai", "wd", "hot_words", "series_type_ids", "type_covers", "items", "page", "total_pages", "per_page", "empty_text"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Errorf("zero field %q must be omitted, got: %s", k, b)
		}
	}
}

// TestSearchHubPageTemplateName locks the lookup name: ParseFS names the
// template by its base name ("search_hub.html"). The shared render.Render
// currently embeds only templates/*.html, so this package's template is looked
// up via its own render entrypoint until integration wires the nested glob —
// see the package comment (待联调).
func TestSearchHubPageTemplateName(t *testing.T) {
	if hubTmpl.Name() != "search_hub.html" {
		t.Errorf("template base name = %q, want %q", hubTmpl.Name(), "search_hub.html")
	}
	if hubTmpl.Lookup("search_hub.html") == nil {
		t.Errorf("Lookup(%q) is nil", "search_hub.html")
	}
}

// TestPerPageNPageNDefaults locks the v11 defaults (per_page 24, page 1).
func TestPerPageNPageNDefaults(t *testing.T) {
	if got := (Page{}).PerPageN(); got != 24 {
		t.Errorf("PerPageN() = %d, want 24", got)
	}
	if got := (Page{}).PageN(); got != 1 {
		t.Errorf("PageN() = %d, want 1", got)
	}
	if got := (Page{PerPage: 10}).PerPageN(); got != 10 {
		t.Errorf("PerPageN(10) = %d, want 10", got)
	}
	if got := (Page{Page: 3}).PageN(); got != 3 {
		t.Errorf("PageN(3) = %d, want 3", got)
	}
}
