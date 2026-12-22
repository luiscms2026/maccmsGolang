package website_detail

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

// fullPage returns a populated website detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "示例站 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "网址,导航",
		Canonical:   "https://example.test/website/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/website/1"},
		},
		PageTitle: "网址详情",
		CoverW:    2,
		CoverH:    3,
		Website: Website{
			ID:      1,
			TypeID:  8,
			Name:    "示例站",
			Pic:     "https://example.test/website/1.jpg",
			Classes: []string{"影视", "导航"},
			Area:    "内地",
			Remarks: "推荐",
			Blurb:   "一个示例导航站",
			Content: "站点介绍",
		},
	}
}

// TestRenderNoJSFirstScreen locks the website detail shell: standalone HTML,
// name in <h1>, tags, meta and content blocks, no <script>, no social meta.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<h1 class="k-detail__title">示例站</h1>`,
		`<span class="k-page__bar-title">网址详情</span>`,
		`<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`,
		`<span class="k-lcard__tag">推荐</span>`,
		`<span>影视</span>`,
		`<span>导航</span>`,
		`>内地<`,
		`<div class="k-detail__content">站点介绍</div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in website detail HTML:\n%s", want, got)
		}
	}
}

// TestRenderMetadata locks the SEO head and the absence of social cards
// (website is not in SocialMeta::KINDS).
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<title>示例站 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="网址,导航">`,
		`<link rel="canonical" href="https://example.test/website/1">`,
		`<meta name="robots" content="index,follow">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/website/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/website/1">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in metadata:\n%s", want, got)
		}
	}
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") || strings.Contains(got, "ld+json") {
		t.Errorf("website detail must not emit social meta / JSON-LD:\n%s", got)
	}
}

// TestRenderCoverRatioStyle locks the cover aspect-ratio style and its absence
// when dimensions are not both positive.
func TestRenderCoverRatioStyle(t *testing.T) {
	got := render(t, fullPage())
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("cover aspect-ratio style missing:\n%s", got)
	}

	zero := render(t, Page{Website: Website{Name: "无封面比例"}})
	if strings.Contains(zero, "aspect-ratio") {
		t.Errorf("zero cover dimensions must not render a cover style:\n%s", zero)
	}
}

// TestRenderEscapesContent asserts the website fields are escaped (documented
// divergence from v11 |raw).
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Website: Website{
			Name:    `示例 <站> "名" & 详情`,
			Content: "介绍 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
			Classes: []string{"<危险>", "A&B"},
			Area:    "<内地>",
		},
	})

	if !strings.Contains(got, "示例 &lt;站&gt; &#34;名&#34; &amp; 详情") {
		t.Errorf("escaped name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "介绍 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "<危险>") {
		t.Errorf("tag markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<内地>") {
		t.Errorf("area markup was not escaped:\n%s", got)
	}
}

// TestRenderEmptyState locks the degenerate-model fallback.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>网址详情</title>") {
		t.Errorf("empty website title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">网址详情</h1>`) {
		t.Errorf("empty website h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tagless website must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderTagsTruncated locks the v11 `_tags|slice(0,6)` cap.
func TestRenderTagsTruncated(t *testing.T) {
	got := render(t, Page{
		Website: Website{
			Name:    "示例站",
			Classes: []string{"一", "二", "三", "四", "五", "六", "七", "八"},
		},
	})

	if strings.Contains(got, "七") || strings.Contains(got, "八") {
		t.Errorf("tags beyond the first 6 must not render:\n%s", got)
	}
	if n := strings.Count(got, "<span>"); n != 6 {
		t.Errorf("rendered tag count = %d, want 6:\n%s", n, got)
	}
}

// TestWebsiteHelpers locks the website row helpers.
func TestWebsiteHelpers(t *testing.T) {
	if got := (Website{Name: "示例站"}).Title(); got != "示例站" {
		t.Errorf("Title must prefer name, got %q", got)
	}
	if got := (Website{}).Title(); got != "网址详情" {
		t.Errorf("empty Title must default to 网址详情, got %q", got)
	}
	if got := (Website{Pic: "p"}).Poster(); got != "p" {
		t.Errorf("Poster must return pic, got %q", got)
	}
	if got := (Website{Classes: []string{"一", "二", "三", "四", "五", "六", "七"}}).TagList(); len(got) != 6 {
		t.Errorf("TagList must cap at 6, got %d", len(got))
	}
	if got := (Website{Area: "0"}).Meta(); got != "" {
		t.Errorf("Meta must filter \"0\" area, got %q", got)
	}
	if got := (Website{Area: "内地"}).Meta(); got != "内地" {
		t.Errorf("Meta mismatch, got %q", got)
	}
	if got := (Website{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext must prefer blurb, got %q", got)
	}
	if got := (Website{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext must fall back to sub, got %q", got)
	}
}

// TestDocumentTitleFallback locks the title block.
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Website: Website{Name: "示例站"}}).DocumentTitle(); got != "示例站 - 噜噜视频" {
		t.Errorf("fallback title mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "网址详情" {
		t.Errorf("empty website fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式", Website: Website{Name: "示例站"}}).DocumentTitle(); got != "显式" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "网址详情" {
		t.Errorf("empty BarTitle must default to 网址详情, got %q", got)
	}
}
