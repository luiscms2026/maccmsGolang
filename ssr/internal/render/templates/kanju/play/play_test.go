package play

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

// fullPage returns a populated player page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "看剧视频",
		Title:       "视频详情 - 看剧视频",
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
	// v11 back href is javascript:history.back(); the no-JS first screen
	// adapts it to /vod (kanju module-list convention) with the chevronL icon.
	if !strings.Contains(got, `<a class="k-page__back" href="/vod" aria-label="返回">`) {
		t.Errorf("back link missing or wrong target/label (v11 page_back = 返回):\n%s", got)
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("chevronL back icon missing:\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>视频详情 - 看剧视频</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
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

// TestRenderNoSocialMeta locks the kanju theme difference: unlike the lulu
// theme, theme/kanju/html/widget/seo_meta.twig emits only keywords/description
// and no Open Graph / Twitter social card, so the kanju player page must never
// emit og:/twitter: or JSON-LD — even with full metadata present.
func TestRenderNoSocialMeta(t *testing.T) {
	got := render(t, fullPage())
	for _, forbidden := range []string{"og:", "twitter:", "application/ld+json"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("kanju player page must not emit %q:\n%s", forbidden, got)
		}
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
	// The generic detail body is empty for the player page (v11
	// _generic/detail.twig reads item/detail/…, not vod): no tags, meta, sub,
	// content or related grid — and, unlike the default theme, no player panel.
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
	// No default-theme player markup may leak into the kanju empty shell.
	for _, forbidden := range []string{"k-player", "player_aaaa", "MacPlayer", "k-episode", "play_gate"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("kanju player page must not render default-theme player markup %q:\n%s", forbidden, got)
		}
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderEscapesMetadata(t *testing.T) {
	const evil = `<script>alert("x")</script> & 详情`
	got := render(t, Page{
		SiteName:    "看剧视频",
		Title:       evil,
		Description: `<meta name="x" content="y">`,
		Keywords:    "A&B,<危险>",
		Canonical:   "https://example.test/vod/player/1/1/1?a=1&b=2",
		PageTitle:   evil,
	})

	// The document <title> and the page-bar title escape the injected markup;
	// the raw tags must never survive.
	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in title/page_title was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped markup missing from the output:\n%s", got)
	}
	// Attribute-context escaping of the double quote in the description.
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
}

func TestRenderUnsafeURLNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧视频",
		Canonical: "javascript:alert(1)",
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
		SiteName:  "看剧视频",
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
	if got := (Page{SiteName: "看剧视频"}).DocumentTitle(); got != "视频详情 - 看剧视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "视频详情" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "看剧视频", Title: "显式标题"}).DocumentTitle(); got != "显式标题" {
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

func TestBackLinkMethods(t *testing.T) {
	if got := (Page{}).BackHref(); got != "/vod" {
		t.Errorf("BackHref = %q, want %q", got, "/vod")
	}
	if got := (Page{}).BackLabelOr(); got != "返回" {
		t.Errorf("BackLabelOr = %q, want %q", got, "返回")
	}
	if got := (Page{}).PosterPlaceholder(); got != PlaceholderPoster {
		t.Errorf("PosterPlaceholder = %q, want %q", got, PlaceholderPoster)
	}
	if (Page{}).HasError() {
		t.Errorf("empty Error must not report HasError")
	}
	if !(Page{Error: "x"}).HasError() {
		t.Errorf("non-empty Error must report HasError")
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧视频"`,
		`"title":"视频详情 - 看剧视频"`,
		`"description":"合成描述"`,
		`"keywords":"电影,播放"`,
		`"canonical":"https://example.test/vod/player/1/1/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/vod/player/1/1/1"},{"lang":"zh-Hant","href":"/zh-Hant/vod/player/1/1/1"}]`,
		`"page_title":"视频详情"`,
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
	p := Page{}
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
	if got != "{}" {
		t.Errorf("empty Page must marshal to {}, got: %s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("play.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/play/*.html.
func TestRenderTemplateName(t *testing.T) {
	if playTmpl.Name() != "play.html" {
		t.Errorf("template base name = %q, want %q", playTmpl.Name(), "play.html")
	}
	if playTmpl.Lookup("play.html") == nil {
		t.Errorf("Lookup(%q) is nil", "play.html")
	}
}
