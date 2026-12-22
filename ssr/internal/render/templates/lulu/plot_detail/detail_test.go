package plot_detail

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

// fullPage returns a populated plot detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "三体 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "剧情,科幻",
		Canonical:   "https://example.test/plot/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/plot/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/plot/1"},
		},
		PageTitle: "剧情详情",
		CoverW:    2,
		CoverH:    3,
		Vod: Vod{
			ID:      1,
			TypeID:  8,
			Name:    "三体",
			Pic:     "https://example.test/poster/1.jpg",
			Classes: []string{"科幻", "悬疑"},
			Year:    "2023",
			Area:    "内地",
			Remarks: "更新至10集",
			Blurb:   "科幻剧",
			Content: "剧情介绍",
		},
	}
}

// TestRenderPlotDetailNoJSFirstScreen locks the detail shell: standalone HTML,
// vod name in <h1>, badges/tags/meta, no <script>, social meta for the vod.
func TestRenderPlotDetailNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	for _, want := range []string{
		`<h1 class="k-detail__title">三体</h1>`,
		`<span class="k-page__bar-title">剧情详情</span>`,
		`更新至10集`,
		`<span>科幻</span>`,
		`2023 · 内地`,
		`<div class="k-detail__content">剧情介绍</div>`,
		`<meta property="og:type" content="video.other">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in plot detail HTML:\n%s", want, got)
		}
	}
}

// TestRenderPlotDetailMetadata locks the SEO head and alternates.
func TestRenderPlotDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<title>三体 - 噜噜视频</title>`,
		`<meta name="description" content="合成描述">`,
		`<meta name="keywords" content="剧情,科幻">`,
		`<link rel="canonical" href="https://example.test/plot/1">`,
		`<html lang="zh-Hans">`,
		`<link rel="alternate" hreflang="zh-Hans" href="/plot/1">`,
		`<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/plot/1">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in metadata:\n%s", want, got)
		}
	}
}

// TestRenderPlotDetailEscapes asserts the vod fields are escaped.
func TestRenderPlotDetailEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Vod: Vod{
			Name:    `三体 <剧> "名" & 详情`,
			Content: "介绍 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Classes: []string{"<危险>", "A&B"},
			Area:    "<内地>",
		},
	})

	if !strings.Contains(got, "三体 &lt;剧&gt; &#34;名&#34; &amp; 详情") {
		t.Errorf("escaped name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<危险>") {
		t.Errorf("tag markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<内地>") {
		t.Errorf("area markup was not escaped:\n%s", got)
	}
}

// TestRenderPlotDetailEmptyState locks the degenerate-model fallback.
func TestRenderPlotDetailEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>剧情详情</title>") {
		t.Errorf("empty vod title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-detail__title">剧情详情</h1>`) {
		t.Errorf("empty vod h1 fallback missing:\n%s", got)
	}
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("empty model must not emit social meta:\n%s", got)
	}
}

// TestVodHelpers locks the vod row helpers.
func TestVodHelpers(t *testing.T) {
	v := fullPage().Vod
	if got := v.Title(); got != "三体" {
		t.Errorf("Title mismatch, got %q", got)
	}
	if got := v.Meta(); got != "2023 · 内地" {
		t.Errorf("Meta mismatch, got %q", got)
	}
	if got := v.Subtext(); got != "科幻剧" {
		t.Errorf("Subtext mismatch, got %q", got)
	}
	if got := v.TagList(); len(got) != 2 {
		t.Errorf("TagList mismatch, got %d", len(got))
	}
	if got := (Vod{Class: "科幻,悬疑"}).Tags(); len(got) != 2 {
		t.Errorf("Class split mismatch, got %d", len(got))
	}
}
