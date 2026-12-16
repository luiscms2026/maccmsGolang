package vod_search

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p SearchPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the search page is a standalone document
// whose <title> and SEO metadata are server-rendered, and whose first screen
// has no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:    "看剧站",
		Title:       `合成 <搜索> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/search",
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
	if !strings.Contains(got, `rel="canonical" href="https://example.test/search"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderSearchForm asserts the server-rendered search form is a plain GET
// form (works without JS) with the keyword echoed, escaped, and the autofocus
// attribute present only when the keyword is empty.
func TestRenderSearchForm(t *testing.T) {
	got := render(t, SearchPage{SiteName: "看剧站", Keyword: `x<&"`})

	if !strings.Contains(got, `<form class="k-shub__form k-srch__form" method="get" action="/search" role="search" autocomplete="off">`) {
		t.Errorf("search form missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `name="wd" value="x&lt;&amp;&#34;"`) {
		t.Errorf("keyword not echoed/escaped in input value:\n%s", got)
	}
	if strings.Contains(got, `value="x<&"`) {
		t.Errorf("raw keyword markup emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, `autofocus`) {
		t.Errorf("autofocus must be absent when keyword is present:\n%s", got)
	}

	empty := render(t, SearchPage{SiteName: "看剧站"})
	if !strings.Contains(empty, `name="wd" value=""`) {
		t.Errorf("empty keyword must echo an empty value:\n%s", empty)
	}
	if !strings.Contains(empty, `value="" placeholder="搜索影片、演员、片单" aria-label="搜索" autofocus>`) {
		t.Errorf("autofocus must be present when keyword is empty:\n%s", empty)
	}
}

// TestRenderHotWords asserts the hot-word chips render server-side as /search
// links with RFC 3986 URL encoding (space → %20, matching v11 url_encode), and
// that the empty placeholder appears when there are no hot words.
func TestRenderHotWords(t *testing.T) {
	got := render(t, SearchPage{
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
	// v11 url_encode encodes the space as %20 (RFC 3986), unlike urlquery's '+'.
	if !strings.Contains(got, `<a href="/search?wd=%E7%AC%AC%E4%B8%89%20%E8%AF%8D">第三 词</a>`) {
		t.Errorf("hot word space must be encoded as %%20:\n%s", got)
	}
	if strings.Contains(got, "&#43;") {
		t.Errorf("hot word space must not be encoded as '+':\n%s", got)
	}

	empty := render(t, SearchPage{SiteName: "看剧站"})
	if !strings.Contains(empty, "库内暂无热门片，直接输入关键词吧") {
		t.Errorf("empty hot words placeholder missing:\n%s", empty)
	}
	if strings.Contains(strings.ToLower(empty), "<script") {
		t.Errorf("hot-word first screen must not depend on JavaScript:\n%s", empty)
	}
}

// TestRenderHotWordsCapped asserts the hot-word rail is capped at 10 entries
// (v11 `|slice(0, 10)`), and the 11th is not rendered.
func TestRenderHotWordsCapped(t *testing.T) {
	words := make([]string, 11)
	for i := range words {
		words[i] = "词" + string(rune('一'+i))
	}
	got := render(t, SearchPage{SiteName: "看剧站", HotWords: words})

	if strings.Contains(got, "词十一") {
		t.Errorf("11th hot word must be dropped (slice(0,10)):\n%s", got)
	}
	// The first ten must still be present.
	for _, w := range words[:10] {
		if !strings.Contains(got, w) {
			t.Errorf("hot word %q missing from the capped rail:\n%s", w, got)
		}
	}
}

// TestRenderResults asserts the result list renders server-side with the
// summary count, poster, name, remarks and play link, all escaped, with no JS.
func TestRenderResults(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "看剧站",
		Keyword:  "合成词",
		Total:    2,
		Results: []Result{
			{ID: 1, URL: "/play/1-1.html", Pic: "/img/1.jpg", Name: "第一集 <b>危险</b>", Remarks: "更新至 10 集"},
			{ID: 2, URL: "/play/2?x=1&y=2", Name: "第二集 & 续集"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("results first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-ais__sum">搜索结果 <b>2</b> · 「合成词」</h1>`) {
		t.Errorf("summary count or keyword missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1-1.html"`) {
		t.Errorf("result poster/play link missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/1.jpg" alt="第一集 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("poster src/alt missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped result name missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded result markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "更新至 10 集") {
		t.Errorf("result remarks missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/2?x=1&amp;y=2"`) {
		t.Errorf("result link ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, "播放") {
		t.Errorf("play action missing:\n%s", got)
	}
}

// TestRenderResultsEmpty asserts the empty-results placeholder renders when a
// keyword has no matches, still without JavaScript.
func TestRenderResultsEmpty(t *testing.T) {
	got := render(t, SearchPage{SiteName: "看剧站", Keyword: "无结果"})

	if !strings.Contains(got, "没有找到相关内容，换个词试试") {
		t.Errorf("empty-results placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<b>0</b>`) {
		t.Errorf("zero result count missing from summary:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty-results first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRateLimited asserts the rate-limit alert renders server-side
// (title + description) and falls back to the hot-word rail, without JS.
func TestRenderRateLimited(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:    "看剧站",
		Keyword:     "太快",
		RateLimited: true,
		RetryAfter:  3,
		HotWords:    []string{"热门"},
	})

	if !strings.Contains(got, "搜索太快了") {
		t.Errorf("rate-limit title missing:\n%s", got)
	}
	if !strings.Contains(got, "请求过于频繁，请稍后再试。下方热搜仍可点，或改用 AI / 片库浏览。") {
		t.Errorf("rate-limit description missing:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("rate-limit alert role missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=%E7%83%AD%E9%97%A8">热门</a>`) {
		t.Errorf("rate-limited state must still render hot words:\n%s", got)
	}
	if strings.Contains(got, "搜索结果") {
		t.Errorf("rate-limited state must not render the results summary:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("rate-limited first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRateLimitedAIFallback asserts the rate-limit alert renders the
// server-side "改用 AI 智能搜" link to /ai-chat?wd=... when AISearchEnabled is
// set (v11 search.twig srch_rate_acts), and omits it otherwise.
func TestRenderRateLimitedAIFallback(t *testing.T) {
	on := render(t, SearchPage{
		SiteName:        "看剧站",
		Keyword:         "a&b",
		RateLimited:     true,
		AISearchEnabled: true,
	})

	if !strings.Contains(on, "改用 AI 智能搜") {
		t.Errorf("rate-limited state must render the AI fallback link:\n%s", on)
	}
	if !strings.Contains(on, `<a class="k-btn k-btn--ghost k-btn--sm" href="/ai-chat?wd=a%26b">改用 AI 智能搜</a>`) {
		t.Errorf("rate-limited AI fallback link missing or keyword not encoded:\n%s", on)
	}
	if !strings.Contains(on, `class="k-srch__rate-acts"`) {
		t.Errorf("rate-limit acts wrapper missing:\n%s", on)
	}

	off := render(t, SearchPage{SiteName: "看剧站", Keyword: "a&b", RateLimited: true})
	if strings.Contains(off, "改用 AI 智能搜") || strings.Contains(off, "k-srch__rate-acts") {
		t.Errorf("AI fallback link and acts wrapper must be absent when AISearchEnabled is false:\n%s", off)
	}
}

// TestRenderAISearchToggle asserts the "问 AI" links appear only when
// AISearchEnabled is set, with the keyword URL-encoded into the query.
func TestRenderAISearchToggle(t *testing.T) {
	on := render(t, SearchPage{SiteName: "看剧站", Keyword: "a&b", AISearchEnabled: true})

	if !strings.Contains(on, `<a class="k-srch__askai" href="/ai-chat?wd=a%26b">问 AI</a>`) {
		t.Errorf("ask-AI link missing or keyword not encoded:\n%s", on)
	}
	if !strings.Contains(on, "改用 AI 智能搜") {
		t.Errorf("empty-results try-AI link missing:\n%s", on)
	}

	off := render(t, SearchPage{SiteName: "看剧站", Keyword: "a&b"})
	if strings.Contains(off, "问 AI") || strings.Contains(off, "改用 AI 智能搜") {
		t.Errorf("AI links must be absent when AISearchEnabled is false:\n%s", off)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, SearchPage{
		SiteName:  "看剧站",
		Keyword:   "词",
		Canonical: "https://example.test/search?wd=a&b=2",
		Results: []Result{
			{URL: "/p/1?x=1&y=2", Name: "带参数"},
			{URL: "javascript:alert(1)", Name: "危险协议"},
			{URL: "", Pic: "javascript:alert(2)", Name: "危险图片"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/search?wd=a&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in result href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestResultHrefFallback locks the v11 result-link fallback
// (`it.url|default(_id ? url_play(_id,1,1) : '#')`) at the method level.
func TestResultHrefFallback(t *testing.T) {
	cases := []struct {
		name string
		r    Result
		want string
	}{
		{"explicit-url", Result{ID: 1, URL: "/play/1-1.html"}, "/play/1-1.html"},
		{"id-fallback", Result{ID: 42}, "/play/42/1/1.html"},
		{"no-url-no-id", Result{}, "#"},
	}
	for _, c := range cases {
		if got := c.r.Href(); got != c.want {
			t.Errorf("%s: Href() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestRenderResultHrefFallback asserts the rendered result links fall back to
// /play/{id}/1/1.html when a result has an ID but no explicit URL, and to "#"
// when it has neither — matching v11 url_play(id,1,1)/# in all three links.
func TestRenderResultHrefFallback(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "看剧站",
		Keyword:  "词",
		Results: []Result{
			{ID: 42, Name: "有编号"},
			{Name: "无编号"},
		},
	})

	if !strings.Contains(got, `href="/play/42/1/1.html"`) {
		t.Errorf("ID-only result must fall back to url_play(42,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("result without URL and ID must fall back to '#':\n%s", got)
	}
}

// TestMetaLine locks the v11 subtitle fallback
// (`it.remarks|default(it.updated_at|default(空串))`).
func TestMetaLine(t *testing.T) {
	cases := []struct {
		name string
		r    Result
		want string
	}{
		{"remarks", Result{Remarks: "更新至 10 集", UpdatedAt: "2026-12-16"}, "更新至 10 集"},
		{"updated-at", Result{UpdatedAt: "2026-12-16 12:00"}, "2026-12-16 12:00"},
		{"empty", Result{}, ""},
	}
	for _, c := range cases {
		if got := c.r.MetaLine(); got != c.want {
			t.Errorf("%s: MetaLine() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestRenderMetaLineFallback asserts the result meta line falls back to
// updated_at when remarks is empty, and that the meta <p> is always rendered
// (v11 emits `<p class="k-ais__meta">` unconditionally).
func TestRenderMetaLineFallback(t *testing.T) {
	got := render(t, SearchPage{
		SiteName: "看剧站",
		Keyword:  "词",
		Results: []Result{
			{ID: 1, Name: "A", UpdatedAt: "2026-12-16"},
			{ID: 2, Name: "B"},
		},
	})

	if !strings.Contains(got, `<p class="k-ais__meta">2026-12-16</p>`) {
		t.Errorf("meta line must fall back to updated_at:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-ais__meta"></p>`) {
		t.Errorf("meta <p> must be rendered even when remarks/updated_at are empty:\n%s", got)
	}
}

// TestDocumentTitle locks the v11 title-block fallback: explicit Title wins,
// otherwise "{keyword} - 搜索 - {site}" or "搜索 - {site}".
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    SearchPage
		want string
	}{
		{"explicit", SearchPage{Title: "显式", SiteName: "看剧站"}, "显式"},
		{"with-keyword", SearchPage{Keyword: "科幻", SiteName: "看剧站"}, "科幻 - 搜索 - 看剧站"},
		{"no-keyword", SearchPage{SiteName: "看剧站"}, "搜索 - 看剧站"},
	}
	for _, c := range cases {
		if got := c.p.DocumentTitle(); got != c.want {
			t.Errorf("%s: DocumentTitle() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestResultCount locks the summary count fallback (v11
// `_pg.total|default(_items|length)`).
func TestResultCount(t *testing.T) {
	if got := (SearchPage{Total: 5, Results: make([]Result, 2)}).ResultCount(); got != 5 {
		t.Errorf("explicit total must win: got %d, want 5", got)
	}
	if got := (SearchPage{Results: make([]Result, 3)}).ResultCount(); got != 3 {
		t.Errorf("fallback to len(Results): got %d, want 3", got)
	}
	if got := (SearchPage{}).ResultCount(); got != 0 {
		t.Errorf("empty fallback: got %d, want 0", got)
	}
}

// TestTrendingWords locks the v11 hot-word cap (slice(0, 10)).
func TestTrendingWords(t *testing.T) {
	few := []string{"a", "b"}
	if got := (SearchPage{HotWords: few}).TrendingWords(); !reflect.DeepEqual(got, few) {
		t.Errorf("short list must pass through unchanged: got %v, want %v", got, few)
	}

	many := make([]string, 11)
	for i := range many {
		many[i] = string(rune('a' + i))
	}
	got := (SearchPage{HotWords: many}).TrendingWords()
	if len(got) != 10 {
		t.Errorf("long list must be capped at 10: got %d", len(got))
	}
	if !reflect.DeepEqual(got, many[:10]) {
		t.Errorf("capped list must keep the first 10: got %v, want %v", got, many[:10])
	}
}

// TestPosterURL locks the poster fallback to the built-in placeholder.
func TestPosterURL(t *testing.T) {
	if got := (Result{Pic: "/img/1.jpg"}).PosterURL(); got != "/img/1.jpg" {
		t.Errorf("explicit pic: got %q", got)
	}
	if got := (Result{}).PosterURL(); got != placeholderPoster {
		t.Errorf("empty pic fallback: got %q, want %q", got, placeholderPoster)
	}
}

// TestSearchPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a stable round-trip.
func TestSearchPageJSONContract(t *testing.T) {
	p := SearchPage{
		SiteName:        "看剧站",
		Title:           "搜索",
		Description:     "示例描述",
		Canonical:       "https://example.test/search",
		Robots:          "index,follow",
		Lang:            "zh-Hans",
		Keyword:         "科幻",
		HotWords:        []string{"热门", "科幻"},
		Results:         []Result{{ID: 1, URL: "/play/1-1.html", Pic: "/img/1.jpg", Name: "第一集", Remarks: "10 集", UpdatedAt: "2026-12-16"}},
		Total:           42,
		Page:            1,
		TotalPages:      3,
		RateLimited:     true,
		RetryAfter:      3,
		AISearchEnabled: true,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","title":"搜索","description":"示例描述","canonical":"https://example.test/search","robots":"index,follow","lang":"zh-Hans","keyword":"科幻","hot_words":["热门","科幻"],"results":[{"id":1,"url":"/play/1-1.html","pic":"/img/1.jpg","name":"第一集","remarks":"10 集","updated_at":"2026-12-16"}],"total":42,"page":1,"total_pages":3,"rate_limited":true,"retry_after":3,"ai_search_enabled":true}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back SearchPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestSearchPageJSONDefaultOmitted locks the default: an empty search page
// omits every optional field from the wire and still renders the hot-word
// initial state.
func TestSearchPageJSONDefaultOmitted(t *testing.T) {
	p := SearchPage{SiteName: "看剧站"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{"keyword", "hot_words", "results", "rate_limited", "ai_search_enabled"} {
		if strings.Contains(string(b), key) {
			t.Errorf("zero-value field %q must be omitted, got: %s", key, b)
		}
	}

	got := render(t, p)
	if !strings.Contains(got, "库内暂无热门片，直接输入关键词吧") {
		t.Errorf("default page must render the hot-word initial state:\n%s", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("search.html"). A rename here breaks the package Render lookup.
func TestTemplateName(t *testing.T) {
	if searchTmpl.Name() != "search.html" {
		t.Errorf("template base name = %q, want %q", searchTmpl.Name(), "search.html")
	}
	if searchTmpl.Lookup("search.html") == nil {
		t.Errorf("Lookup(%q) is nil", "search.html")
	}
	if searchTmpl.Lookup("hotwords") == nil {
		t.Errorf("Lookup(%q) is nil", "hotwords")
	}
}
