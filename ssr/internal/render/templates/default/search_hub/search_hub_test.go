package searchhub

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p SearchHubPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderHubNoJSFirstScreen locks the default theme search landing page
// first screen: a standalone document whose title, SEO metadata, GET search
// form and hot-word chips are served server-side, readable and submittable
// without JavaScript.
func TestRenderHubNoJSFirstScreen(t *testing.T) {
	got := render(t, SearchHubPage{
		SiteName:    "默认站",
		Title:       "搜索 - 默认站",
		Keywords:    "影视资源,默认站,在线观看",
		Description: "关于「影视资源」的搜索结果。默认站",
		Canonical:   "https://example.test/search/hub",
		Robots:      "index,follow",
		HotWords: []HotWord{
			{Keyword: "合成", Href: "/search?wd=%E5%90%88%E6%88%90"},
			{Keyword: "综艺", Href: "/search?wd=%E7%BB%BC%E8%89%BA"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}

	// The first-screen content — form, submit and hot words — is present in
	// the raw server HTML, not injected by JavaScript.
	if !strings.Contains(got, `<form class="search-hub" id="searchHubForm" method="get" action="/search">`) {
		t.Errorf("search form missing or wrong action:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" name="wd" id="searchHubWd"`) {
		t.Errorf("search wd input missing:\n%s", got)
	}
	if !strings.Contains(got, `<button data-lang="string_search" type="submit">搜索</button>`) {
		t.Errorf("search submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="search-hub__section-title" id="searchHubHistoryTitle" data-lang="string_search_history">搜索历史</h2>`) {
		t.Errorf("search history section head missing:\n%s", got)
	}

	// Hot words are server-rendered links to the search page.
	if !strings.Contains(got, `<a href="/search?wd=%E5%90%88%E6%88%90">合成</a>`) {
		t.Errorf("first hot word chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/search?wd=%E7%BB%BC%E8%89%BA">综艺</a>`) {
		t.Errorf("second hot word chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="search-hub-hot">`) {
		t.Errorf("hot word rail missing:\n%s", got)
	}

	// Metadata.
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>搜索 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="影视资源,默认站,在线观看">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="关于「影视资源」的搜索结果。默认站">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/search/hub"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	// The history section is hidden on the first screen (filled by
	// search-history.js); the form is a native GET form that submits without
	// any script.
	if !strings.Contains(got, `<section class="search-hub__section search-hub__history" id="searchHubHistory" hidden`) {
		t.Errorf("history section must be hidden on first screen:\n%s", got)
	}
}

// TestRenderHubEscapesTitle asserts the document title is escaped in <title>.
func TestRenderHubEscapesTitle(t *testing.T) {
	const title = `搜索：合成 <影片> "标题" & 详情 - 默认站`
	got := render(t, SearchHubPage{SiteName: "默认站", Title: title})

	const escaped = "搜索：合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情 - 默认站"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderHubEscapesContent asserts every user-supplied value — hot word
// keyword, hot word href, input placeholder and the ask_ai label — is escaped
// server-side, links are escaped, and unsafe URL schemes are neutralized by
// html/template.
func TestRenderHubEscapesContent(t *testing.T) {
	got := render(t, SearchHubPage{
		SiteName:    "默认站",
		Placeholder: `搜"影"<片>&剧`,
		AskAI:       AskAI{URL: "https://example.test/ai-chat?from=hub&auto=1", Label: `问<b>AI</b>"助手"`},
		HotWords: []HotWord{
			{Keyword: "第一 <b>词</b>", Href: "/search?wd=a&b=c"},
			{Keyword: "危险", Href: "javascript:alert(1)"},
		},
	})

	// Hot word keyword escaped in text context.
	if strings.Contains(got, "<b>词</b>") {
		t.Errorf("hot word markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一 &lt;b&gt;词&lt;/b&gt;") {
		t.Errorf("escaped hot word missing:\n%s", got)
	}
	// Ampersand in href escaped in attribute context.
	if !strings.Contains(got, `href="/search?wd=a&amp;b=c"`) {
		t.Errorf("ampersand in hot word href not escaped:\n%s", got)
	}
	// Unsafe URL scheme neutralized, never emitted verbatim.
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// Placeholder escaped in attribute context.
	if strings.Contains(got, `<片>`) {
		t.Errorf("placeholder markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "搜&#34;影&#34;&lt;片&gt;&amp;剧") {
		t.Errorf("escaped placeholder missing:\n%s", got)
	}
	// ask_ai label escaped in text context and URL escaped in attribute.
	if strings.Contains(got, `<b>AI</b>`) {
		t.Errorf("ask_ai label markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `问&lt;b&gt;AI&lt;/b&gt;&#34;助手&#34;`) {
		t.Errorf("escaped ask_ai label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-ai-url="https://example.test/ai-chat?from=hub&amp;auto=1"`) {
		t.Errorf("ask_ai url not escaped in attribute:\n%s", got)
	}
}

// TestRenderHubEmptyState asserts the hot-word rail is omitted when there are
// no hot words (v11 `{% if hot_words %}`), while the search form still
// renders so the first screen stays functional.
func TestRenderHubEmptyState(t *testing.T) {
	got := render(t, SearchHubPage{SiteName: "默认站"})

	if strings.Contains(got, "search-hub-hot") {
		t.Errorf("hot word rail must be omitted with no hot words:\n%s", got)
	}
	if !strings.Contains(got, `<form class="search-hub" id="searchHubForm"`) {
		t.Errorf("search form must still render on empty state:\n%s", got)
	}
	if !strings.Contains(got, `id="searchHubWd"`) {
		t.Errorf("search input must still render on empty state:\n%s", got)
	}
}

// TestRenderHubAskAI asserts the「问AI」entry (checkbox, label, data-ai-url and
// search-hub.js) is emitted only when ask_ai is present (v11 `{% if ask_ai %}`).
func TestRenderHubAskAI(t *testing.T) {
	with := render(t, SearchHubPage{
		SiteName: "默认站",
		AskAI:    AskAI{URL: "https://example.test/ai-chat", Label: "问AI"},
	})
	for _, want := range []string{
		`data-ai-url="https://example.test/ai-chat"`,
		`<input type="checkbox" id="searchHubAskAi" autocomplete="off">`,
		`<span>问AI</span>`,
		`<script src="/theme/default/js/search-hub.js"></script>`,
	} {
		if !strings.Contains(with, want) {
			t.Errorf("ask_ai entry missing %s:\n%s", want, with)
		}
	}

	without := render(t, SearchHubPage{SiteName: "默认站"})
	for _, want := range []string{"searchHubAskAi", "data-ai-url", "search-hub.js", "问AI"} {
		if strings.Contains(without, want) {
			t.Errorf("ask_ai entry must be absent when disabled, found %s:\n%s", want, without)
		}
	}
}

// TestRenderHubTitleFallback locks the <title> fallback chain: explicit Title,
// then「搜索 - site.name」, then bare「搜索」.
func TestRenderHubTitleFallback(t *testing.T) {
	explicit := render(t, SearchHubPage{SiteName: "默认站", Title: "自定义标题"})
	if !strings.Contains(explicit, `<title>自定义标题</title>`) {
		t.Errorf("explicit title not used:\n%s", explicit)
	}

	fallback := render(t, SearchHubPage{SiteName: "默认站"})
	if !strings.Contains(fallback, `<title>搜索 - 默认站</title>`) {
		t.Errorf("title fallback「搜索 - site.name」missing:\n%s", fallback)
	}

	bare := render(t, SearchHubPage{})
	if !strings.Contains(bare, `<title>搜索</title>`) {
		t.Errorf("bare title fallback「搜索」missing:\n%s", bare)
	}
}

// TestSearchHubPageJSONContract locks the wire shape the internal page API
// must produce: field names and a marshal→unmarshal round trip.
func TestSearchHubPageJSONContract(t *testing.T) {
	p := SearchHubPage{
		SiteName:     "默认站",
		Title:        "搜索 - 默认站",
		Keywords:     "影视资源,默认站,在线观看",
		Description:  "关于「影视资源」的搜索结果。默认站",
		Canonical:    "https://example.test/search/hub",
		Robots:       "index,follow",
		Lang:         "zh-Hans",
		SearchAction: "/search",
		Placeholder:  "搜索影片、文章、漫画",
		SubmitLabel:  "搜索",
		AskAI:        AskAI{URL: "https://example.test/ai-chat", Label: "问AI"},
		HotWords: []HotWord{
			{Keyword: "合成", Href: "/search?wd=%E5%90%88%E6%88%90"},
		},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, want := range []string{
		`"site_name":"默认站"`,
		`"title":"搜索 - 默认站"`,
		`"keywords":"影视资源,默认站,在线观看"`,
		`"description":"关于「影视资源」的搜索结果。默认站"`,
		`"canonical":"https://example.test/search/hub"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"search_action":"/search"`,
		`"placeholder":"搜索影片、文章、漫画"`,
		`"submit_label":"搜索"`,
		`"ask_ai":{"url":"https://example.test/ai-chat","label":"问AI"}`,
		`"hot_words":[{"keyword":"合成","href":"/search?wd=%E5%90%88%E6%88%90"}]`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("marshaled JSON missing %s:\n%s", want, s)
		}
	}

	var back SearchHubPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderHubTemplateName locks the embedded template base name used by
// ParseFS, so future render.Render dispatch can look it up by "search_hub.html".
func TestRenderHubTemplateName(t *testing.T) {
	if hubTmpl.Name() != "search_hub.html" {
		t.Errorf("template base name = %q, want %q", hubTmpl.Name(), "search_hub.html")
	}
}

// TestRenderSearchHubAlternates locks the hreflang alternates on the search hub.
func TestRenderSearchHubAlternates(t *testing.T) {
	got := render(t, SearchHubPage{
		SiteName:   "默认站",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/search/hub"}, {Lang: "en", Href: "https://example.test/en/search/hub"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/search/hub">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/search/hub">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	bare := render(t, SearchHubPage{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
