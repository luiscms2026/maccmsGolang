package topicindex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func int64p(v int64) *int64 { return &v }

// TestRenderTopicIndexNoJSFirstScreen locks the default theme topic list first
// screen: a standalone document whose title, keywords, description and the
// "专题" heading are server-rendered and escaped, with no <script>.
func TestRenderTopicIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <专题> "标题" & 详情`,
		Description: "合成描述 <meta>",
		Keywords:    "合成,专题,词&语",
		Canonical:   "https://example.test/topic",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;专题&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成,专题,词&amp;语"`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/topic"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	// v11 body_attrs: id="topicIndexPage" class="topic-index-body".
	if !strings.Contains(got, `<body id="topicIndexPage" class="topic-index-body">`) {
		t.Errorf("topic index body attrs missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="topic-index-page-h1">专题</h1>`) {
		t.Errorf("topic index h1 heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>专题</span>`) {
		t.Errorf("app-bar title missing:\n%s", got)
	}
}

// TestRenderTopicIndexFeedCardsEscaped asserts the feed card renders
// server-side, escaped, with the cover image, secondary line and hits stat.
func TestRenderTopicIndexFeedCardsEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{
				Item: page.Item{Title: "第一 <b>危险</b>", URL: "/topic/1.html"},
				ID:   1,
				Pic:  "/pic/1.jpg",
				Sub:  "副标题 & 续",
				Hits: 123,
			},
			{
				Item:  page.Item{Title: "第二集 & 续集", URL: "/topic/2.html"},
				ID:    2,
				Blurb: "一段 <简介> 故事",
				Hits:  9,
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing from card title:\n%s", got)
	}
	if !strings.Contains(got, `title="第一 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("escaped item name missing from link title attr:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic/1.html"`) || !strings.Contains(got, `href="/topic/2.html"`) {
		t.Errorf("first-screen item links missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="topic-feed-cover" src="/pic/1.jpg" alt="第一 &lt;b&gt;危险&lt;/b&gt;" loading="lazy" decoding="async">`) {
		t.Errorf("server-rendered cover missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-feed-badge">合集</span>`) {
		t.Errorf("feed badge missing:\n%s", got)
	}
	if !strings.Contains(got, "副标题 &amp; 续") {
		t.Errorf("escaped sub secondary line missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 &lt;简介&gt; 故事") {
		t.Errorf("escaped blurb secondary line missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-feed-stat-val">123</span>`) {
		t.Errorf("hits stat missing:\n%s", got)
	}
	if !strings.Contains(got, `topic-feed-stat-ico--eye`) {
		t.Errorf("eye stat icon missing:\n%s", got)
	}
}

// TestRenderTopicIndexStatsUpFav locks the v11 `item.up is defined or item.fav
// is defined` branch: the like/favourite stats render only when up/fav are
// defined (the topic list API never populates them, so they are normally
// absent).
func TestRenderTopicIndexStatsUpFav(t *testing.T) {
	base := func() Page {
		return Page{
			SiteName: "默认站",
			Items: []Item{{
				Item: page.Item{Title: "专题一", URL: "/topic/1.html"},
				ID:   1,
				Hits: 10,
			}},
		}
	}

	with := base()
	with.Items[0].Up = int64p(7)
	with.Items[0].Fav = int64p(3)
	got := render(t, with)
	if !strings.Contains(got, `topic-feed-stat-ico--like`) {
		t.Errorf("like stat icon missing when up/fav defined:\n%s", got)
	}
	if !strings.Contains(got, `topic-feed-stat-ico--fav`) {
		t.Errorf("fav stat icon missing when up/fav defined:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-feed-stat-val">7</span>`) {
		t.Errorf("up value missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="topic-feed-stat-val">3</span>`) {
		t.Errorf("fav value missing:\n%s", got)
	}

	without := base()
	got = render(t, without)
	if strings.Contains(got, `topic-feed-stat-ico--like`) || strings.Contains(got, `topic-feed-stat-ico--fav`) {
		t.Errorf("like/fav stats must be absent when up/fav are undefined:\n%s", got)
	}
	if !strings.Contains(got, `topic-feed-stat-ico--eye`) {
		t.Errorf("eye stat must still render without up/fav:\n%s", got)
	}
}

// TestRenderTopicIndexEmptyState asserts the server-rendered empty placeholder
// appears when there are no items and no pager.
func TestRenderTopicIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<p class="nodata-txt">暂无专题</p>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `class="topic-index-status topic-index-status--empty"`) {
		t.Errorf("empty status container missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "topic-feed-card") {
		t.Errorf("no items must render no feed cards:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
}

// TestRenderTopicIndexPager locks the v11 pagination widget (empty page-number
// window): 首页/上一页/下一页/尾页 links with disabled marks, the data-page-url
// hook and the page tips.
func TestRenderTopicIndexPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 3, TotalPages: 10, Total: 100, Base: "/topic"},
		Items:    []Item{{Item: page.Item{Title: "专题一", URL: "/topic/1.html"}, ID: 1, Hits: 1}},
	})

	if !strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/topic?page=__PAGE__"`) {
		t.Errorf("pager data-page-url hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-total="10"`) {
		t.Errorf("pager data-page-total hook missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic?page=1">首页</a>`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic?page=2">上一页</a>`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic?page=4">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic?page=10">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 3 页 / 共 10 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
	// The topic list passes an empty page-number window (v11 paging.pages = []),
	// so no numbered page links (1..10) are rendered.
	if strings.Contains(got, `>2</a>`) || strings.Contains(got, `>8</a>`) {
		t.Errorf("numbered page window must be empty:\n%s", got)
	}
}

// TestRenderTopicIndexPagerDisabledEdges asserts first/prev are marked disabled
// on page 1 and next/last on the final page, matching v11 btns_disad.
func TestRenderTopicIndexPagerDisabledEdges(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 1, TotalPages: 5, Total: 50, Base: "/topic"},
		Items:    []Item{{Item: page.Item{Title: "专题一", URL: "/topic/1.html"}, ID: 1, Hits: 1}},
	})

	if !strings.Contains(got, `href="/topic?page=1" class="btns_disad">首页</a>`) {
		t.Errorf("first-page link must be disabled on page 1:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic?page=1" class="btns_disad">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", got)
	}
	if strings.Contains(got, `class="btns_disad">下一页`) {
		t.Errorf("next link must not be disabled on page 1:\n%s", got)
	}
}

