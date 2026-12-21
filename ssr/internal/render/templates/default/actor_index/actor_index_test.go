package actorindex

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

// TestRenderActorIndexNoJSFirstScreen locks the default theme actor index first
// screen: a standalone document whose title, keywords, description, canonical
// and robots are server-rendered and escaped, with no <script>, an 演员 <h1>
// and the catalog data-mid="8" marker.
func TestRenderActorIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <演员> "标题" & 详情`,
		Keywords:    "合成,关键词,词&语",
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/actor",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情 - 默认站"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成,关键词,词&amp;语"`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/actor"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="title">演员</h1>`) {
		t.Errorf("演员 heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `data-mid="8"`) {
		t.Errorf("catalog identity data-mid missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<演员>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderActorIndexAlternates locks the hreflang alternates (v11
// page.alternates) rendered as escaped <link rel="alternate"> entries, absent
// when the page carries none.
func TestRenderActorIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/actor?x=1&y=2"},
			{Lang: "en", Href: "https://example.test/en/actor"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/actor?x=1&amp;y=2">`) {
		t.Errorf("zh-Hans alternate missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/actor">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}

// TestDocumentTitleFallback locks the v11 title rule: issue #595 renders
// `seo.actor.name - site.name` with no page suffix, and the fallback is
// "演员 - {site}" (and bare "演员" when the site name is absent).
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{Title: "明星", SiteName: "默认站"}).DocumentTitle(); got != "明星 - 默认站" {
		t.Errorf("explicit title + site = %q, want %q", got, "明星 - 默认站")
	}
	if got := (Page{SiteName: "默认站"}).DocumentTitle(); got != "演员 - 默认站" {
		t.Errorf("fallback title = %q, want %q", got, "演员 - 默认站")
	}
	if got := (Page{}).DocumentTitle(); got != "演员" {
		t.Errorf("bare fallback title = %q, want %q", got, "演员")
	}
}

// TestFiltersLockV11Values locks the five v11 actor filter dimensions and their
// value sets (issue #809), including the 天枰座 spelling and 0-9 letter bucket.
func TestFiltersLockV11Values(t *testing.T) {
	fs := (Page{}).Filters()
	if len(fs) != 5 {
		t.Fatalf("filter count = %d, want 5", len(fs))
	}
	wantKeys := []string{"sex", "blood", "area", "starsign", "letter"}
	wantCounts := map[string]int{"sex": 2, "blood": 4, "area": 12, "starsign": 12, "letter": 27}
	for i, f := range fs {
		if f.Key != wantKeys[i] {
			t.Errorf("filter[%d].Key = %q, want %q", i, f.Key, wantKeys[i])
		}
		if len(f.Values) != wantCounts[f.Key] {
			t.Errorf("filter %q value count = %d, want %d", f.Key, len(f.Values), wantCounts[f.Key])
		}
	}
	if fs[1].Values[0] != "A" || fs[1].Values[2] != "AB" || fs[1].Values[3] != "O" {
		t.Errorf("blood values not verbatim: %v", fs[1].Values)
	}
	if fs[2].Values[0] != "中国内地" || fs[2].Values[11] != "其他" {
		t.Errorf("area values not verbatim: %v", fs[2].Values)
	}
	if fs[3].Values[6] != "天枰座" {
		t.Errorf("starsign value[6] = %q, want v11 天枰座", fs[3].Values[6])
	}
	if fs[4].Values[0] != "A" || fs[4].Values[26] != "0-9" {
		t.Errorf("letter values not verbatim: first=%q last=%q", fs[4].Values[0], fs[4].Values[26])
	}
}

// TestRenderActorIndexFilterBar locks the server-rendered filter bar: all five
// dimensions render with their labels and 全部 reset links; the selected value
// is highlighted and filter links preserve the other selections with escaped
// query strings.
func TestRenderActorIndexFilterBar(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/actor",
		Query:    map[string]string{"blood": "AB", "letter": "0-9"},
	})

	for _, key := range []string{"sex", "blood", "area", "starsign", "letter"} {
		if !strings.Contains(got, `data-filter="`+key+`"`) {
			t.Errorf("filter dimension %q missing:\n%s", key, got)
		}
	}
	if !strings.Contains(got, `<span class="text_muted">性别</span>`) ||
		!strings.Contains(got, `<span class="text_muted">血型</span>`) ||
		!strings.Contains(got, `<span class="text_muted">地区</span>`) ||
		!strings.Contains(got, `<span class="text_muted">星座</span>`) ||
		!strings.Contains(got, `<span class="text_muted">字母</span>`) {
		t.Errorf("filter labels missing:\n%s", got)
	}

	// blood=AB is the current selection: its value link is highlighted and the
	// 全部 reset link drops only blood while preserving letter=0-9.
	if !strings.Contains(got, `<li class="hl"><a href="/actor?blood=AB&amp;letter=0-9">AB</a></li>`) {
		t.Errorf("selected blood value not highlighted with escaped URL:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/actor?letter=0-9">全部</a>`) {
		t.Errorf("blood 全部 reset link must preserve letter=0-9:\n%s", got)
	}
	// sex is unselected: its 全部 link is highlighted and a value link keeps
	// blood=AB and letter=0-9 while adding sex=男.
	if !strings.Contains(got, `<li class="hl"><a href="/actor?blood=AB&amp;letter=0-9">全部</a></li>`) {
		t.Errorf("unselected sex 全部 link not highlighted:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=AB&amp;letter=0-9&amp;sex=%E7%94%B7"`) {
		t.Errorf("sex value link must add sex=男 while preserving other filters:\n%s", got)
	}
}

