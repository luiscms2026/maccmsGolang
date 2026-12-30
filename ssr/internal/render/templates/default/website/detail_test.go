package websiteindex

import (
	"strings"
	"testing"
)

func renderDetail(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDetail(&sb, p); err != nil {
		t.Fatalf("RenderDetail: %v", err)
	}
	return sb.String()
}

func sampleDetail() DetailPage {
	return DetailPage{
		SiteName:    "默认站",
		Title:       "示例站点 - 默认站",
		Description: "站点简介",
		Keywords:    "影视,导航",
		Canonical:   "https://example.test/website/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "en", Href: "https://example.test/en/website/1.html"},
		},
		Website: WebsiteDetail{
			ID:            1,
			Name:          "示例站点",
			Logo:          "/logo/1.png",
			Area:          "中国内地",
			Lang:          "中文",
			Score:         8.5,
			Remarks:       "官方站点",
			Hits:          1024,
			JumpURL:       "https://example.com",
			Tags:          []string{"影视", "导航"},
			Content:       "<p>这是一个<b>站点</b>介绍</p>",
			PicScreenshot: []string{"/shot/1.jpg", "/shot/2.jpg"},
		},
	}
}

// TestRenderWebsiteDetailNoJSFirstScreen locks the default theme website detail
// first screen: a standalone document whose title/description/keywords/canonical/
// robots/alternates are server-rendered and escaped, with the detail body class
// and the website name heading, and no <script>.
func TestRenderWebsiteDetailNoJSFirstScreen(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>示例站点 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="站点简介"`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="影视,导航"`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/website/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/website/1.html">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="website-detail-body"`) || !strings.Contains(got, `data-detail-id="1"`) {
		t.Errorf("website detail body class/data missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title">示例站点</h2>`) {
		t.Errorf("website name heading missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailTitleFallback locks the v11 title rule:
// {name} - {site.name}, then the bare name.
func TestRenderWebsiteDetailTitleFallback(t *testing.T) {
	if got := (DetailPage{Title: "显式 - 标题", Website: WebsiteDetail{Name: "站点"}, SiteName: "默认站"}).DocumentTitle(); got != "显式 - 标题" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (DetailPage{Website: WebsiteDetail{Name: "站点"}, SiteName: "默认站"}).DocumentTitle(); got != "站点 - 默认站" {
		t.Errorf("fallback title = %q", got)
	}
	if got := (DetailPage{Website: WebsiteDetail{Name: "站点"}}).DocumentTitle(); got != "站点" {
		t.Errorf("bare name title = %q", got)
	}
}

// TestRenderWebsiteDetailMetaFallbacks locks the description/keywords
// derivation: description = remarks ?: name, keywords = tags joined.
func TestRenderWebsiteDetailMetaFallbacks(t *testing.T) {
	if got := (DetailPage{Description: "显式", Website: WebsiteDetail{Name: "站点", Remarks: "备注"}}).MetaDescription(); got != "显式" {
		t.Errorf("explicit description = %q", got)
	}
	if got := (DetailPage{Website: WebsiteDetail{Name: "站点", Remarks: "备注"}}).MetaDescription(); got != "备注" {
		t.Errorf("remarks description fallback = %q", got)
	}
	if got := (DetailPage{Website: WebsiteDetail{Name: "站点"}}).MetaDescription(); got != "站点" {
		t.Errorf("name description fallback = %q", got)
	}
	if got := (DetailPage{Keywords: "显式", Website: WebsiteDetail{Tags: []string{"a", "b"}}}).MetaKeywords(); got != "显式" {
		t.Errorf("explicit keywords = %q", got)
	}
	if got := (DetailPage{Website: WebsiteDetail{Tags: []string{"a", "b"}}}).MetaKeywords(); got != "a,b" {
		t.Errorf("tag keywords fallback = %q", got)
	}
}

// TestRenderWebsiteDetailHero locks the hero card: logo, meta line (area/lang/
// score/remarks), hits and the 访问网站 jump button.
func TestRenderWebsiteDetailHero(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.Contains(got, `<img src="/logo/1.png" alt="示例站点" loading="lazy">`) {
		t.Errorf("logo image missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="data">中国内地 / 中文 / 评分 8.5 / 官方站点</li>`) {
		t.Errorf("meta line missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `<li class="data">浏览 1024</li>`) {
		t.Errorf("hits line missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="btn" href="https://example.com" target="_blank" rel="noopener nofollow">访问网站</a>`) {
		t.Errorf("jump button missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailNoJumpURL locks that the 访问网站 button is absent when
// jump_url is empty.
func TestRenderWebsiteDetailNoJumpURL(t *testing.T) {
	got := renderDetail(t, DetailPage{SiteName: "默认站", Website: WebsiteDetail{ID: 1, Name: "站点"}})
	if strings.Contains(got, "访问网站") || strings.Contains(got, "playbtn") {
		t.Errorf("jump button must be absent without jump_url:\n%s", got)
	}
}

// TestRenderWebsiteDetailSections locks the 标签 wall (escaped plain text, no
// search links), the escaped 站点介绍 content and the 网站快照 strip.
func TestRenderWebsiteDetailSections(t *testing.T) {
	got := renderDetail(t, sampleDetail())

	if !strings.Contains(got, `<h3 class="title">标签</h3>`) || !strings.Contains(got, `<span class="tag_item">影视</span>`) {
		t.Errorf("tag wall missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3 class="title">站点介绍</h3>`) {
		t.Errorf("content heading missing:\n%s", got)
	}
	if strings.Contains(got, "<b>站点</b>") || strings.Contains(got, "<p>这是") {
		t.Errorf("content must be escaped, not raw HTML:\n%s", got)
	}
	if !strings.Contains(got, "这是一个&lt;b&gt;站点&lt;/b&gt;介绍") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3 class="title">网站快照</h3>`) {
		t.Errorf("screenshot heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/shot/1.jpg" alt="示例站点 截图" loading="lazy">`) {
		t.Errorf("screenshot image missing:\n%s", got)
	}
}

// TestRenderWebsiteDetailErrorState locks the server-rendered error state.
func TestRenderWebsiteDetailErrorState(t *testing.T) {
	got := renderDetail(t, DetailPage{SiteName: "默认站", Error: "站点已下架", Website: WebsiteDetail{ID: 1, Name: "站点"}})

	if !strings.Contains(got, `<div class="no-data mac-website-detail__error" role="alert">`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">站点已下架</p>`) {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "站点介绍") || strings.Contains(got, "网站快照") {
		t.Errorf("detail content must not render in the error state:\n%s", got)
	}
}

// TestRenderWebsiteDetailCounterMarkers locks the four hidden hit-counter
// markers with data-mid="11" (issue #827).
func TestRenderWebsiteDetailCounterMarkers(t *testing.T) {
	got := renderDetail(t, sampleDetail())
	for _, typ := range []string{"hits", "hits_day", "hits_week", "hits_month"} {
		want := `data-mid="11" data-id="1" data-type="` + typ + `"`
		if !strings.Contains(got, want) {
			t.Errorf("counter marker %q missing:\n%s", typ, got)
		}
	}
}

// TestRenderWebsiteDetailEscaping locks context escaping: unsafe URL schemes are
// neutralized and content is not injected.
func TestRenderWebsiteDetailEscaping(t *testing.T) {
	got := renderDetail(t, DetailPage{
		SiteName: "默认站",
		Website: WebsiteDetail{
			ID:      1,
			Name:    "张三 & 站点",
			JumpURL: "javascript:alert(1)",
			Content: "<script>alert(1)</script>",
			Tags:    []string{"<b>标签</b>"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("script must not be injected:\n%s", got)
	}
	if !strings.Contains(got, "张三 &amp; 站点") {
		t.Errorf("ampersand not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe jump_url scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe jump_url scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, "&lt;b&gt;标签&lt;/b&gt;") {
		t.Errorf("tag markup not escaped:\n%s", got)
	}
}

// TestWebsiteDetailMetaLine locks the hero meta line join logic.
func TestWebsiteDetailMetaLine(t *testing.T) {
	if got := (WebsiteDetail{Area: "中国", Lang: "中文", Score: 7, Remarks: "备注"}).MetaLine(); got != "中国 / 中文 / 评分 7 / 备注" {
		t.Errorf("full meta line = %q", got)
	}
	if got := (WebsiteDetail{}).MetaLine(); got != "" {
		t.Errorf("empty meta line = %q", got)
	}
	if got := (WebsiteDetail{Score: 0, Remarks: "x"}).MetaLine(); got != "x" {
		t.Errorf("zero-score meta line = %q", got)
	}
}
