package topicdetail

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

func countSubstr(s, sub string) int { return strings.Count(s, sub) }

// fullPage returns a populated topic detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "经典回顾 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "专题,经典",
		Canonical:   "https://example.test/topic/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/topic/1"},
		},
		DetailName: "合集",
		PageTitle:  "专题详情",
		Topic: Topic{
			ID:      1,
			Name:    "经典回顾",
			Pic:     "https://example.test/topic/1.jpg",
			Remarks: "专题",
			Blurb:   "精选经典影片合集",
			Content: "专题介绍",
		},
		Items: []Item{
			{Mid: 2, ID: 10, Name: "文章一", Pic: "https://example.test/art/10.jpg"},
			{Mid: 1, ID: 11, Name: "影片一", Pic: "https://example.test/vod/11.jpg", Remarks: "更新至10集", Sub: "2025 · 剧情"},
			{Mid: 12, ID: 12, Name: "漫画一", Pic: "https://example.test/manga/12.jpg"},
		},
	}
}

func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">经典回顾</h1>`) {
		t.Errorf("topic name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">专题详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>经典回顾 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="专题,经典">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/topic/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/topic/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/topic/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}

	// Open Graph / Twitter cards (v11 seo_meta.twig → SocialMeta, topic → article).
	for _, want := range []string{
		`<meta property="og:type" content="article">`,
		`<meta property="og:title" content="经典回顾">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/topic/1">`,
		`<meta property="og:image" content="https://example.test/topic/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="经典回顾">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/topic/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

func TestRenderNoImageOmitsSocialImage(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Topic: Topic{Name: "无图专题"}})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("topic without a cover must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="article">`) {
		t.Errorf("og:type must still be present for a named topic:\n%s", got)
	}
}