// TestRenderActorIndexChineseFilterValues asserts the Chinese filter value text
// (area and starsign) is rendered verbatim and escaped, so the filter bar is
// readable without JavaScript.
func TestRenderActorIndexChineseFilterValues(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Base: "/actor"})

	if !strings.Contains(got, "中国内地") || !strings.Contains(got, "中国港台") || !strings.Contains(got, "其他") {
		t.Errorf("area values missing:\n%s", got)
	}
	if !strings.Contains(got, "白羊座") || !strings.Contains(got, "天枰座") || !strings.Contains(got, "双鱼座") {
		t.Errorf("starsign values missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderActorIndexGridEscaped asserts the actor card grid (vod_box mid=8)
// renders server-side: portrait thumb, remarks badge and title, escaped, with
// real actor links and no JavaScript, and no vod-only badges (收藏/主演).
func TestRenderActorIndexGridEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{Item: page.Item{Title: "张三 <b>危险</b>", URL: "/actor/1.html"}, Remarks: "内地", Sub: "美国 & 中国", Thumb: "/pic/1.jpg"},
			{Item: page.Item{Title: "李四 & 王五", URL: "/actor/2.html"}},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "张三 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "李四 &amp; 王五") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor/1.html"`) || !strings.Contains(got, `href="/actor/2.html"`) {
		t.Errorf("first-screen actor links missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="张三 &lt;b&gt;危险&lt;/b&gt;" loading="lazy">`) {
		t.Errorf("server-rendered portrait thumb missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">内地</span>`) {
		t.Errorf("portrait remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "美国 &amp; 中国") {
		t.Errorf("escaped subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist vodlist_wi mac-catalog-show__grid vod-show-grid"`) {
		t.Errorf("actor grid class missing:\n%s", got)
	}
	// v11 issue #1292: actor (mid=8) cards must not render vod-only widgets.
	for _, banned := range []string{"mac_fav_star", "主演", "mac_badge_serial", "已完结"} {
		if strings.Contains(got, banned) {
			t.Errorf("vod-only widget %q must not appear on actor cards:\n%s", banned, got)
		}
	}
}

// TestRenderActorIndexEmptyState asserts the server-rendered empty placeholder
// appears when there are no actors, without JavaScript and without item rows.
func TestRenderActorIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Base: "/actor"})

	if !strings.Contains(got, `<div class="mac-catalog-show__empty"><span>暂无内容</span></div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "vodlist_item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
}

// TestRenderActorIndexPager locks the v11 pagination.twig pager (empty page
// window): 首页/上一页/下一页/尾页 links and the tips, with the page query
// merged onto the current filter selection and the URL escaped.
func TestRenderActorIndexPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/actor",
		Query:    map[string]string{"blood": "A"},
		Pager:    Pager{Page: 3, TotalPages: 10, Total: 100},
		Items:    []Item{{Item: page.Item{Title: "张三", URL: "/actor/1.html"}}},
	})

	if !strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=A&amp;page=1">首页</a>`) {
		t.Errorf("first-page link missing or filter not preserved:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=A&amp;page=2">上一页</a>`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=A&amp;page=4">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=A&amp;page=10">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 3 页 / 共 10 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
	// v11 actor index passes an empty page-number window: no numbered page links.
	if strings.Contains(got, `<li class="active">`) {
		t.Errorf("actor pager must not render a page-number window:\n%s", got)
	}
}

// TestRenderActorIndexPagerDisabledEdges asserts first/prev are marked disabled
// on page 1 and next/last on the final page, matching v11 btns_disad.
func TestRenderActorIndexPagerDisabledEdges(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Base:     "/actor",
		Query:    map[string]string{"blood": "A"},
		Pager:    Pager{Page: 1, TotalPages: 5, Total: 50},
		Items:    []Item{{Item: page.Item{Title: "张三", URL: "/actor/1.html"}}},
	})

	if !strings.Contains(got, `href="/actor?blood=A&amp;page=1" class="btns_disad">首页</a>`) {
		t.Errorf("first-page link must be disabled on page 1:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor?blood=A&amp;page=1" class="btns_disad">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", got)
	}
	if strings.Contains(got, `class="btns_disad">下一页`) {
		t.Errorf("next link must not be disabled on page 1:\n%s", got)
	}

	last := render(t, Page{
		SiteName: "默认站",
		Base:     "/actor",
		Pager:    Pager{Page: 5, TotalPages: 5, Total: 50},
		Items:    []Item{{Item: page.Item{Title: "张三", URL: "/actor/1.html"}}},
	})
	if !strings.Contains(last, `href="/actor?page=5" class="btns_disad">下一页</a>`) {
		t.Errorf("next link must be disabled on the last page:\n%s", last)
	}
	if !strings.Contains(last, `href="/actor?page=5" class="btns_disad">尾页</a>`) {
		t.Errorf("last-page link must be disabled on the last page:\n%s", last)
	}
}

// TestRenderActorIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderActorIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/?a=1&b=2",
		Base:      "/actor",
		Query:     map[string]string{"blood": "A", "letter": "0-9"},
		Items: []Item{
			{Item: page.Item{Title: "带参数", URL: "/actor/1?x=1&y=2"}},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/actor/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderActorIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("actor_index.html"), the name the shared renderer
// must dispatch to once the embed glob includes templates/default/actor_index/*.
func TestRenderActorIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "actor_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "actor_index.html")
	}
	if indexTmpl.Lookup("actor_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "actor_index.html")
	}
}

// TestItemReusesPageItem locks the model reuse requirement: the actor index
// item embeds the shared page.Item so its Title/URL semantics (and wire field
// names) come from the existing shared model rather than a parallel copy.
func TestItemReusesPageItem(t *testing.T) {
	it := Item{Item: page.Item{Title: "张三", URL: "/actor/1.html"}, Remarks: "内地"}

	if it.Title != "张三" || it.URL != "/actor/1.html" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"张三","url":"/actor/1.html","remarks":"内地"}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for actor pages must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "演员 - 默认站",
		Keywords:    "演员,明星",
		Description: "示例描述",
		Canonical:   "https://example.test/actor",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Base:        "/actor",
		Query:       map[string]string{"blood": "A", "letter": "0-9"},
		Items: []Item{
			{Item: page.Item{Title: "张三", URL: "/actor/1.html"}, Remarks: "内地", Thumb: "/pic/1.jpg"},
		},
		Pager: Pager{Page: 1, TotalPages: 3, Total: 25},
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
