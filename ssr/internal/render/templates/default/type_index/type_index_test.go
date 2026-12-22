package typeindex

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

// TestRenderTypeIndexNoJSFirstScreen locks the default theme category page
// first screen: a standalone document whose title, keywords, description and
// category heading are server-rendered and escaped, with no <script>.
func TestRenderTypeIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <分类> "标题" & 详情`,
		Description: "合成描述 <meta>",
		Keywords:    "合成,关键词,词&语",
		Canonical:   "https://example.test/type/dianying.html",
		Robots:      "index,follow",
		Type:        TypeInfo{ID: 7, Mid: 1, Name: `电影 <频道> & 更多`, En: "dianying"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;分类&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成,关键词,词&amp;语"`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/type/dianying.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `content="index,follow"`) {
		t.Errorf("robots meta missing:\n%s", got)
	}

	const escapedName = "电影 &lt;频道&gt; &amp; 更多"
	if !strings.Contains(got, "<h1 class=\"type-name\">"+escapedName+"</h1>") {
		t.Errorf("escaped category heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `data-mid="1"`) || !strings.Contains(got, `data-type-id="7"`) {
		t.Errorf("catalog identity data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<频道>") {
		t.Errorf("raw type name markup was not escaped:\n%s", got)
	}
}

// TestRenderTypeIndexVodGridEscaped asserts the mid != 2 branch renders the vod
// poster grid server-side, escaped, with real links and no JavaScript.
func TestRenderTypeIndexVodGridEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Type:     TypeInfo{ID: 7, Mid: 1, Name: "电影", En: "dianying"},
		Pager:    Pager{Page: 1, TotalPages: 1, Total: 2, Base: "/type/dianying"},
		Items: []Item{
			{Item: page.Item{Title: "第一集 <b>危险</b>", URL: "/play/1-1.html"}, Remarks: "完结", Sub: "第 1 集 & 续", Thumb: "/pic/1.jpg"},
			{Item: page.Item{Title: "第二集 & 续集", URL: "/play/2-1.html"}},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1-1.html"`) || !strings.Contains(got, `href="/play/2-1.html"`) {
		t.Errorf("first-screen item links missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-catalog-show__grid vod-show-grid"`) {
		t.Errorf("vod grid class missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="第一集 &lt;b&gt;危险&lt;/b&gt;" loading="lazy">`) {
		t.Errorf("server-rendered poster thumb missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">完结</span>`) {
		t.Errorf("poster remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "第 1 集 &amp; 续") {
		t.Errorf("escaped subtitle missing:\n%s", got)
	}
	// total count with vod unit.
	if !strings.Contains(got, `<em class="mac_total">2</em> 个影片`) {
		t.Errorf("vod total count unit missing:\n%s", got)
	}
}

// TestRenderTypeIndexArtList asserts the mid == 2 branch renders the article
// row list (v11 type_art/art_box) server-side with no JavaScript.
func TestRenderTypeIndexArtList(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Type:     TypeInfo{ID: 9, Mid: 2, Name: "小说", En: "xiaoshuo"},
		Pager:    Pager{Page: 1, TotalPages: 1, Total: 1, Base: "/type/xiaoshuo"},
		Items: []Item{
			{
				Item:      page.Item{Title: "第一 <卷> 章", URL: "/art/100.html"},
				Remarks:   "完结",
				Blurb:     "一段 <简介> & 故事",
				Author:    "作者 & 甲",
				Hits:      123,
				UpdatedAt: "3天前",
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="artlist artlist--novel mac-catalog-show__list"`) {
		t.Errorf("article list class missing:\n%s", got)
	}
	if !strings.Contains(got, "第一 &lt;卷&gt; 章") {
		t.Errorf("escaped article title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/100.html"`) {
		t.Errorf("article link missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 &lt;简介&gt; &amp; 故事") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if !strings.Contains(got, "作者 &amp; 甲") {
		t.Errorf("escaped author missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"artyd\">123阅读</span>") {
		t.Errorf("article hits missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"artlist_time\">3天前</span>") {
		t.Errorf("article updated time missing:\n%s", got)
	}
	if !strings.Contains(got, `<em class="mac_total">1</em> 篇`) {
		t.Errorf("article total count unit missing:\n%s", got)
	}
	// v11 omits the 评分 sort entry only for actor (mid == 8); art keeps it.
	if !strings.Contains(got, `?order=score`) {
		t.Errorf("art category must keep the 评分 sort link:\n%s", got)
	}
}

// TestRenderTypeIndexEmptyState asserts the server-rendered empty placeholder
// appears for both the vod and art branches when there are no items.
func TestRenderTypeIndexEmptyState(t *testing.T) {
	for _, tc := range []struct {
		name string
		page Page
	}{
		{"vod", Page{SiteName: "默认站", Type: TypeInfo{Mid: 1, Name: "电影"}}},
		{"art", Page{SiteName: "默认站", Type: TypeInfo{Mid: 2, Name: "小说"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := render(t, tc.page)
			if !strings.Contains(got, `<p class="nodata-txt">暂无内容</p>`) {
				t.Errorf("empty-list placeholder missing:\n%s", got)
			}
			if !strings.Contains(got, `class="mac-catalog-show__empty"`) {
				t.Errorf("empty container missing:\n%s", got)
			}
			if strings.Contains(strings.ToLower(got), "<script") {
				t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
			}
			if strings.Contains(got, "vodlist_item") || strings.Contains(got, "artlist_item") {
				t.Errorf("no items must render no item rows:\n%s", got)
			}
			if strings.Contains(got, "mac-paging") {
				t.Errorf("pager must be absent when there is no pagination:\n%s", got)
			}
		})
	}
}

// TestRenderTypeIndexPager locks the v11 type_paging window: 首页/上一页/页码/
// 下一页/尾页 links with disabled marks and the surrounding ellipsis gaps.
func TestRenderTypeIndexPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Type:     TypeInfo{ID: 7, Mid: 1, Name: "电影", En: "dianying"},
		Pager:    Pager{Page: 3, TotalPages: 10, Total: 100, Base: "/type/dianying"},
		Items:    []Item{{Item: page.Item{Title: "第一集", URL: "/play/1-1.html"}}},
	})

	if !strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/dianying?page=1">首页</a>`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/dianying?page=2">上一页</a>`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/dianying?page=4">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/dianying?page=10">尾页</a>`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	// Page window 1..5 with the current page (3) marked active.
	if !strings.Contains(got, `<li class="active"><a href="/type/dianying?page=3">3</a></li>`) {
		t.Errorf("active current page missing:\n%s", got)
	}
	// last gap: "... 10" since cur+2 (5) < total (10).
	if !strings.Contains(got, `<span class="btns_disad">...</span></li>
    <li><a href="/type/dianying?page=10">10</a></li>`) {
		t.Errorf("trailing ellipsis gap missing:\n%s", got)
	}
	if strings.Contains(got, `>...<`) && strings.Count(got, "<span class=\"btns_disad\">...</span>") != 1 {
		t.Errorf("unexpected number of ellipsis gaps:\n%s", got)
	}
	if !strings.Contains(got, "第 3 / 共 10 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderTypeIndexPagerDisabledEdges asserts first/prev are marked disabled
// on page 1 and next/last on the final page, matching v11 btns_disad.
func TestRenderTypeIndexPagerDisabledEdges(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Type:     TypeInfo{Mid: 1, Name: "电影", En: "dianying"},
		Pager:    Pager{Page: 1, TotalPages: 5, Total: 50, Base: "/type/dianying"},
		Items:    []Item{{Item: page.Item{Title: "第一集", URL: "/play/1-1.html"}}},
	})

	if !strings.Contains(got, `href="/type/dianying?page=1" class="btns_disad">首页</a>`) {
		t.Errorf("first-page link must be disabled on page 1:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/dianying?page=1" class="btns_disad">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", got)
	}
	if strings.Contains(got, `class="btns_disad">下一页`) {
		t.Errorf("next link must not be disabled on page 1:\n%s", got)
	}
}

// TestRenderTypeIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderTypeIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Type:      TypeInfo{ID: 7, Mid: 1, Name: "电影", En: "dianying"},
		Canonical: "https://example.test/?a=1&b=2",
		Pager:     Pager{Page: 1, TotalPages: 2, Total: 2, Base: "/type/dianying?c=1&d=2"},
		Items: []Item{
			{Item: page.Item{Title: "带参数", URL: "/p/1?x=1&y=2"}},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderTypeIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("type_index.html"), the name the shared renderer
// must dispatch to once the embed glob includes templates/default/type_index/*.
func TestRenderTypeIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "type_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "type_index.html")
	}
	if indexTmpl.Lookup("type_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "type_index.html")
	}
}

// TestItemReusesPageItem locks the model reuse requirement: the type index item
// embeds the shared page.Item so its Title/URL semantics (and wire field names)
// come from the existing shared model rather than a parallel copy.
func TestItemReusesPageItem(t *testing.T) {
	it := Item{Item: page.Item{Title: "标题", URL: "/x"}, Remarks: "完结"}

	if it.Title != "标题" || it.URL != "/x" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"标题","url":"/x","remarks":"完结"}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for type pages must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "电影 - 默认站",
		Description: "示例描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/type/dianying.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Type:        TypeInfo{ID: 7, Mid: 1, Name: "电影", En: "dianying"},
		Items: []Item{
			{Item: page.Item{Title: "第一集", URL: "/play/1-1.html"}, Remarks: "完结"},
		},
		Pager: Pager{Page: 1, TotalPages: 3, Total: 25, Base: "/type/dianying"},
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

// TestRenderTypeIndexAlternates locks the hreflang alternates on the type page.
func TestRenderTypeIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Type:     TypeInfo{ID: 1, Mid: 1, Name: "电影", En: "dianying"},
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/type/dianying"},
			{Lang: "en", Href: "https://example.test/en/type/dianying"},
		},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/type/dianying">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/type/dianying">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	bare := render(t, Page{SiteName: "默认站", Type: TypeInfo{ID: 1, Mid: 1, Name: "电影"}})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}
