package vodplayer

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

// fullPage returns a populated standalone player page for positive-path
// assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       "视频详情 - 噜噜视频",
		Description: "合成描述",
		Keywords:    "电影,播放",
		Canonical:   "https://example.test/vod/player/1/1/1",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/vod/player/1/1/1"},
			{Lang: "zh-Hant", Href: "/zh-Hant/vod/player/1/1/1"},
		},
		PageTitle: "视频详情",
		Vod: Vod{
			ID:       1,
			Name:     "第一集",
			Pic:      "https://example.test/poster/1.jpg",
			PicThumb: "https://example.test/poster/1_t.jpg",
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
	if !strings.Contains(got, `<h1 class="k-detail__title">视频详情</h1>`) {
		t.Errorf("empty-item heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">视频详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" data-k-safe-back aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>视频详情 - 噜噜视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,播放">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/player/1/1/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/player/1/1/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/vod/player/1/1/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

func TestRenderSocialMetaFromVod(t *testing.T) {
	got := render(t, fullPage())

	// v11 seo_meta.twig reads `vod` and emits a video.other social card even
	// though the generic detail body does not render the vod.
	for _, want := range []string{
		`<meta property="og:type" content="video.other">`,
		`<meta property="og:title" content="第一集">`,
		`<meta property="og:description" content="合成描述">`,
		`<meta property="og:url" content="https://example.test/vod/player/1/1/1">`,
		`<meta property="og:image" content="https://example.test/poster/1.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="第一集">`,
		`<meta name="twitter:description" content="合成描述">`,
		`<meta name="twitter:image" content="https://example.test/poster/1.jpg">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("social meta missing %q:\n%s", want, got)
		}
	}
	// JSON-LD structured data is intentionally omitted this round (D05 H.3).
	if strings.Contains(got, "application/ld+json") {
		t.Errorf("JSON-LD must be omitted (pending D05 H.3 decision):\n%s", got)
	}
}

func TestRenderNoVodOmitsSocialMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, "og:") || strings.Contains(got, "twitter:") {
		t.Errorf("a page without a vod must not emit social meta:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>视频详情</title>") {
		t.Errorf("empty player title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">视频详情</h1>") {
		t.Errorf("empty player h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="视频详情"`) {
		t.Errorf("cover alt fallback missing:\n%s", got)
	}
	// The generic detail body is empty for the standalone player page (v11
	// _generic/detail.twig reads item/detail/…, not vod): no tags, meta, sub,
	// content or related grid — and, unlike the default theme, no player panel
	// / episode navigation / play_gate panel.
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("empty item must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty item must not render a sub line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty item must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("empty related must not render the related grid:\n%s", got)
	}
	if strings.Contains(got, "player-panel") || strings.Contains(got, "MacPlayer") ||
		strings.Contains(got, "player_showtry") {
		t.Errorf("lulu player page must not render the default-theme player panel:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderEscapesMetadata(t *testing.T) {
	const evil = `<script>alert("x")</script> & 详情`
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       evil,
		Description: `<meta name="x" content="y">`,
		Keywords:    "A&B,<危险>",
		Canonical:   "https://example.test/vod/player/1/1/1?a=1&b=2",
		Vod: Vod{
			ID:   1,
			Name: evil,
			Pic:  "https://example.test/poster/1.jpg?x=1&y=2",
		},
	})

	// The document <title> and the social-meta attributes escape the injected
	// markup; the raw tags must never survive.
	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in title/vod.name was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped vod name missing from the output:\n%s", got)
	}
	// Attribute context escaping of the double quote.
	if !strings.Contains(got, "&#34;x&#34;") {
		t.Errorf("escaped double quote in attribute value missing:\n%s", got)
	}
	// Description markup is escaped.
	if strings.Contains(got, `<meta name="x"`) {
		t.Errorf("description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;meta name=&#34;x&#34;") {
		t.Errorf("escaped description missing:\n%s", got)
	}
	// Keywords markup is escaped.
	if strings.Contains(got, "<危险>") {
		t.Errorf("keywords markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "A&amp;B") {
		t.Errorf("ampersand in keywords not escaped:\n%s", got)
	}
	// Ampersand in canonical href is escaped.
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/player/1/1/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	// Ampersand in the poster image URL is escaped.
	if !strings.Contains(got, `content="https://example.test/poster/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in og:image not escaped:\n%s", got)
	}
}

func TestRenderUnsafeURLNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "javascript:alert(1)",
		Vod: Vod{
			ID:   1,
			Name: "第一集",
		},
	})

	// html/template neutralizes unsafe URL schemes in URL-valued attributes
	// (the canonical link href) instead of emitting them.
	if strings.Contains(got, `<link rel="canonical" href="javascript:`) {
		t.Errorf("unsafe canonical URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="#ZgotmplZ">`) {
		t.Errorf("unsafe canonical URL not neutralized:\n%s", got)
	}
}

func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "视频详情",
		Error:     "播放数据加载失败 <重试>",
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must be announced with role=alert:\n%s", got)
	}
	if !strings.Contains(got, "播放数据加载失败 &lt;重试&gt;") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<重试>") {
		t.Errorf("raw markup in the error message was not escaped:\n%s", got)
	}
	// The normal empty-state shell is suppressed.
	if strings.Contains(got, "k-detail__cover") {
		t.Errorf("error state must suppress the normal detail shell:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频"}).DocumentTitle(); got != "视频详情 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "视频详情" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频", Title: "显式标题"}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "视频详情" {
		t.Errorf("empty BarTitle must default to 视频详情, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("empty LangOr must default to %s, got %q", DefaultLang, got)
	}
	if got := (Page{Lang: "zh-Hant"}).LangOr(); got != "zh-Hant" {
		t.Errorf("explicit Lang must win, got %q", got)
	}
}

func TestVodPosterFallback(t *testing.T) {
	if got := (Vod{Pic: "a.jpg", PicThumb: "a_t.jpg"}).Poster(); got != "a.jpg" {
		t.Errorf("Pic must win, got %q", got)
	}
	if got := (Vod{PicThumb: "a_t.jpg"}).Poster(); got != "a_t.jpg" {
		t.Errorf("PicThumb must apply when Pic is empty, got %q", got)
	}
	if got := (Vod{}).Poster(); got != "" {
		t.Errorf("empty poster must be empty, got %q", got)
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
		`"title":"视频详情 - 噜噜视频"`,
		`"description":"合成描述"`,
		`"keywords":"电影,播放"`,
		`"canonical":"https://example.test/vod/player/1/1/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/vod/player/1/1/1"},{"lang":"zh-Hant","href":"/zh-Hant/vod/player/1/1/1"}]`,
		`"page_title":"视频详情"`,
		`"vod":{"id":1,"name":"第一集","pic":"https://example.test/poster/1.jpg","pic_thumb":"https://example.test/poster/1_t.jpg"}`,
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
	p := Page{Vod: Vod{ID: 1}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"alternates"`, `"page_title"`, `"error"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
	if !strings.Contains(got, `"vod":{"id":1}`) {
		t.Errorf("vod must always serialize, got: %s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("player.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/lulu/html-vod-player-twig/*.html.
func TestRenderTemplateName(t *testing.T) {
	if playerTmpl.Name() != "player.html" {
		t.Errorf("template base name = %q, want %q", playerTmpl.Name(), "player.html")
	}
	if playerTmpl.Lookup("player.html") == nil {
		t.Errorf("Lookup(%q) is nil", "player.html")
	}
}
