package artindex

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

// TestRenderIndexNoJSFirstScreen locks the default theme art channel first
// screen: a standalone document whose title, keywords, description, canonical
// and lang are server-rendered and escaped, with no <script> and the v11 body
// class="page-art-channel".
func TestRenderIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		ArtName:   `小说 <频道> "测试" & 更多`,
		Canonical: "https://example.test/art",
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-art-channel">`) {
		t.Errorf("v11 body class page-art-channel missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-routed="1">`) {
		t.Errorf("html lang + data-lang-routed attribute missing:\n%s", got)
	}

	const escapedTitle = "小说 &lt;频道&gt; &#34;测试&#34; &amp; 更多 - 默认站"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="新闻资讯,娱乐新闻,八卦娱乐,狗仔队,重大事件,默认站"`) {
		t.Errorf("default keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="提供最新最快的新闻资讯,默认站"`) {
		t.Errorf("default description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/art"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if strings.Contains(got, "<频道>") {
		t.Errorf("raw art name markup was not escaped:\n%s", got)
	}
}

// TestRenderIndexMetadata locks the explicit Title/Keywords/Description
// override (the integrator may pre-resolve the full meta and pass it directly).
func TestRenderIndexMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       "小说首页 - 默认站",
		Keywords:    "小说,连载,免费",
		Description: "本站提供的小说频道",
	})

	if !strings.Contains(got, `<title>小说首页 - 默认站</title>`) {
		t.Errorf("explicit title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="小说,连载,免费">`) {
		t.Errorf("explicit keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="本站提供的小说频道">`) {
		t.Errorf("explicit description meta missing:\n%s", got)
	}
}

// TestRenderIndexAlternates locks the hreflang alternate links (v11
// page.alternates).
func TestRenderIndexAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art"},
			{Lang: "en", Href: "/en/art"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art">`) {
		t.Errorf("non-default-language alternate missing:\n%s", got)
	}
}

