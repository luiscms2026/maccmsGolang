package topic_detail

import (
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

// fullPage returns a populated topic detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "科幻专题 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "专题,科幻",
		Canonical:   "https://example.test/topic/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/topic/1"},
		},
		DetailName: "推荐",
		PageTitle:  "专题详情",
		Topic: Topic{
			ID:      1,
			Name:    "科幻专题",
			Pic:     "https://example.test/topic/1.jpg",
			Remarks: "精选",
			Blurb:   "本期科幻佳作合集",
			Content: "专题介绍",
		},
		Items: []Item{
			{Mid: 1, ID: 42, Name: "三体", Pic: "https://example.test/p/42.jpg", Sub: "2025 · 科幻"},
			{Mid: 2, ID: 7, Name: "科幻小说", Pic: "https://example.test/p/7.jpg"},
			{Mid: 12, ID: 9, Name: "科幻漫画"},
		},
	}
}

// TestRenderNoJSFirstScreen locks the topic detail shell: standalone HTML,
// topic name in <h1>, the 专题内容 items grid, no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<h1 class="k-detail__title">科幻专题</h1>`,
		`<span class="k-page__bar-title">专题详情</span>`,
		`<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`,
		`<h2 class="k-sec__title">专题内容</h2>`,
		`<span class="k-lcard__title">三体</span>`,
		`<span class="k-lcard__title">科幻小说</span>`,
		`<span class="k-lcard__title">科幻漫画</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in topic detail HTML:\n%s", want, got)
		}
	}
}

// TestRenderMetadata locks the SEO head: title, keywords, description,
// canonical, robots, alternates and the article social meta for the topic.
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<title>科幻专题 - 噜噜视频</title>`,
		`<meta name="keywords" content="专题,科幻">`,
		`<meta name="description" content="合成描述">`,
		`<link rel="canonical" href="https://example.test/topic/1">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/topic/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/topic/1">`,
		// social_meta('topic') renders og:type article.
		`<meta property="og:type" content="article">`,
		`<meta property="og:title" content="科幻专题">`,
		`<meta property="og:image" content="https://example.test/topic/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in metadata:\n%s", want, got)
		}
	}
}

// TestRenderItemsGridHrefs locks the detail_extra URL resolution: mid 2 →
// /art/{id}.html, mid 12 → /manga/{id}.html, otherwise the series/play
// fallback.
func TestRenderItemsGridHrefs(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		SeriesTypeIDs: []int64{5},
		Topic:         Topic{Name: "专题"},
		Items: []Item{
			{Mid: 2, ID: 7, Name: "小说"},
			{Mid: 12, ID: 9, Name: "漫画"},
			{Mid: 1, ID: 42, TypeID: 5, Name: "剧集"},
			{Mid: 1, ID: 43, Name: "普通影片"},
			{Name: "无ID"},
		},
	})

	for _, want := range []string{
		`href="/art/7.html"`,
		`href="/manga/9.html"`,
		`href="/series/42"`,
		`href="/play/43/1/1.html"`,
		`href="#"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing item href %q:\n%s", want, got)
		}
	}
}

// TestRenderEscapesContent asserts the topic body fields are escaped and
// unsafe item URLs neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Topic: Topic{
			Name:    `科幻 <专题> "标题" & 详情`,
			Content: "介绍 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
		},
		Items: []Item{
			{Name: "危险 <b>片名</b>", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, "科幻 &lt;专题&gt; &#34;标题&#34; &amp; 详情") {
		t.Errorf("escaped topic name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "危险 <b>片名</b>") {
		t.Errorf("item name markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
}

// TestRenderEmptyState locks the degenerate-model fallback: empty topic
// renders the 专题详情 title and placeholder poster, no social meta, no grid.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>专题详情</title>") {
		t.Errorf("empty topic title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">专题详情</h1>`) {
		t.Errorf("empty topic h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-sec") {
		t.Errorf("empty page must not render an items/related grid:\n%s", got)
	}
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("empty model must not emit social meta:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestItemHrefResolution locks the factory-default link branches directly.
func TestItemHrefResolution(t *testing.T) {
	p := Page{SeriesTypeIDs: []int64{5}}
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"explicit url", Item{URL: "/x.html"}, "/x.html"},
		{"art mid", Item{Mid: 2, ID: 7}, "/art/7.html"},
		{"manga mid", Item{Mid: 12, ID: 9}, "/manga/9.html"},
		{"series type", Item{Mid: 1, ID: 42, TypeID: 5}, "/series/42"},
		{"vod fallback", Item{Mid: 1, ID: 43}, "/play/43/1/1.html"},
		{"no id", Item{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.ItemHref(tc.it); got != tc.want {
				t.Errorf("ItemHref() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestItemMetaFallback locks the content_card secondary line: Sub, else Blurb
// (when distinct from the title), else year·area.
func TestItemMetaFallback(t *testing.T) {
	cases := []struct {
		name string
		it   Item
		want string
	}{
		{"sub wins", Item{Name: "三体", Sub: "2025 · 科幻"}, "2025 · 科幻"},
		{"blurb wins", Item{Name: "三体", Blurb: "简介"}, "简介"},
		{"blurb equals name → year area", Item{Name: "三体", Blurb: "三体", Year: "2025", Area: "内地"}, "2025 · 内地"},
		{"year only", Item{Name: "三体", Year: "2025"}, "2025"},
		{"nothing", Item{Name: "三体"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.it.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTopicHelpers locks the topic row helpers.
func TestTopicHelpers(t *testing.T) {
	if got := (Topic{Name: "科幻"}).Title(); got != "科幻" {
		t.Errorf("Title must prefer name, got %q", got)
	}
	if got := (Topic{}).Title(); got != "专题详情" {
		t.Errorf("empty Title must default to 专题详情, got %q", got)
	}
	if got := (Topic{Pic: "a", PicThumb: "b"}).Poster(); got != "a" {
		t.Errorf("Poster must prefer pic, got %q", got)
	}
	if got := (Topic{PicThumb: "b"}).Poster(); got != "b" {
		t.Errorf("Poster must fall back to pic_thumb, got %q", got)
	}
	if got := (Topic{Pic: "a", PicThumb: "b"}).SocialImage(); got != "a" {
		t.Errorf("SocialImage must use pic only, got %q", got)
	}
	if got := (Topic{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext must prefer blurb, got %q", got)
	}
	if got := (Topic{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext must fall back to sub, got %q", got)
	}
}

// TestDocumentTitleFallback locks the title block: explicit Title wins,
// otherwise "{name}[_detail_name] - {site}".
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Topic: Topic{Name: "科幻"}}).DocumentTitle(); got != "科幻 - 噜噜视频" {
		t.Errorf("fallback title mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", DetailName: "推荐", Topic: Topic{Name: "科幻"}}).DocumentTitle(); got != "科幻_推荐 - 噜噜视频" {
		t.Errorf("detail-name suffix mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "专题详情" {
		t.Errorf("empty topic fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式", Topic: Topic{Name: "科幻"}}).DocumentTitle(); got != "显式" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "专题详情" {
		t.Errorf("empty BarTitle must default to 专题详情, got %q", got)
	}
}
