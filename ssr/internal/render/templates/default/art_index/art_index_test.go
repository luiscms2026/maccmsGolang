package artindex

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

// TestRenderArtIndexNoJSFirstScreen locks the default theme 文章/小说频道首页
// document shell: a standalone HTML document whose title/keywords/description/
// canonical/robots are all served server-side, escaped, with no <script>.
func TestRenderArtIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <小说> "标题" & 详情`,
		Keywords:    "新闻资讯,娱乐,八卦",
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/art",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}

	const escaped = "合成 &lt;小说&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="新闻资讯,娱乐,八卦">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="page-art-channel"`) {
		t.Errorf("v11 page-art-channel body class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="art-channel"`) {
		t.Errorf("art-channel container class missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="art-channel-title">小说频道</h1>`) {
		t.Errorf("channel heading missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderArtIndexAlternates locks the hreflang alternates (v11
// page.alternates) rendered as escaped <link rel="alternate"> entries, absent
// when the page carries none.
func TestRenderArtIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/art?x=1&y=2"},
			{Lang: "en", Href: "https://example.test/en/art"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/art?x=1&amp;y=2">`) {
		t.Errorf("zh-Hans alternate missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/art">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}

	bare := render(t, Page{SiteName: "默认站"})
	if strings.Contains(bare, `rel="alternate"`) {
		t.Errorf("alternates must be absent when none are supplied:\n%s", bare)
	}
}

// TestRenderArtIndexDockAndCats asserts the 小说快捷入口 dock and the category
// chip nav render server-side with real links, escaped, without JavaScript.
func TestRenderArtIndexDockAndCats(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		TypeItems: []TypeLink{
			{ID: 11, En: "xuanhuan", Name: `玄幻 <小说> & 仙侠`, URL: "/type/xuanhuan"},
			{ID: 12, En: "dushi", Name: "都市", URL: "/type/dushi"},
		},
	})

	if !strings.Contains(got, `class="nv-dock art-channel__dock"`) {
		t.Errorf("dock nav missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#art-channel-rank"`) {
		t.Errorf("dock rank anchor missing:\n%s", got)
	}
	if !strings.Contains(got, "热门小说排行榜") {
		t.Errorf("dock rank subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `class="art-channel__cats"`) {
		t.Errorf("category nav missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/xuanhuan"`) || !strings.Contains(got, `href="/type/dushi"`) {
		t.Errorf("category chip links missing:\n%s", got)
	}
	if !strings.Contains(got, "玄幻 &lt;小说&gt; &amp; 仙侠") {
		t.Errorf("escaped category name missing:\n%s", got)
	}
	if strings.Contains(got, "<小说>") {
		t.Errorf("raw category name markup was not escaped:\n%s", got)
	}
	// The type_root exit link must not render when category chips are present.
	if strings.Contains(got, `class="art-channel__exit"`) {
		t.Errorf("exit link must not render when category chips are present:\n%s", got)
	}
}

// TestRenderArtIndexTypeRootExit asserts the 进入分类筛选 exit link renders
// when there are no category chips but a type_root exists, and drives the 更多
// links in the hot/latest section headers.
func TestRenderArtIndexTypeRootExit(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		TypeRoot: &TypeLink{ID: 2, En: "xiaoshuo", Name: "小说", URL: "/type/xiaoshuo"},
		HotItems: []ArtItem{
			{Item: page.Item{Title: "第一名", URL: "/art/1.html"}},
		},
		LatestItems: []ArtItem{
			{Item: page.Item{Title: "最新一本", URL: "/art/2.html"}},
		},
	})

	if strings.Contains(got, `class="art-channel__cats"`) {
		t.Errorf("category nav must not render without type_items:\n%s", got)
	}
	if !strings.Contains(got, `class="art-channel__exit"`) {
		t.Errorf("exit link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/xiaoshuo"`) {
		t.Errorf("exit link href missing:\n%s", got)
	}
	if !strings.Contains(got, "进入分类筛选") || !strings.Contains(got, "· 小说") {
		t.Errorf("exit link text missing:\n%s", got)
	}
	// 更多 links appear in both the hot rank and latest section headers.
	if n := strings.Count(got, `class="nv-sec__more"`); n != 2 {
		t.Errorf("expected 2 更多 links (hot + latest), got %d:\n%s", n, got)
	}
}

// TestRenderArtIndexHotRank asserts the 热门榜 section renders an ordered rank
// list with 1-based rank numbers, cover images, escaped names and the
// author→remarks→小说 subtitle fallback, without JavaScript.
func TestRenderArtIndexHotRank(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		HotItems: []ArtItem{
			{Item: page.Item{Title: "第一 <部> 小说", URL: "/art/1.html"}, Pic: "/pic/1.jpg", Author: "作者甲"},
			{Item: page.Item{Title: "第二部 & 续", URL: "/art/2.html"}, Remarks: "连载中"},
			{Item: page.Item{Title: "第三部", URL: "/art/3.html"}},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="nv-sec nv-sec--rank"`) {
		t.Errorf("hot rank section missing:\n%s", got)
	}
	if !strings.Contains(got, `class="nv-rank"`) {
		t.Errorf("rank list missing:\n%s", got)
	}
	if !strings.Contains(got, "热门榜") || !strings.Contains(got, "本周最受欢迎") {
		t.Errorf("rank section heading missing:\n%s", got)
	}
	// 1-based rank numbers.
	if !strings.Contains(got, `data-rank="1"`) || !strings.Contains(got, `data-rank="2"`) || !strings.Contains(got, `data-rank="3"`) {
		t.Errorf("1-based rank data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, "第一 &lt;部&gt; 小说") {
		t.Errorf("escaped rank name missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="nv-rank__cover" src="/pic/1.jpg" alt="" loading="lazy">`) {
		t.Errorf("rank cover image missing:\n%s", got)
	}
	// Subtitle fallback: author → remarks → 小说.
	if !strings.Contains(got, "<em>作者甲</em>") {
		t.Errorf("author subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, "<em>连载中</em>") {
		t.Errorf("remarks subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, "<em>小说</em>") {
		t.Errorf("fallback 小说 subtitle missing:\n%s", got)
	}
	if strings.Contains(got, "<部>") {
		t.Errorf("raw rank name markup was not escaped:\n%s", got)
	}
}

// TestRenderArtIndexLatestGridAndList asserts the 最新小说 section splits
// entries by cover: with-pic entries render as nv-grid cards, without-pic
// entries render as art_box text rows (blurb/author/remarks/hits/updated time),
// all server-side and escaped.
func TestRenderArtIndexLatestGridAndList(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		LatestItems: []ArtItem{
			{
				Item:      page.Item{Title: "有封面 <第一卷>", URL: "/art/10.html"},
				Pic:       "/pic/10.jpg",
				Author:    "作者甲",
				Remarks:   "完结",
				Blurb:     "简介甲",
				Hits:      120,
				UpdatedAt: "3天前",
			},
			{
				Item:      page.Item{Title: "无封面 & 续集", URL: "/art/11.html"},
				Author:    "作者乙",
				Remarks:   "连载中",
				Blurb:     "一段 <简介> & 故事",
				Hits:      88,
				UpdatedAt: "昨天",
			},
			{
				Item:    page.Item{Title: "完结作品", URL: "/art/12.html"},
				Remarks: "已完结",
				Hits:    5,
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="nv-grid"`) {
		t.Errorf("latest grid missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="nv-grid__cover" src="/pic/10.jpg" alt="有封面 &lt;第一卷&gt;" loading="lazy">`) {
		t.Errorf("grid cover image missing or not escaped:\n%s", got)
	}
	if !strings.Contains(got, "有封面 &lt;第一卷&gt;") {
		t.Errorf("escaped grid title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="artlist artlist--novel nv-list"`) {
		t.Errorf("latest text list missing:\n%s", got)
	}
	if !strings.Contains(got, "无封面 &amp; 续集") {
		t.Errorf("escaped art_box title missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 &lt;简介&gt; &amp; 故事") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"artlist_author\">作者乙</span>") {
		t.Errorf("art_box author missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"artlist_time\">昨天</span>") {
		t.Errorf("art_box updated time missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"artyd\">88阅读</span>") {
		t.Errorf("art_box hits missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--end">已完结</span>`) {
		t.Errorf("ended status badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--ongoing">连载中</span>`) {
		t.Errorf("ongoing status badge missing:\n%s", got)
	}
	// The with-pic entry must not also render a text art_box row.
	if strings.Contains(got, "简介甲") {
		t.Errorf("with-pic entry must render as a grid card, not an art_box row:\n%s", got)
	}
}

// TestRenderArtIndexEmptyState asserts the server-rendered empty placeholder
// appears when there are no latest items, the hot rank section is absent when
// there are no hot items, and neither depends on JavaScript.
func TestRenderArtIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<div class="art-channel__empty"><span>暂无小说，请稍后再来</span></div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="nv-sec--rank"`) {
		t.Errorf("hot rank section must be absent without hot items:\n%s", got)
	}
	if strings.Contains(got, `class="nv-grid"`) || strings.Contains(got, "artlist_item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderArtIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderArtIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/art?a=1&b=2",
		TypeRoot:  &TypeLink{ID: 2, En: "xiaoshuo", Name: "小说", URL: "/type/xiaoshuo?x=1&y=2"},
		HotItems: []ArtItem{
			{Item: page.Item{Title: "带参数", URL: "/art/1.html?x=1&y=2"}},
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}},
		},
		LatestItems: []ArtItem{
			{Item: page.Item{Title: "危险封面", URL: "/art/2.html"}, Pic: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/art?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/xiaoshuo?x=1&amp;y=2"`) {
		t.Errorf("ampersand in type_root href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderArtIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("art_index.html"), the name the shared renderer
// must dispatch to once the embed glob includes templates/default/art_index/*.
func TestRenderArtIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "art_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "art_index.html")
	}
	if indexTmpl.Lookup("art_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "art_index.html")
	}
}

// TestArtItemReusesPageItem locks the model reuse requirement: the art item
// embeds the shared page.Item so its Title/URL semantics (and wire field names)
// come from the existing shared model rather than a parallel copy.
func TestArtItemReusesPageItem(t *testing.T) {
	it := ArtItem{Item: page.Item{Title: "标题", URL: "/art/1.html"}, Remarks: "完结", Hits: 5}

	if it.Title != "标题" || it.URL != "/art/1.html" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"标题","url":"/art/1.html","remarks":"完结","hits":5}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestArtItemSubtitle locks the v11 `author|default(remarks|default('小说'))`
// subtitle fallback chain.
func TestArtItemSubtitle(t *testing.T) {
	cases := []struct {
		name string
		item ArtItem
		want string
	}{
		{"author", ArtItem{Author: "作者甲", Remarks: "完结"}, "作者甲"},
		{"remarks", ArtItem{Remarks: "连载中"}, "连载中"},
		{"fallback", ArtItem{}, "小说"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.item.Subtitle(); got != tc.want {
				t.Errorf("Subtitle() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArtItemIsEnded locks the v11 art_box `'完结' in remarks` status detection.
func TestArtItemIsEnded(t *testing.T) {
	cases := []struct {
		remarks string
		want    bool
	}{
		{"已完结", true},
		{"完结", true},
		{"连载中", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := (ArtItem{Remarks: tc.remarks}).IsEnded(); got != tc.want {
			t.Errorf("IsEnded(%q) = %v, want %v", tc.remarks, got, tc.want)
		}
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the art channel must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "文章首页 - 默认站",
		Keywords:    "新闻资讯,娱乐",
		Description: "示例描述",
		Canonical:   "https://example.test/art",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		TypeRoot:    &TypeLink{ID: 2, En: "xiaoshuo", Name: "小说", URL: "/type/xiaoshuo"},
		TypeItems:   []TypeLink{{ID: 11, En: "xuanhuan", Name: "玄幻", URL: "/type/xuanhuan"}},
		HotItems:    []ArtItem{{Item: page.Item{Title: "第一", URL: "/art/1.html"}, Pic: "/pic/1.jpg", Author: "作者甲"}},
		LatestItems: []ArtItem{{Item: page.Item{Title: "最新", URL: "/art/2.html"}, Remarks: "完结", Hits: 5, UpdatedAt: "昨天"}},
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