// TestRenderIndexDock locks the v11 novel_home_dock quick entry: the rank card
// anchor to #art-channel-rank with its data-lang and data-aria-label markers.
func TestRenderIndexDock(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<nav class="nv-dock art-channel__dock" aria-label="小说快捷入口" data-aria-label="ui_07e8a69ee8">`) {
		t.Errorf("dock nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="nv-dock__card nv-dock__card--rank" href="#art-channel-rank">`) {
		t.Errorf("dock rank card missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong data-lang="string_paihangb">排行榜</strong>`) {
		t.Errorf("dock rank heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<em data-lang="ui_009c5f2dec">热门小说排行榜</em>`) {
		t.Errorf("dock rank subtitle missing:\n%s", got)
	}
}

// TestRenderIndexCats locks the category chip nav (type_items): each chip is a
// real link with data-channel-type-exit, the category name, and the URL falls
// back to the v11 default /type/{en}.html when the integrator resolves none.
func TestRenderIndexCats(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		TypeItems: []TypeLink{
			{ID: 1, En: "xuanhuan", Name: "玄幻", URL: "/type/xuanhuan.html"},
			{ID: 2, En: "dushi", Name: "都市"},
		},
	})

	if !strings.Contains(got, `<nav class="art-channel__cats" aria-label="小说分类" data-aria-label="ui_c80f3009c4">`) {
		t.Errorf("cats nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="art-channel__cat" href="/type/xuanhuan.html" data-channel-type-exit="1">玄幻</a>`) {
		t.Errorf("resolved category chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="art-channel__cat" href="/type/dushi.html" data-channel-type-exit="1">都市</a>`) {
		t.Errorf("fallback category chip missing:\n%s", got)
	}
	// Cats win over the type_root exit link (v11 {% if %} / {% elseif %}).
	if strings.Contains(got, "art-channel__exit") {
		t.Errorf("exit link must not render when type_items is present:\n%s", got)
	}
}

// TestRenderIndexExitLink locks the type_root exit link and the 更多 links
// (v11: rendered when type_items is empty but a type_root with en exists).
func TestRenderIndexExitLink(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		TypeRoot: &TypeLink{ID: 1, En: "xuanhuan", Name: "玄幻", URL: "/type/xuanhuan.html"},
		HotItems: []ArtItem{{ID: 1, Name: "第一本"}},
	})

	if !strings.Contains(got, `<div class="art-channel__exit">`) {
		t.Errorf("exit container missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/xuanhuan.html" data-channel-type-exit="1"><span data-lang="ui_dddd9566b3">进入分类筛选</span> · 玄幻</a>`) {
		t.Errorf("exit link missing or wrong name suffix:\n%s", got)
	}
	// 更多 appears in both the hot section (hot_items present) and the latest
	// section headers.
	if strings.Count(got, `<a data-lang="string_more" class="nv-sec__more" href="/type/xuanhuan.html" data-channel-type-exit="1">更多</a>`) != 2 {
		t.Errorf("更多 links (hot + latest) missing:\n%s", got)
	}
}

// TestRenderIndexExitLinkWithoutName locks the exit link without the type name
// suffix (v11 `{% if _type.name %}`).
func TestRenderIndexExitLinkWithoutName(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		TypeRoot: &TypeLink{ID: 1, En: "xuanhuan"},
	})

	if !strings.Contains(got, `<a href="/type/xuanhuan.html" data-channel-type-exit="1"><span data-lang="ui_dddd9566b3">进入分类筛选</span></a>`) {
		t.Errorf("exit link without name suffix missing:\n%s", got)
	}
}

// TestRenderIndexHotRank locks the server-rendered 热门榜 rank list: 1-based
// rank numbers, the background-image cover span (v11, not an <img>), the name
// and the author/remarks fallback subtitle with the data-lang="string_art"
// marker.
func TestRenderIndexHotRank(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		HotItems: []ArtItem{
			{ID: 1, Name: "第一本", Pic: "/pic/1.jpg", Author: "作者甲"},
			{ID: 2, Name: `第二本 <b>危险</b>`, Remarks: "连载中"},
			{ID: 3, Name: "第三本"},
		},
	})

	if !strings.Contains(got, `<section class="nv-sec nv-sec--rank" id="art-channel-rank" aria-labelledby="art-channel-rank-h">`) {
		t.Errorf("rank section missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="ui_b0d3018e1b" class="nv-sec__title" id="art-channel-rank-h">热门榜</h2>`) {
		t.Errorf("rank heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p data-lang="ui_65fbccb37e" class="nv-sec__sub">本周最受欢迎</p>`) {
		t.Errorf("rank subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `<ol class="nv-rank">`) {
		t.Errorf("rank ordered list missing:\n%s", got)
	}
	if !strings.Contains(got, `data-rank="1"`) || !strings.Contains(got, `data-rank="2"`) || !strings.Contains(got, `data-rank="3"`) {
		t.Errorf("1-based data-rank numbers missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="nv-rank__n" aria-hidden="true">1</span>`) {
		t.Errorf("rank number missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="nv-rank__cover" style="background-image:url('/pic/1.jpg')" aria-hidden="true"></span>`) {
		t.Errorf("rank cover background-image span missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>第一本</strong>`) {
		t.Errorf("rank item name missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>作者甲</em>`) {
		t.Errorf("rank item author subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>连载中</em>`) {
		t.Errorf("rank item remarks subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `<em data-lang="string_art">小说</em>`) {
		t.Errorf("rank item fallback subtitle (data-lang string_art) missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二本 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
}

// TestRenderIndexLatestGrid locks the 最新小说 grid: cover cards render as
// background-image spans, with escaped title attributes and the subtitle
// fallback.
func TestRenderIndexLatestGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		LatestItems: []ArtItem{
			{ID: 1, Name: `封面篇 <i>斜体</i>`, Pic: "/pic/a.jpg", Author: "作者甲"},
		},
	})

	if !strings.Contains(got, `<ul class="nv-grid" role="list">`) {
		t.Errorf("grid list missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="nv-grid__item" href="/art/1.html" title="封面篇 &lt;i&gt;斜体&lt;/i&gt;">`) {
		t.Errorf("grid item link/title missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="nv-grid__cover" style="background-image:url('/pic/a.jpg')"></span>`) {
		t.Errorf("grid cover background-image span missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>封面篇 &lt;i&gt;斜体&lt;/i&gt;</strong>`) {
		t.Errorf("grid item name missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<em>作者甲</em>`) {
		t.Errorf("grid item subtitle missing:\n%s", got)
	}
}

// TestRenderIndexArtBoxRows locks the no-cover art_box row shape: the
// no_artpic class, the status modifier class, the author, the update time, the
// read count with data-lang="read" and the escaped blurb.
func TestRenderIndexArtBoxRows(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		LatestItems: []ArtItem{
			{ID: 1, Name: "完结篇", URL: "/art/1.html", Remarks: "完结", Author: "作者甲", Hits: 1024, UpdatedAt: "2024-06-01"},
			{ID: 2, Name: "连载篇", URL: "/art/2.html", Remarks: "连载中", Blurb: "一段 <b>简介</b>", Author: "作者乙", Hits: 512, UpdatedAt: "2024-06-02"},
		},
	})

	if !strings.Contains(got, `<ul class="artlist artlist--novel nv-list">`) {
		t.Errorf("artlist container missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="artlist_item no_artpic">`) {
		t.Errorf("no_artpic row missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--end">完结</span>`) {
		t.Errorf("ended status class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_status artlist_status--ongoing">连载中</span>`) {
		t.Errorf("ongoing status class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_author">作者甲</span>`) {
		t.Errorf("author missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artlist_time">2024-06-01</span>`) {
		t.Errorf("update time missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="artyd">1024<span data-lang="read">阅读</span></span>`) {
		t.Errorf("read count with data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 &lt;b&gt;简介&lt;/b&gt;") {
		t.Errorf("blurb was not escaped:\n%s", got)
	}
	if strings.Contains(got, "一段 <b>简介</b>") {
		t.Errorf("embedded blurb markup was not escaped:\n%s", got)
	}
}

// TestRenderIndexEmptyState is the negative case: no latest items must render
// the server-side empty placeholder (and no grid/artlist), without JavaScript.
func TestRenderIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<div class="art-channel__empty"><span data-lang="ui_c977c1ef3a">暂无小说，请稍后再来</span></div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "nv-grid__item") || strings.Contains(got, "artlist_item") {
		t.Errorf("empty list must not render any item:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderIndexErrorState locks the server-rendered error state: when Error
// is set the page renders a friendly notice (role=alert) instead of the channel
// content, escapes the message and stays JavaScript-free.
func TestRenderIndexErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Error:    `文章频道数据加载失败 <retry> & 请稍后再试`,
	})

	if !strings.Contains(got, `class="art-channel__error" role="alert"`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `文章频道数据加载失败 &lt;retry&gt; &amp; 请稍后再试`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "nv-dock") || strings.Contains(got, "art-channel__cats") || strings.Contains(got, "nv-rank") {
		t.Errorf("error state must not render the channel content:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderIndexXSSEscaping is the negative case: hostile input in the site
// name, channel name, category name and item fields must be escaped, never
// emitted as live markup or a script.
func TestRenderIndexXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<script>alert(1)</script>`,
		ArtName:  `小说<img src=x onerror=alert(2)>`,
		TypeRoot: &TypeLink{ID: 1, En: "x", Name: `玄幻"><script>alert(3)</script>`},
		HotItems: []ArtItem{
			{ID: 1, Name: `剧名<img src=x onerror=alert(4)>`, Author: `作者"><script>alert(5)</script>`},
		},
		LatestItems: []ArtItem{
			{ID: 2, Name: `正文<b>危险</b>`, Blurb: `<script>alert(6)</script>`, Remarks: `<b>备注</b>`, Author: "作者"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("hostile input produced a live <img> tag:\n%s", got)
	}
	if strings.Contains(got, "<b>备注</b>") {
		t.Errorf("hostile remarks markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("hostile item name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(3)&lt;/script&gt;") {
		t.Errorf("type name script was not escaped:\n%s", got)
	}
}

// TestRenderIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as executable
// javascript:, including in the CSS background-image url()).
func TestRenderIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/art?a=1&b=2",
		TypeRoot:  &TypeLink{ID: 1, En: "x", URL: "/type/x?x=1&y=2"},
		HotItems: []ArtItem{
			{ID: 1, Name: "带参数", URL: "/art/1?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
		LatestItems: []ArtItem{
			{ID: 3, Name: "危险封面", Pic: "javascript:alert(2)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/art?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in href:\n%s", got)
	}
	if strings.Contains(got, `url('javascript:`) {
		t.Errorf("unsafe URL scheme emitted in CSS url():\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderIndexTemplateName locks the lookup name: ParseFS names the template
// by its base name ("index.html"), the name the shared renderer must dispatch
// to once the embed glob includes templates/default/html-art-index-twig/*.
func TestRenderIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestArtItemHref locks the link fallback: explicit URL wins, then the default
// /art/{id}.html, then "#".
func TestArtItemHref(t *testing.T) {
	cases := []struct {
		name string
		in   ArtItem
		want string
	}{
		{"explicit", ArtItem{ID: 1, URL: "/art/1.html"}, "/art/1.html"},
		{"id-fallback", ArtItem{ID: 1}, "/art/1.html"},
		{"none", ArtItem{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Href(); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTypeLinkHref locks the category link fallback: explicit URL wins, then
// the default /type/{en}.html, then "#".
func TestTypeLinkHref(t *testing.T) {
	cases := []struct {
		name string
		in   TypeLink
		want string
	}{
		{"explicit", TypeLink{En: "xuanhuan", URL: "/type/xuanhuan.html"}, "/type/xuanhuan.html"},
		{"en-fallback", TypeLink{En: "xuanhuan"}, "/type/xuanhuan.html"},
		{"none", TypeLink{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Href(); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArtItemSubtitle locks the v11 subtitle fallback
// (author|default(remarks|default('小说'))) and the data-lang marker.
func TestArtItemSubtitle(t *testing.T) {
	cases := []struct {
		name string
		in   ArtItem
		want string
		lang bool
	}{
		{"author", ArtItem{Author: "作者甲", Remarks: "完结"}, "作者甲", false},
		{"remarks", ArtItem{Remarks: "连载中"}, "连载中", false},
		{"fallback", ArtItem{}, "小说", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Subtitle(); got != tc.want {
				t.Errorf("Subtitle() = %q, want %q", got, tc.want)
			}
			if got := tc.in.HasSubtitleLang(); got != tc.lang {
				t.Errorf("HasSubtitleLang() = %v, want %v", got, tc.lang)
			}
		})
	}
}

// TestArtItemEndedStatus locks the v11 art_box finished-state match and status
// modifier class.
func TestArtItemEndedStatus(t *testing.T) {
	if got := (ArtItem{Remarks: "已完结"}).Ended(); !got {
		t.Errorf("Ended(已完结) = false, want true")
	}
	if got := (ArtItem{Remarks: "连载中"}).Ended(); got {
		t.Errorf("Ended(连载中) = true, want false")
	}
	if got := (ArtItem{}).Ended(); got {
		t.Errorf("Ended(empty) = true, want false")
	}
	if got := (ArtItem{Remarks: "已完结"}).StatusClass(); got != "artlist_status--end" {
		t.Errorf("StatusClass(ended) = %q, want artlist_status--end", got)
	}
	if got := (ArtItem{Remarks: "连载中"}).StatusClass(); got != "artlist_status--ongoing" {
		t.Errorf("StatusClass(ongoing) = %q, want artlist_status--ongoing", got)
	}
}

// TestDocumentTitleFallback locks the title derivation: the explicit Title
// wins, otherwise "{ArtName} - {SiteName}", with the v11 factory name
// fallback.
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "默认站"}).DocumentTitle(); got != "文章首页 - 默认站" {
		t.Errorf("DocumentTitle(default) = %q, want 文章首页 - 默认站", got)
	}
	if got := (Page{SiteName: "默认站", ArtName: "小说频道"}).DocumentTitle(); got != "小说频道 - 默认站" {
		t.Errorf("DocumentTitle() = %q, want 小说频道 - 默认站", got)
	}
	if got := (Page{SiteName: "默认站", Title: "自定义标题"}).DocumentTitle(); got != "自定义标题" {
		t.Errorf("DocumentTitle(explicit) = %q, want 自定义标题", got)
	}
	if got := (Page{}).DocumentTitle(); got != "文章首页 - " {
		t.Errorf("DocumentTitle(empty) = %q, want 文章首页 - ", got)
	}
}

// TestMetaFallback locks the keywords/description derivation (v11 `{{ _ak }},
// {{ site.name }}` and `{{ _ad }},{{ site.name }}`) with the factory defaults.
func TestMetaFallback(t *testing.T) {
	p := Page{SiteName: "默认站"}
	if got := p.MetaKeywords(); got != "新闻资讯,娱乐新闻,八卦娱乐,狗仔队,重大事件,默认站" {
		t.Errorf("MetaKeywords() = %q, want factory + site", got)
	}
	if got := p.MetaDescription(); got != "提供最新最快的新闻资讯,默认站" {
		t.Errorf("MetaDescription() = %q, want factory + site", got)
	}
	if got := (Page{SiteName: "默认站", Keywords: "小说"}).MetaKeywords(); got != "小说" {
		t.Errorf("MetaKeywords(explicit) = %q, want 小说", got)
	}
	if got := (Page{SiteName: "默认站", Description: "描述"}).MetaDescription(); got != "描述" {
		t.Errorf("MetaDescription(explicit) = %q, want 描述", got)
	}
}

// TestLangOrAndTypeHref locks the language fallback and the type_root link
// condition (v11 `_type_href = _type and _type.en ? url_type : ""`).
func TestLangOrAndTypeHref(t *testing.T) {
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr(empty) = %q, want zh-Hans", got)
	}
	if got := (Page{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr(default_lang) = %q, want en", got)
	}
	if got := (Page{Lang: "ja"}).LangOr(); got != "ja" {
		t.Errorf("LangOr(lang) = %q, want ja", got)
	}
	if (Page{}).HasLangRouted() {
		t.Errorf("HasLangRouted(empty) = true, want false")
	}
	if !(Page{Lang: "ja"}).HasLangRouted() {
		t.Errorf("HasLangRouted(lang) = false, want true")
	}

	if (Page{}).HasTypeHref() {
		t.Errorf("HasTypeHref(nil) = true, want false")
	}
	if (Page{TypeRoot: &TypeLink{ID: 1}}).HasTypeHref() {
		t.Errorf("HasTypeHref(no en) = true, want false")
	}
	if !(Page{TypeRoot: &TypeLink{ID: 1, En: "xuanhuan"}}).HasTypeHref() {
		t.Errorf("HasTypeHref(en) = false, want true")
	}
	if got := (Page{}).TypeHref(); got != "" {
		t.Errorf("TypeHref(nil) = %q, want empty", got)
	}
	if got := (Page{TypeRoot: &TypeLink{ID: 1, En: "xuanhuan"}}).TypeHref(); got != "/type/xuanhuan.html" {
		t.Errorf("TypeHref(en) = %q, want /type/xuanhuan.html", got)
	}
}

// TestRankAt locks the 1-based rank helper (v11 loop.index).
func TestRankAt(t *testing.T) {
	p := Page{}
	if got := p.RankAt(0); got != 1 {
		t.Errorf("RankAt(0) = %d, want 1", got)
	}
	if got := p.RankAt(9); got != 10 {
		t.Errorf("RankAt(9) = %d, want 10", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the art channel must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "文章首页 - 默认站",
		Keywords:    "新闻资讯,默认站",
		Description: "提供最新最快的新闻资讯,默认站",
		Canonical:   "https://example.test/art",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/art"}},
		ArtName:     "文章首页",
		ArtKey:      "新闻资讯",
		ArtDes:      "提供最新最快的新闻资讯",
		TypeRoot:    &TypeLink{ID: 1, En: "xuanhuan", Name: "玄幻", URL: "/type/xuanhuan.html"},
		TypeItems:   []TypeLink{{ID: 2, En: "dushi", Name: "都市"}},
		HotItems:    []ArtItem{{ID: 1, Name: "第一本", Pic: "/pic/1.jpg", Author: "作者甲", Remarks: "完结"}},
		LatestItems: []ArtItem{{ID: 2, Name: "第二本", Blurb: "简介", Hits: 10, UpdatedAt: "2024-06-01"}},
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

// TestArtItemJSONKeys locks the wire field names of the article item shape the
// internal page API must produce (snake_case, matching the v11 item fields).
func TestArtItemJSONKeys(t *testing.T) {
	b, err := json.Marshal(ArtItem{ID: 1, URL: "/art/1.html", Name: "第一本", Pic: "/pic/1.jpg", Author: "作者甲", Remarks: "完结", Blurb: "简介", Hits: 10, UpdatedAt: "2024-06-01"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":1,"url":"/art/1.html","name":"第一本","pic":"/pic/1.jpg","author":"作者甲","remarks":"完结","blurb":"简介","hits":10,"updated_at":"2024-06-01"}`
	if string(b) != want {
		t.Errorf("item JSON contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}
