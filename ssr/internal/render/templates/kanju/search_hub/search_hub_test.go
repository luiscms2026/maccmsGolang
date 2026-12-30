package searchhub

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the hub page is a standalone document whose
// <title> and SEO metadata are server-rendered and whose first screen has no
// <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       `合成 <搜索> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "搜索,影片",
		Canonical:   "https://example.test/search/hub",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;搜索&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="搜索,影片">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/search/hub"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderSearchForm asserts the server-rendered search form is a plain GET
// form (works without JS) with the keyword echoed, escaped, and the「问AI」
// checkbox present only when ask_ai is set.
func TestRenderSearchForm(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", WD: `x<&"`})

	if !strings.Contains(got, `<form class="k-shub__form" id="searchHubForm" method="get" action="/search" role="search">`) {
		t.Errorf("search form missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `name="wd" id="searchHubWd" value="x&lt;&amp;&#34;"`) {
		t.Errorf("keyword not echoed/escaped in input value:\n%s", got)
	}
	if strings.Contains(got, `value="x<&"`) {
		t.Errorf("raw keyword markup emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="搜索影片、片单、演员"`) {
		t.Errorf("placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `type="submit" class="k-shub__submit">搜索</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if strings.Contains(got, "searchHubAskAi") {
		t.Errorf("ask-AI checkbox must be absent when AskAI is unset:\n%s", got)
	}

	empty := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(empty, `name="wd" id="searchHubWd" value=""`) {
		t.Errorf("empty keyword must echo an empty value:\n%s", empty)
	}
}

// TestRenderAskAI asserts the「问AI」checkbox is rendered (with the form
// data-ai-url hook) only when ask_ai is set, faithful to v11 `{% if ask_ai %}`.
func TestRenderAskAI(t *testing.T) {
	on := render(t, Page{
		SiteName: "看剧站",
		AskAI:    &AskAI{URL: "/ai-chat", Label: "问AI"},
	})

	if !strings.Contains(on, `data-ai-url="/ai-chat"`) {
		t.Errorf("form data-ai-url hook missing:\n%s", on)
	}
	if !strings.Contains(on, `<label class="k-shub__ask">`) {
		t.Errorf("ask-AI label wrapper missing:\n%s", on)
	}
	if !strings.Contains(on, `<input type="checkbox" id="searchHubAskAi" autocomplete="off">`) {
		t.Errorf("ask-AI checkbox missing:\n%s", on)
	}
	if !strings.Contains(on, `<span>问AI</span>`) {
		t.Errorf("ask-AI label copy missing:\n%s", on)
	}

	off := render(t, Page{SiteName: "看剧站"})
	if strings.Contains(off, "searchHubAskAi") || strings.Contains(off, "k-shub__ask") || strings.Contains(off, "data-ai-url") {
		t.Errorf("ask-AI entry must be absent when AskAI is unset:\n%s", off)
	}
}