func TestRenderSocialImageUsesPicOnly(t *testing.T) {
	// v11 seo_meta.twig uses `_sm_item.pic` (no pic_thumb fallback) for
	// social_meta, unlike the cover which falls back to pic_thumb.
	got := render(t, Page{
		SiteName: "噜噜视频",
		Topic:    Topic{Name: "只有缩略图", PicThumb: "https://example.test/topic/1_t.jpg"},
	})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("a pic-less topic (only pic_thumb) must not emit social images:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/topic/1_t.jpg"`) {
		t.Errorf("cover must still fall back to pic_thumb:\n%s", got)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	const evil = `合成 <专题> "标题" & 详情`
	got := render(t, Page{
		SiteName: "噜噜视频",
		Topic: Topic{
			Name:    evil,
			Content: "专题介绍 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
		},
		Items: []Item{
			{Name: "<危险>", Pic: "https://example.test/p/1.jpg"},
		},
	})

	const escaped = "合成 &lt;专题&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped topic name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<专题>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "专题介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	// blurb is escaped.
	if !strings.Contains(got, "简介 &amp; &lt;i&gt;斜体&lt;/i&gt;") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	// remarks badge is escaped.
	if strings.Contains(got, "备注 <u>下划线</u>") {
		t.Errorf("remarks markup was not escaped:\n%s", got)
	}
	// item title is escaped.
	if strings.Contains(got, "<危险>") {
		t.Errorf("item title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;危险&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
}

func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Topic:     Topic{Name: "链接页"},
		Canonical: "https://example.test/topic/1?a=1&b=2",
		Items: []Item{
			{Name: "危险协议", URL: "javascript:alert(1)"},
			{Name: "带参数", URL: "/vod/2?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/topic/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	// html/template neutralizes unsafe URL schemes instead of emitting them.
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>专题详情</title>") {
		t.Errorf("empty topic title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">专题详情</h1>") {
		t.Errorf("empty topic h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("a topic must never render a tags block (no class/classes):\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty blurb/sub must not render a sub line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "专题内容") || strings.Contains(got, "k-grid") {
		t.Errorf("empty items must not render the items grid:\n%s", got)
	}
	if strings.Contains(got, "相关结果") {
		t.Errorf("empty related must not render the related grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderItemsGrid(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h2 class="k-sec__title">专题内容</h2>`) {
		t.Errorf("items section title (v11 topic_items = 专题内容) missing:\n%s", got)
	}
	if n := countSubstr(got, `class="k-lcard"`); n != 3 {
		t.Errorf("item card count = %d, want 3:\n%s", n, got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">影片一</span>`) {
		t.Errorf("item card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">更新至10集</span>`) {
		t.Errorf("item card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2025 · 剧情</span>`) {
		t.Errorf("item card meta missing:\n%s", got)
	}
}

func TestItemHrefResolution(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		Topic:         Topic{Name: "专题"},
		SeriesTypeIDs: []int64{5, 7},
		Items: []Item{
			{Name: "有链接", URL: "/vod/9.html"},
			{Name: "文章", Mid: 2, ID: 20},
			{Name: "漫画", Mid: 12, ID: 21},
			{Name: "剧集类型", Mid: 1, ID: 22, TypeID: 5},
			{Name: "普通影片", Mid: 1, ID: 23, TypeID: 8},
			{Name: "无ID"},
		},
	})

	for _, want := range []string{
		`href="/vod/9.html"`,
		`href="/art/20.html"`,
		`href="/manga/21.html"`,
		`href="/series/22"`,
		`href="/play/23/1/1.html"`,
		`href="#"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("item href %q missing:\n%s", want, got)
		}
	}
}

func TestItemTitleAndMetaFallback(t *testing.T) {
	if got := (Item{Name: "第一集", NameFallback: "Ep 1"}).Title(); got != "第一集" {
		t.Errorf("Name must win, got %q", got)
	}
	if got := (Item{NameFallback: "Ep 1"}).Title(); got != "Ep 1" {
		t.Errorf("NameFallback must apply when Name is empty, got %q", got)
	}

	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"sub wins", Item{Name: "第一集", Sub: "2025 · 剧情"}, "2025 · 剧情"},
		{"blurb wins over nothing", Item{Name: "第一集", Blurb: "简介"}, "简介"},
		{"blurb equals name falls back to year area", Item{Name: "第一集", Blurb: "第一集", Year: "2025", Area: "内地"}, "2025 · 内地"},
		{"year only", Item{Name: "第一集", Year: "2025"}, "2025"},
		{"area only", Item{Name: "第一集", Area: "内地"}, "内地"},
		{"nothing", Item{Name: "第一集"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.it.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestItemPosterNoPic(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Topic:    Topic{Name: "专题", Pic: "https://example.test/topic/1.jpg"},
		Items: []Item{
			{Name: "有图", Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{Name: "无图"},
			{Name: "占位标记", Pic: "[db:no-pic]"},
			{Name: "缩略图", PicThumb: "https://example.test/p/4_t.jpg"},
		},
	})

	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/p/4_t.jpg"`) {
		t.Errorf("pic_thumb fallback missing:\n%s", got)
	}
	if n := countSubstr(got, `src="`+PlaceholderPoster+`"`); n != 2 {
		t.Errorf("placeholder poster count = %d, want 2 (no-pic + marker):\n%s", n, got)
	}
	if strings.Contains(got, `src="[db:no-pic]"`) {
		t.Errorf("a [db: no-picture marker must not render as an <img> src:\n%s", got)
	}
	if n := countSubstr(got, `class="k-lcard__img"`); n != 4 {
		t.Errorf("v11 content_card always emits one <img> per card, want 4, got %d:\n%s", n, got)
	}
}

func TestRenderRelatedGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Topic:    Topic{Name: "专题"},
		Related: []RelatedCard{
			{ID: 2, Name: "第一集", Pic: "https://example.test/poster/2.jpg", URL: "/vod/2.html"},
		},
	})

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section title (v11 ais_related = 相关结果) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-lcard" href="/vod/2.html"`) {
		t.Errorf("related card link missing:\n%s", got)
	}
}

