package actor_detail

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

// fullPage returns a populated detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "张三 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "演员,明星",
		Canonical:   "https://example.test/actor/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/actor/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/actor/1"},
		},
		PageTitle: "演员详情",
		CoverW:    2,
		CoverH:    3,
		Actor: Actor{
			ID:      1,
			TypeID:  8,
			Name:    "张三",
			Pic:     "https://example.test/actor/1.jpg",
			Classes: []string{"动作", "悬疑"},
			Year:    "1990",
			Area:    "内地",
			Remarks: "演员",
			Blurb:   "代表作《第一集》",
			Content: "个人介绍",
		},
		Related: []RelatedCard{
			{ID: 2, Name: "第一集", Pic: "https://example.test/poster/2.jpg", Remarks: "更新至10集", Sub: "2025 · 剧情", URL: "/vod/2.html"},
			{ID: 3, Name: "第二集", Pic: "https://example.test/poster/3.jpg"},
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
	if !strings.Contains(got, `<h1 class="k-detail__title">张三</h1>`) {
		t.Errorf("actor name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">演员详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>张三 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="演员,明星">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/actor/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/actor/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}

	// Open Graph / Twitter cards (v11 seo_meta.twig → SocialMeta, actor → profile).
	for _, want := range []string{
		`<meta property="og:type" content="profile">`,
		`<meta property="og:title" content="张三">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/actor/1">`,
		`<meta property="og:image" content="https://example.test/actor/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="张三">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/actor/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
}

func TestRenderNoImageOmitsSocialImage(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Actor: Actor{Name: "无名演员"}})
	if strings.Contains(got, "og:image") || strings.Contains(got, "twitter:image") {
		t.Errorf("actor without a photo must not emit og:image/twitter:image:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="profile">`) {
		t.Errorf("og:type must still be present for a named actor:\n%s", got)
	}
}

func TestRenderCoverRatioStyle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Actor: Actor{Name: "张三"}, CoverW: 2, CoverH: 3})
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("cover aspect-ratio style missing:\n%s", got)
	}

	// Non-positive dimensions render no style attribute.
	zero := render(t, Page{SiteName: "噜噜视频", Actor: Actor{Name: "张三"}})
	if strings.Contains(zero, "aspect-ratio") {
		t.Errorf("zero cover dimensions must not render a cover style:\n%s", zero)
	}
	partial := render(t, Page{SiteName: "噜噜视频", Actor: Actor{Name: "张三"}, CoverW: 2})
	if strings.Contains(partial, "aspect-ratio") {
		t.Errorf("a single cover dimension must not render a cover style:\n%s", partial)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	const evil = `合成 <演员> "标题" & 详情`
	got := render(t, Page{
		SiteName: "噜噜视频",
		Actor: Actor{
			Name:    evil,
			Content: "个人介绍 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
			Classes: []string{"<危险>", "A&B"},
			Year:    "1990",
			Area:    "<内地>",
		},
	})

	const escaped = "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped actor name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<演员>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "个人介绍 &lt;b&gt;危险&lt;/b&gt;") {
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
	// tags are escaped.
	if strings.Contains(got, "<危险>") {
		t.Errorf("tag markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;危险&gt;") {
		t.Errorf("escaped tag label missing:\n%s", got)
	}
	if !strings.Contains(got, "A&amp;B") {
		t.Errorf("ampersand in tag label not escaped:\n%s", got)
	}
	// area in the meta line is escaped.
	if strings.Contains(got, "<内地>") {
		t.Errorf("meta area markup was not escaped:\n%s", got)
	}
}

func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Actor:     Actor{Name: "链接页"},
		Canonical: "https://example.test/actor/1?a=1&b=2",
		Related: []RelatedCard{
			{Name: "危险协议", URL: "javascript:alert(1)"},
			{Name: "带参数", URL: "/vod/2?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/2?x=1&amp;y=2"`) {
		t.Errorf("ampersand in related href not escaped:\n%s", got)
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

	if !strings.Contains(got, "<title>演员详情</title>") {
		t.Errorf("empty actor title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">演员详情</h1>") {
		t.Errorf("empty actor h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tagless actor must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty meta/blurb must not render a sub line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("empty related must not render the related grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderTagsTruncated(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Actor: Actor{
			Name:    "张三",
			Classes: []string{"动作", "冒险", "科幻", "悬疑", "犯罪", "武侠", "喜剧", "爱情"},
		},
	})

	if n := countSubstr(got, `<span>`); n != 6 {
		t.Errorf("rendered tag count = %d, want 6 (v11 slice(0,6)):\n%s", n, got)
	}
	if strings.Contains(got, "喜剧") || strings.Contains(got, "爱情") {
		t.Errorf("tags beyond the first 6 must not render:\n%s", got)
	}
}

func TestActorTagSources(t *testing.T) {
	// Classes win over Class, matching the Twig `classes|length` guard.
	if got := (Actor{Classes: []string{"甲"}, Class: "乙,丙"}).Tags(); !reflect.DeepEqual(got, []string{"甲"}) {
		t.Errorf("Classes must win over Class, got %v", got)
	}
	// Class is split verbatim (no trim), matching Twig split(',').
	if got := (Actor{Class: "动作, 悬疑"}).Tags(); !reflect.DeepEqual(got, []string{"动作", " 悬疑"}) {
		t.Errorf("Class split mismatch, got %v", got)
	}
	if got := (Actor{}).Tags(); got != nil {
		t.Errorf("empty tags must be nil, got %v", got)
	}
}

func TestActorMetaAndSub(t *testing.T) {
	if got := (Actor{Year: "1990", Area: "内地"}).Meta(); got != "1990 · 内地" {
		t.Errorf("Meta() = %q, want %q", got, "1990 · 内地")
	}
	// "0"/empty year and area are filtered out (v11 _meta filter).
	if got := (Actor{Year: "0", Area: ""}).Meta(); got != "" {
		t.Errorf("Meta() with filtered year/area = %q, want %q", got, "")
	}
	if got := (Actor{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext() blurb must win, got %q", got)
	}
	if got := (Actor{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext() fallback mismatch, got %q", got)
	}
}

func TestRenderRelatedGrid(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h2 class="k-sec__title">相关结果</h2>`) {
		t.Errorf("related section title (v11 ais_related = 相关结果) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-lcard" href="/vod/2.html"`) {
		t.Errorf("related card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">第一集</span>`) {
		t.Errorf("related card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">更新至10集</span>`) {
		t.Errorf("related card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2025 · 剧情</span>`) {
		t.Errorf("related card meta missing:\n%s", got)
	}
}

func TestRenderRelatedTruncatedTo12(t *testing.T) {
	related := make([]RelatedCard, 14)
	for i := range related {
		related[i] = RelatedCard{ID: int64(i + 1), Name: "作品" + string(rune('A'+i)), URL: "/vod/" + strconv.Itoa(i+1) + ".html"}
	}
	got := render(t, Page{SiteName: "噜噜视频", Actor: Actor{Name: "张三"}, Related: related})

	if n := countSubstr(got, `class="k-lcard"`); n != 12 {
		t.Errorf("related card count = %d, want 12 (v11 slice(0,12)):\n%s", n, got)
	}
	if strings.Contains(got, "作品M") || strings.Contains(got, "作品N") {
		t.Errorf("related item beyond the 12 cap leaked:\n%s", got)
	}
}

func TestCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		Actor:         Actor{Name: "张三"},
		SeriesTypeIDs: []int64{5, 7},
		Related: []RelatedCard{
			{Name: "有链接", URL: "/vod/9.html"},
			{Name: "剧集类型", ID: 42, TypeID: 5},
			{Name: "普通", ID: 43, TypeID: 8},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `href="/vod/9.html"`) {
		t.Errorf("explicit URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/series/42"`) {
		t.Errorf("series-type card must link to /series/42:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/43/1/1.html"`) {
		t.Errorf("non-series card must fall back to url_play(43,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

func TestCardTitleAndMetaFallback(t *testing.T) {
	if got := (RelatedCard{Name: "张三", NameFallback: "Zhang San"}).Title(); got != "张三" {
		t.Errorf("Name must win, got %q", got)
	}
	if got := (RelatedCard{NameFallback: "Zhang San"}).Title(); got != "Zhang San" {
		t.Errorf("NameFallback must apply when Name is empty, got %q", got)
	}

	cases := []struct {
		name string
		c    RelatedCard
		want string
	}{
		{"sub wins", RelatedCard{Name: "第一集", Sub: "2025 · 剧情"}, "2025 · 剧情"},
		{"blurb wins over nothing", RelatedCard{Name: "第一集", Blurb: "简介"}, "简介"},
		{"blurb equals name falls back to year area", RelatedCard{Name: "第一集", Blurb: "第一集", Year: "2025", Area: "内地"}, "2025 · 内地"},
		{"year only", RelatedCard{Name: "第一集", Year: "2025"}, "2025"},
		{"area only", RelatedCard{Name: "第一集", Area: "内地"}, "内地"},
		{"nothing", RelatedCard{Name: "第一集"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCardPosterNoPic(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Actor:    Actor{Name: "张三", Pic: "https://example.test/actor/1.jpg"},
		Related: []RelatedCard{
			{Name: "有图", URL: "/vod/1.html", Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{Name: "无图", URL: "/vod/2.html"},
			{Name: "占位标记", URL: "/vod/3.html", Pic: "[db:no-pic]"},
			{Name: "缩略图", URL: "/vod/4.html", PicThumb: "https://example.test/p/4_t.jpg"},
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

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Actor: Actor{Name: "张三"}}).DocumentTitle(); got != "张三 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{Actor: Actor{Name: "张三"}}).DocumentTitle(); got != "张三" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "演员详情" {
		t.Errorf("empty actor fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题", Actor: Actor{Name: "张三"}}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "演员详情" {
		t.Errorf("empty BarTitle must default to 演员详情, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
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
		`"title":"张三 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"演员,明星"`,
		`"canonical":"https://example.test/actor/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/actor/1"},{"lang":"zh-Hant","href":"/zh-Hant/actor/1"}]`,
		`"page_title":"演员详情"`,
		`"cover_w":2`,
		`"cover_h":3`,
		`"actor":{"id":1,"type_id":8,"name":"张三","pic":"https://example.test/actor/1.jpg","classes":["动作","悬疑"],"year":"1990","area":"内地","remarks":"演员","blurb":"代表作《第一集》","content":"个人介绍"}`,
		`"related":[{"id":2,"name":"第一集","url":"/vod/2.html","pic":"https://example.test/poster/2.jpg","remarks":"更新至10集","sub":"2025 · 剧情"},{"id":3,"name":"第二集","pic":"https://example.test/poster/3.jpg"}]`,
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
	p := Page{Actor: Actor{Name: "张三"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"cover_w"`, `"cover_h"`, `"series_type_ids"`, `"related"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}