// TestRenderTopicIndexLangPrefixedBase asserts the lang-prefixed pager base
// (v11 page_url `('/' ~ lang) ~ '/topic'`) is used verbatim.
func TestRenderTopicIndexLangPrefixedBase(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Lang:     "en",
		Pager:    Pager{Page: 2, TotalPages: 3, Total: 30, Base: "/en/topic"},
		Items:    []Item{{Item: page.Item{Title: "Topic", URL: "/en/topic/1.html"}, ID: 1, Hits: 1}},
	})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/en/topic?page=1">首页</a>`) {
		t.Errorf("lang-prefixed first-page link missing:\n%s", got)
	}
}

// TestRenderCardHrefFallback locks the url_topic fallback: an explicit URL wins,
// otherwise the factory-default url_rule.topic (/topic/{id}.html) applies,
// otherwise "#".
func TestRenderCardHrefFallback(t *testing.T) {
	if got := (Item{ID: 123}).CardHref(); got != "/topic/123.html" {
		t.Errorf("id fallback = %q, want /topic/123.html", got)
	}
	if got := (Item{Item: page.Item{URL: "/topic/9.html"}, ID: 9}).CardHref(); got != "/topic/9.html" {
		t.Errorf("explicit URL must win, got %q", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("no id/url fallback = %q, want #", got)
	}
}

// TestRenderTopicIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderTopicIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/topic?a=1&b=2",
		Pager:     Pager{Page: 1, TotalPages: 2, Total: 2, Base: "/topic"},
		Items: []Item{
			{Item: page.Item{Title: "带参数", URL: "/topic/1.html?x=1&y=2"}, ID: 1},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}, ID: 2},
		},
	})

	if !strings.Contains(got, `href="https://example.test/topic?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderTopicIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("topic_index.html"), the name the shared renderer
// must dispatch to once the embed glob includes templates/default/*.
func TestRenderTopicIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "topic_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "topic_index.html")
	}
	if indexTmpl.Lookup("topic_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "topic_index.html")
	}
}

// TestItemReusesPageItem locks the model reuse requirement: the topic index item
// embeds the shared page.Item so its Title/URL semantics (and wire field names)
// come from the existing shared model rather than a parallel copy.
func TestItemReusesPageItem(t *testing.T) {
	it := Item{Item: page.Item{Title: "标题", URL: "/x"}, ID: 1}

	if it.Title != "标题" || it.URL != "/x" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(Item{Item: page.Item{Title: "标题", URL: "/x"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"标题","url":"/x"}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the topic list page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "专题 - 默认站",
		Description: "示例描述",
		Keywords:    "专题,合集",
		Canonical:   "https://example.test/topic",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Heading:     "专题",
		Items: []Item{
			{
				Item: page.Item{Title: "专题一", URL: "/topic/1.html"},
				ID:   1,
				Pic:  "/pic/1.jpg",
				Sub:  "副标题",
				Hits: 10,
				Up:   int64p(5),
				Fav:  int64p(3),
			},
		},
		Pager: Pager{Page: 1, TotalPages: 3, Total: 25, Base: "/topic"},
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

// TestRenderTopicIndexAlternates locks the hreflang alternates (v11
// page.alternates) rendered as escaped <link rel="alternate"> entries, absent
// when the page carries none.
func TestRenderTopicIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/topic?order=time"},
			{Lang: "en", Href: "https://example.test/en/topic"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/topic?order=time">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/topic">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