func TestRenderRelatedTruncatedTo12(t *testing.T) {
	related := make([]RelatedCard, 14)
	for i := range related {
		related[i] = RelatedCard{ID: int64(i + 1), Name: "作品" + string(rune('A'+i)), URL: "/vod/" + strconv.Itoa(i+1) + ".html"}
	}
	got := render(t, Page{SiteName: "噜噜视频", Topic: Topic{Name: "专题"}, Related: related})

	if n := countSubstr(got, `class="k-lcard"`); n != 12 {
		t.Errorf("related card count = %d, want 12 (v11 slice(0,12)):\n%s", n, got)
	}
	if strings.Contains(got, "作品M") || strings.Contains(got, "作品N") {
		t.Errorf("related item beyond the 12 cap leaked:\n%s", got)
	}
}

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Topic: Topic{Name: "经典回顾"}}).DocumentTitle(); got != "经典回顾 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", DetailName: "合集", Topic: Topic{Name: "经典回顾"}}).DocumentTitle(); got != "经典回顾_合集 - 噜噜视频" {
		t.Errorf("detail-name suffix composition mismatch, got %q", got)
	}
	if got := (Page{Topic: Topic{Name: "经典回顾"}}).DocumentTitle(); got != "经典回顾" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "专题详情" {
		t.Errorf("empty topic fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题", Topic: Topic{Name: "经典回顾"}}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "专题详情" {
		t.Errorf("empty BarTitle must default to 专题详情, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
}

func TestTopicTitleSubtextPoster(t *testing.T) {
	if got := (Topic{Name: "专题"}).Title(); got != "专题" {
		t.Errorf("Title() mismatch, got %q", got)
	}
	if got := (Topic{}).Title(); got != "专题详情" {
		t.Errorf("empty Title() must default to 专题详情, got %q", got)
	}
	if got := (Topic{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext() blurb must win, got %q", got)
	}
	if got := (Topic{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext() fallback mismatch, got %q", got)
	}
	if got := (Topic{Pic: "a.jpg", PicThumb: "a_t.jpg"}).Poster(); got != "a.jpg" {
		t.Errorf("Poster() pic must win, got %q", got)
	}
	if got := (Topic{PicThumb: "a_t.jpg"}).Poster(); got != "a_t.jpg" {
		t.Errorf("Poster() must fall back to pic_thumb, got %q", got)
	}
	if got := (Topic{Pic: "a.jpg", PicThumb: "a_t.jpg"}).SocialImage(); got != "a.jpg" {
		t.Errorf("SocialImage() must return pic only, got %q", got)
	}
	if got := (Topic{PicThumb: "a_t.jpg"}).SocialImage(); got != "" {
		t.Errorf("SocialImage() must not fall back to pic_thumb, got %q", got)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"经典回顾 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"专题,经典"`,
		`"canonical":"https://example.test/topic/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/topic/1"},{"lang":"zh-Hant","href":"/zh-Hant/topic/1"}]`,
		`"detail_name":"合集"`,
		`"page_title":"专题详情"`,
		`"topic":{"id":1,"name":"经典回顾","pic":"https://example.test/topic/1.jpg","remarks":"专题","blurb":"精选经典影片合集","content":"专题介绍"}`,
		`"items":[{"mid":2,"id":10,"name":"文章一","pic":"https://example.test/art/10.jpg"},{"mid":1,"id":11,"name":"影片一","pic":"https://example.test/vod/11.jpg","remarks":"更新至10集","sub":"2025 · 剧情"},{"mid":12,"id":12,"name":"漫画一","pic":"https://example.test/manga/12.jpg"}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	p := Page{Topic: Topic{Name: "专题"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"detail_name"`, `"page_title"`, `"series_type_ids"`, `"items"`, `"related"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
