package websitedetail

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

func countSubstr(s, sub string) int { return strings.Count(s, sub) }

// fullPage returns a populated website detail page for positive-path
// assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "某某导航 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "导航,网址",
		Canonical:   "https://example.test/website/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/website/1"},
		},
		PageTitle: "网址详情",
		CoverW:    16,
		CoverH:    9,
		Website: Website{
			ID:      1,
			TypeID:  11,
			Name:    "某某导航",
			Pic:     "https://example.test/website/1.jpg",
			Classes: []string{"影视", "导航"},
			Area:    "大陆",
			Remarks: "推荐",
			Blurb:   "一个合成网址导航站。",
			Content: "网址详情正文",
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
	if !strings.Contains(got, `<h1 class="k-detail__title">某某导航</h1>`) {
		t.Errorf("website name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">网址详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
	// The lulu website detail page is a generic detail card: it must not
	// render a related grid (Website::show passes no `related`).
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("lulu website detail must not render a related grid (no `related` passed by Website::show):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>某某导航 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="导航,网址">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/website/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/website/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/website/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

// v11 SocialMeta only emits og/twitter/JSON-LD for vod/art/topic/actor kinds;
// `website` is not one of them, so the website detail page must render no
// social cards at all (unlike the vod-based plot detail page).
func TestRenderNoSocialMeta(t *testing.T) {
	got := render(t, fullPage())

	for _, marker := range []string{
		"og:type", "og:title", "og:description", "og:url", "og:image",
		"twitter:card", "twitter:title", "twitter:description", "twitter:image",
		"application/ld+json",
	} {
		if strings.Contains(got, marker) {
			t.Errorf("website detail must not emit social meta %q (website is not in SocialMeta KINDS):\n%s", marker, got)
		}
	}
}

func TestRenderCoverRatioStyle(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Website: Website{Name: "某某导航"}, CoverW: 16, CoverH: 9})
	if !strings.Contains(got, `style="aspect-ratio: 16 / 9; --k-cover-ratio: 16 / 9; height: auto;"`) {
		t.Errorf("cover aspect-ratio style missing:\n%s", got)
	}

	zero := render(t, Page{SiteName: "噜噜视频", Website: Website{Name: "某某导航"}})
	if strings.Contains(zero, "aspect-ratio") {
		t.Errorf("zero cover dimensions must not render a cover style:\n%s", zero)
	}
	partial := render(t, Page{SiteName: "噜噜视频", Website: Website{Name: "某某导航"}, CoverW: 16})
	if strings.Contains(partial, "aspect-ratio") {
		t.Errorf("a single cover dimension must not render a cover style:\n%s", partial)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	const evil = `合成 <网址> "标题" & 详情`
	got := render(t, Page{
		SiteName: "噜噜视频",
		Website: Website{
			Name:    evil,
			Content: "正文 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
			Classes: []string{"<危险>", "A&B"},
			Area:    "<大陆>",
		},
	})

	const escaped = "合成 &lt;网址&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped website name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<网址>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "正文 &lt;b&gt;危险&lt;/b&gt;") {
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
	if strings.Contains(got, "<大陆>") {
		t.Errorf("meta area markup was not escaped:\n%s", got)
	}
}

func TestRenderCanonicalEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Website:   Website{Name: "某某导航"},
		Canonical: "https://example.test/website/1?a=1&b=2",
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/website/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>网址详情</title>") {
		t.Errorf("empty website title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">网址详情</h1>") {
		t.Errorf("empty website h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tagless website must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty meta/blurb must not render a sub line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("website detail must never render the related grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderTagsTruncated(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Website: Website{
			Name:    "某某导航",
			Classes: []string{"影视", "导航", "新闻", "论坛", "下载", "音乐", "购物", "游戏"},
		},
	})

	if n := countSubstr(got, `<span>`); n != 6 {
		t.Errorf("rendered tag count = %d, want 6 (v11 slice(0,6)):\n%s", n, got)
	}
	if strings.Contains(got, "购物") || strings.Contains(got, "游戏") {
		t.Errorf("tags beyond the first 6 must not render:\n%s", got)
	}
}

func TestWebsiteTags(t *testing.T) {
	// Classes is the only tag source (the website detail row has no `class`).
	if got := (Website{Classes: []string{"甲", "乙"}}).Tags(); !reflect.DeepEqual(got, []string{"甲", "乙"}) {
		t.Errorf("Classes must be the tag source, got %v", got)
	}
	if got := (Website{}).Tags(); got != nil {
		t.Errorf("empty tags must be nil, got %v", got)
	}
}

func TestWebsiteMetaAndSub(t *testing.T) {
	if got := (Website{Area: "大陆"}).Meta(); got != "大陆" {
		t.Errorf("Meta() = %q, want %q", got, "大陆")
	}
	// "0"/empty area is filtered out (v11 _meta filter).
	if got := (Website{Area: "0"}).Meta(); got != "" {
		t.Errorf("Meta() with filtered area = %q, want %q", got, "")
	}
	if got := (Website{}).Meta(); got != "" {
		t.Errorf("Meta() with no area = %q, want %q", got, "")
	}
	if got := (Website{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext() blurb must win, got %q", got)
	}
	if got := (Website{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext() fallback mismatch, got %q", got)
	}
}

func TestWebsitePoster(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Website: Website{
			Name: "有主图",
			Pic:  "https://example.test/website/1.jpg?x=1&y=2",
		},
	})
	if !strings.Contains(got, `src="https://example.test/website/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}

	// The website row has no pic_thumb: an empty pic renders the placeholder.
	empty := render(t, Page{SiteName: "噜噜视频", Website: Website{Name: "无图"}})
	if !strings.Contains(empty, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty pic must render the placeholder:\n%s", empty)
	}
}

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Website: Website{Name: "某某导航"}}).DocumentTitle(); got != "某某导航 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{Website: Website{Name: "某某导航"}}).DocumentTitle(); got != "某某导航" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "网址详情" {
		t.Errorf("empty website fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题", Website: Website{Name: "某某导航"}}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "网址详情" {
		t.Errorf("empty BarTitle must default to 网址详情, got %q", got)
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
		`"title":"某某导航 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"导航,网址"`,
		`"canonical":"https://example.test/website/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/website/1"},{"lang":"zh-Hant","href":"/zh-Hant/website/1"}]`,
		`"page_title":"网址详情"`,
		`"cover_w":16`,
		`"cover_h":9`,
		`"website":{"id":1,"type_id":11,"name":"某某导航","pic":"https://example.test/website/1.jpg","classes":["影视","导航"],"area":"大陆","remarks":"推荐","blurb":"一个合成网址导航站。","content":"网址详情正文"}`,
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
	p := Page{Website: Website{Name: "某某导航"}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"cover_w"`, `"cover_h"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	// website.id is always present (v11 website.id has no omitempty, matching
	// plot_detail.Vod.ID); only the name is populated.
	if !strings.Contains(got, `"website":{"id":0,"name":"某某导航"}`) {
		t.Errorf("website field must be present, got: %s", got)
	}
}