// TestRenderHotWords asserts the hot-word chips render server-side as /search
// links with RFC 3986 URL encoding (space → %20, matching v11 url_encode).
func TestRenderHotWords(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		HotWords: []string{"热门", "a&b", "第三 词"},
	})

	if !strings.Contains(got, `aria-label="大家都在搜"`) {
		t.Errorf("hot words nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=%E7%83%AD%E9%97%A8">热门</a>`) {
		t.Errorf("hot word link missing or URL not encoded:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=a%26b">a&amp;b</a>`) {
		t.Errorf("hot word ampersand not URL-encoded in href / HTML-escaped in text:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=%E7%AC%AC%E4%B8%89%20%E8%AF%8D">第三 词</a>`) {
		t.Errorf("hot word space must be encoded as %%20:\n%s", got)
	}
	if strings.Contains(got, "&#43;") {
		t.Errorf("hot word space must not be encoded as '+':\n%s", got)
	}
}

// TestRenderHotWordsAbsent asserts the hot-word rail is omitted entirely when
// there are no hot words (v11 `{% if _hot|length %}`), while the form and
// filter chips still render.
func TestRenderHotWordsAbsent(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if strings.Contains(got, "大家都在搜") || strings.Contains(got, "k-shub__hot") {
		t.Errorf("hot-word rail must be omitted when empty:\n%s", got)
	}
	if !strings.Contains(got, `action="/search"`) {
		t.Errorf("search form must still render when hot words are empty:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/vod" aria-current="true">全部</a>`) {
		t.Errorf("filter chips must still render when hot words are empty:\n%s", got)
	}
}

// TestRenderHotWordsCapped asserts the hot-word rail is capped at 12 entries
// (v11 |slice(0, 12)), and the 13th is not rendered.
func TestRenderHotWordsCapped(t *testing.T) {
	words := make([]string, 13)
	for i := range words {
		words[i] = "词" + string(rune('一'+i))
	}
	got := render(t, Page{SiteName: "看剧站", HotWords: words})

	if strings.Contains(got, "词十三") {
		t.Errorf("13th hot word must be dropped (slice(0,12)):\n%s", got)
	}
	for _, w := range words[:12] {
		if !strings.Contains(got, w) {
			t.Errorf("hot word %q missing from the capped rail:\n%s", w, got)
		}
	}
}

// TestRenderFilterChips asserts the fixed filter chips render the year links
// (current and previous) and the movie/tv/variety type links, faithful to v11
// search_hub.twig.
func TestRenderFilterChips(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	now := time.Now().Year()
	if !strings.Contains(got, `<a href="/vod" aria-current="true">全部</a>`) {
		t.Errorf("all filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `/vod?year=`+strconv.Itoa(now)) {
		t.Errorf("current-year filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `/vod?year=`+strconv.Itoa(now-1)) {
		t.Errorf("previous-year filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/movie.html">电影</a>`) {
		t.Errorf("movie filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/tv.html">剧集</a>`) {
		t.Errorf("tv filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/variety.html">综艺</a>`) {
		t.Errorf("variety filter chip missing:\n%s", got)
	}
}

// TestRenderGrid asserts the card grid renders server-side with poster, name,
// remarks badge, sub line, VIP/金币 lock badges and play link, all escaped,
// with no JS.
func TestRenderGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Card{
			{
				ID: 1, URL: "/play/1-1.html", Pic: "/img/1.jpg",
				Name: "第一集 <b>危险</b>", Remarks: "更新至 10 集",
				Sub: "2026 · 大陆", VipExclusive: 1, PointsPlay: 3,
			},
			{ID: 2, URL: "/play/2?x=1&y=2", Name: "第二集 & 续集", Area: "日本"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("grid first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/1-1.html">`) {
		t.Errorf("card play link missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/1.jpg" alt="第一集 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("poster src/alt missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">更新至 10 集</span>`) {
		t.Errorf("card remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `title="会员专享"><span>VIP</span>`) {
		t.Errorf("vip lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, `title="需 3 金币"><span>3</span>`) {
		t.Errorf("coins lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2026 · 大陆</span>`) {
		t.Errorf("card sub line missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/2?x=1&amp;y=2">`) {
		t.Errorf("card link ampersand not escaped:\n%s", got)
	}
}

// TestRenderEmptyState asserts the empty-list placeholder renders when the vod
// wall is empty (v11 k-rail-empty), still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty-state first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `action="/search"`) {
		t.Errorf("search form must still render in the empty state:\n%s", got)
	}
}

// TestRenderEmptyTextOverride asserts an explicit EmptyText overrides the
// v11 default 暂无内容.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", EmptyText: "片库暂无影片"})
	if !strings.Contains(got, `<div class="k-rail-empty">片库暂无影片</div>`) {
		t.Errorf("empty text override missing:\n%s", got)
	}
}

// TestRenderInfinite asserts the infinite-scroll hint (data-k-* metadata and
// the load-more hint) is emitted only when total_pages > 1.
func TestRenderInfinite(t *testing.T) {
	on := render(t, Page{
		SiteName: "看剧站",
		Items:    []Card{{ID: 1, Name: "A"}},
		Page:     1, TotalPages: 3, PerPage: 24,
	})

	if !strings.Contains(on, `data-k-infinite data-k-endpoint="/api/vods"`) {
		t.Errorf("infinite-scroll metadata missing when total_pages>1:\n%s", on)
	}
	if !strings.Contains(on, `data-k-page="1"`) || !strings.Contains(on, `data-k-total="3"`) || !strings.Contains(on, `data-k-perpage="24"`) {
		t.Errorf("infinite-scroll pagination metadata missing:\n%s", on)
	}
	if !strings.Contains(on, `data-k-inf-hint>加载中…`) {
		t.Errorf("load-more hint missing:\n%s", on)
	}

	off := render(t, Page{SiteName: "看剧站", Items: []Card{{ID: 1, Name: "A"}}, Page: 1, TotalPages: 1, PerPage: 24})
	if strings.Contains(off, "data-k-infinite") || strings.Contains(off, "k-loadmore") {
		t.Errorf("infinite-scroll hint must be absent when total_pages<=1:\n%s", off)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/search/hub?wd=a&b=2",
		Items: []Card{
			{URL: "/p/1?x=1&y=2", Name: "带参数"},
			{URL: "javascript:alert(1)", Name: "危险协议"},
			{URL: "", Pic: "javascript:alert(2)", Name: "危险图片"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/search/hub?wd=a&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in card href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderAltEscaping asserts an attribute value (poster alt) is escaped.
func TestRenderAltEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items:    []Card{{ID: 1, Name: `危险 "引号" & <标签>`, Pic: "/i.jpg"}},
	})

	if strings.Contains(got, `<标签>`) || strings.Contains(got, `"引号"`) {
		t.Errorf("raw markup emitted verbatim in alt:\n%s", got)
	}
	if !strings.Contains(got, `alt="危险 &#34;引号&#34; &amp; &lt;标签&gt;"`) {
		t.Errorf("escaped alt missing:\n%s", got)
	}
}

// TestCardHrefFallback locks the v11 card-link fallback: explicit URL wins,
// otherwise url_play(id,1,1), otherwise "#".
func TestCardHrefFallback(t *testing.T) {
	p := Page{}
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"explicit-url", Card{ID: 1, URL: "/play/1-1.html"}, "/play/1-1.html"},
		{"id-fallback", Card{ID: 42}, "/play/42/1/1.html"},
		{"no-url-no-id", Card{}, "#"},
	}
	for _, c := range cases {
		if got := p.CardHref(c.c); got != c.want {
			t.Errorf("%s: CardHref() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestRenderCardHrefFallback asserts the rendered card links fall back to
// /play/{id}/1/1.html when a card has an ID but no explicit URL, and to "#"
// when it has neither.
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Card{
			{ID: 42, Name: "有编号"},
			{Name: "无编号"},
		},
	})

	if !strings.Contains(got, `href="/play/42/1/1.html"`) {
		t.Errorf("ID-only card must fall back to url_play(42,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card without URL and ID must fall back to '#':\n%s", got)
	}
}

// TestCardSub locks the v11 sub-line fallback (sub/blurb, else year · area).
func TestCardSub(t *testing.T) {
	p := Page{}
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"sub", Card{Name: "N", Sub: "副标题"}, "副标题"},
		{"blurb", Card{Name: "N", Blurb: "简介"}, "简介"},
		{"sub-equals-name", Card{Name: "N", Sub: "N", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
		{"year-area", Card{Name: "N", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
		{"year-only", Card{Name: "N", Year: 2026}, "2026"},
		{"area-only", Card{Name: "N", Area: "日本"}, "日本"},
		{"empty", Card{Name: "N"}, ""},
	}
	for _, c := range cases {
		if got := p.CardSub(c.c); got != c.want {
			t.Errorf("%s: CardSub() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestCardPicSrc locks the poster fallback: pic, then pic_thumb, then the
// built-in placeholder.
func TestCardPicSrc(t *testing.T) {
	p := Page{}
	if got := p.CardPicSrc(Card{Pic: "/i/1.jpg", PicThumb: "/t/1.jpg"}); got != "/i/1.jpg" {
		t.Errorf("explicit pic must win: got %q", got)
	}
	if got := p.CardPicSrc(Card{PicThumb: "/t/1.jpg"}); got != "/t/1.jpg" {
		t.Errorf("pic_thumb fallback: got %q", got)
	}
	if got := p.CardPicSrc(Card{}); got != placeholderPoster {
		t.Errorf("empty poster fallback: got %q, want %q", got, placeholderPoster)
	}
}

// TestCardLocks locks the kanju lock-badge derivation (vip / coins).
func TestCardLocks(t *testing.T) {
	p := Page{}
	if got := p.CardHasVip(Card{VipExclusive: 1}); !got {
		t.Errorf("vip-exclusive card must report a vip lock")
	}
	if got := p.CardCoinPrice(Card{PointsPlay: 3, Points: 5}); got != 3 {
		t.Errorf("vod_points_play must win over vod_points: got %d, want 3", got)
	}
	if got := p.CardCoinPrice(Card{Points: 5}); got != 5 {
		t.Errorf("vod_points fallback: got %d, want 5", got)
	}
	if got := p.CardHasLock(Card{VipExclusive: 1}); !got {
		t.Errorf("vip card must have a lock")
	}
	if got := p.CardHasLock(Card{PointsPlay: 1}); !got {
		t.Errorf("coin card must have a lock")
	}
	if got := p.CardHasLock(Card{}); got {
		t.Errorf("plain card must have no lock")
	}
}

// TestDocTitle locks the v11 title-block fallback: explicit Title wins,
// otherwise "搜索 - {site}".
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit", Page{Title: "显式", SiteName: "看剧站"}, "显式"},
		{"with-site", Page{SiteName: "看剧站"}, "搜索 - 看剧站"},
		{"no-site", Page{}, "搜索"},
	}
	for _, c := range cases {
		if got := c.p.DocTitle(); got != c.want {
			t.Errorf("%s: DocTitle() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestHotWordsN locks the v11 hot-word cap (slice(0, 12)).
func TestHotWordsN(t *testing.T) {
	few := []string{"a", "b"}
	if got := (Page{HotWords: few}).HotWordsN(); !reflect.DeepEqual(got, few) {
		t.Errorf("short list must pass through unchanged: got %v, want %v", got, few)
	}

	many := make([]string, 13)
	for i := range many {
		many[i] = string(rune('a' + i))
	}
	got := (Page{HotWords: many}).HotWordsN()
	if len(got) != 12 {
		t.Errorf("long list must be capped at 12: got %d", len(got))
	}
	if !reflect.DeepEqual(got, many[:12]) {
		t.Errorf("capped list must keep the first 12: got %v, want %v", got, many[:12])
	}
}

// TestRenderDefaults asserts the render-time defaults (lang, page, per_page,
// empty text) do not mutate the caller's Page and are applied to the output.
func TestRenderDefaults(t *testing.T) {
	p := Page{SiteName: "看剧站"}
	got := render(t, p)

	if p.Lang != "" || p.Page != 0 || p.PerPage != 0 || p.EmptyText != "" {
		t.Errorf("Render must not mutate the caller's Page: %+v", p)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang not applied:\n%s", got)
	}
}

// TestSearchHubPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a stable round-trip.
func TestSearchHubPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:     "看剧站",
		Title:        "搜索",
		Description:  "示例描述",
		Canonical:    "https://example.test/search/hub",
		Robots:       "index,follow",
		Lang:         "zh-Hans",
		Alternates:   []Alternate{{Lang: "zh-Hans", Href: "https://example.test/search/hub"}},
		SearchAction: "/search",
		Placeholder:  "搜索影片、片单、演员",
		SubmitLabel:  "搜索",
		AskAI:        &AskAI{URL: "/ai-chat", Label: "问AI"},
		WD:           "",
		HotWords:     []string{"热门", "科幻"},
		Items:        []Card{{ID: 1, URL: "/play/1-1.html", Pic: "/img/1.jpg", Name: "第一集", Remarks: "10 集", Sub: "2026", Year: 2026, Area: "大陆", VipExclusive: 1, PointsPlay: 3}},
		Page:         1,
		TotalPages:   3,
		PerPage:      24,
		EmptyText:    "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","title":"搜索","description":"示例描述","canonical":"https://example.test/search/hub","robots":"index,follow","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"https://example.test/search/hub"}],"search_action":"/search","placeholder":"搜索影片、片单、演员","submit_label":"搜索","ask_ai":{"url":"/ai-chat","label":"问AI"},"hot_words":["热门","科幻"],"items":[{"name":"第一集","url":"/play/1-1.html","id":1,"pic":"/img/1.jpg","remarks":"10 集","sub":"2026","year":2026,"area":"大陆","type_is_vip_exclusive":1,"vod_points_play":3}],"page":1,"total_pages":3,"per_page":24,"empty_text":"暂无内容"}`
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

// TestSearchHubPageJSONDefaultOmitted locks the default: an empty hub page
// omits every optional field from the wire and still renders the empty state.
func TestSearchHubPageJSONDefaultOmitted(t *testing.T) {
	p := Page{SiteName: "看剧站"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{"title", "description", "canonical", "ask_ai", "hot_words", "items", "page", "total_pages", "per_page"} {
		if strings.Contains(string(b), key) {
			t.Errorf("zero-value field %q must be omitted, got: %s", key, b)
		}
	}

	got := render(t, p)
	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("default page must render the empty state:\n%s", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("search_hub.html"). A rename here breaks the package Render
// lookup.
func TestTemplateName(t *testing.T) {
	if hubTmpl.Name() != "search_hub.html" {
		t.Errorf("template base name = %q, want %q", hubTmpl.Name(), "search_hub.html")
	}
	if hubTmpl.Lookup("search_hub.html") == nil {
		t.Errorf("Lookup(%q) is nil", "search_hub.html")
	}
}
