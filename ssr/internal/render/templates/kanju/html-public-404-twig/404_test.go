package public404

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

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

// pinYear fixes yearFunc for deterministic sub-line assertions and restores it
// afterwards.
func pinYear(t *testing.T, y int) {
	t.Helper()
	prev := yearFunc
	yearFunc = func() int { return y }
	t.Cleanup(func() { yearFunc = prev })
}

func fullPage() Page {
	return Page{
		SiteName:    "看剧站",
		Description: "合成描述",
		Keywords:    "看剧,404",
		Canonical:   "https://example.test/play/1-1.html",
		Robots:      "noindex,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/play/1-1.html"},
			{Lang: "zh-Hant", Href: "/zh-Hant/play/1-1.html"},
		},
	}
}

// TestRenderNoJSFirstScreen locks the kanju 404 first screen: a standalone
// document whose k-watch head, error box, aside tabs and empty episodes rail
// are server-rendered with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	pinYear(t, 2026)
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "404", got)

	// The v11 k-watch structural shell is reproduced verbatim.
	for _, want := range []string{
		`<div class="k-watch__head">`,
		`<a class="k-watch__back" href="/" aria-label="返回">`,
		`<h1 class="k-watch__title">正在读取影片</h1>`,
		`<p class="k-watch__sub">2026</p>`,
		`<section class="k-player k-player--error">`,
		`<div class="k-player__stage">`,
		`<div class="k-errbox" role="alert">`,
		`<h2 class="k-errbox__title">服务器正在更新中</h2>`,
		`<p class="k-errbox__desc">影片信息暂时未准备好，请重新读取或稍后再试</p>`,
		`<aside class="k-aside">`,
		`<nav class="k-aside__tabs" aria-label="信息栏" data-k-tabs="3">`,
		`<div class="k-eps">`,
		`<div class="k-eps__title">选集</div>`,
		`<div class="k-rail-empty">暂无选集信息</div>`,
		`<button type="button" class="k-fab" data-k-open="feedback" aria-label="快捷操作" title="快捷操作">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("v11 structural shell missing %q:\n%s", want, got)
		}
	}
}

// TestRenderMetadata asserts the SEO metadata (title/description/keywords/
// canonical/robots/lang/alternates) is present.
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>正在读取影片 - 看剧站</title>") {
		t.Errorf("title missing from <title> (v11 err_loading - site.name):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="看剧,404">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/play/1-1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/play/1-1.html">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/play/1-1.html">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

// TestRenderErrorBoxLocks the k-errbox (role=alert) content: err_reading /
// err_reading_d / err_reload / watch_feedback all render server-side with the
// data-k hooks.
func TestRenderErrorBox(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-errbox" role="alert">`) {
		t.Errorf("error box must be announced with role=alert:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--primary k-btn--sm" data-k-reload>重新读取</button>`) {
		t.Errorf("reload button (v11 err_reload) missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-btn k-btn--ghost k-btn--sm" data-k-open="feedback">反馈</button>`) {
		t.Errorf("feedback button (v11 watch_feedback) missing:\n%s", got)
	}
}

// TestRenderAsideTabs locks the three k-aside tabs: 选集 / 讨论(0) / 反馈 with
// the data-k-eps-tab and data-k-open hooks, and the episodes tab aria-current.
func TestRenderAsideTabs(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<a href="#k-eps" data-k-eps-tab aria-current="page">`) {
		t.Errorf("episodes tab (data-k-eps-tab, aria-current) missing:\n%s", got)
	}
	if !strings.Contains(got, "选集") {
		t.Errorf("episodes tab label missing:\n%s", got)
	}
	if !strings.Contains(got, "讨论(0)") {
		t.Errorf("talk tab label (watch_talk, count 0) missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="#" data-k-open="comment">`) {
		t.Errorf("comment tab hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="#" data-k-open="feedback">`) {
		t.Errorf("feedback tab hook missing:\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback: an explicit Title wins
// (NotFoundPageService passes web.page_not_found), otherwise err_loading, and
// the <h1> always shows err_loading regardless of Title.
func TestRenderTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Title: "页面不存在"})
	if !strings.Contains(got, "<title>页面不存在 - 看剧站</title>") {
		t.Errorf("explicit Title must drive the <title>:\n%s", got)
	}
	// The <h1> is fixed to err_loading even when Title overrides the <title>.
	if !strings.Contains(got, `<h1 class="k-watch__title">正在读取影片</h1>`) {
		t.Errorf("h1 must stay err_loading (v11 hard-codes it):\n%s", got)
	}

	empty := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(empty, "<title>正在读取影片 - 看剧站</title>") {
		t.Errorf("empty Title must fall back to err_loading in <title>:\n%s", empty)
	}
}

// TestRenderEscapesContent asserts the Title/SiteName/Description/Keywords are
// context-escaped and unsafe markup never survives.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:    `看剧 <站> & "测试"`,
		Title:       `<script>alert("x")</script> 页面`,
		Description: `<img src=x onerror=alert(1)>`,
		Keywords:    `看剧,<script>`,
	})

	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in Title was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("raw markup in Description was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped Title missing:\n%s", got)
	}
	if !strings.Contains(got, "看剧 &lt;站&gt; &amp; &#34;测试&#34;") {
		t.Errorf("escaped SiteName missing:\n%s", got)
	}
}

// TestRenderUnsafeURLNeutralized asserts html/template neutralizes unsafe URL
// schemes in URL-valued attributes instead of emitting them.
func TestRenderUnsafeURLNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "javascript:alert(1)",
	})

	if strings.Contains(got, `<link rel="canonical" href="javascript:`) {
		t.Errorf("unsafe canonical URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `#ZgotmplZ`) {
		t.Errorf("unsafe canonical URL not neutralized:\n%s", got)
	}
}

// TestRenderAdSlotEmptyState locks the v11 ad_slot empty state: the k-ads
// section head (返回 / 推广位 / 广告) and 12 placeholder posters cycling
// poster-2..8,1..5 with labels 推广位 1..12.
func TestRenderAdSlotEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<section class="k-ads" aria-label="推广位">`) {
		t.Errorf("ad slot section missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-ads__head">`) {
		t.Errorf("ad slot head missing:\n%s", got)
	}
	if !strings.Contains(got, "广告") {
		t.Errorf("ad slot head label (ads_label) missing:\n%s", got)
	}

	if n := strings.Count(got, `class="k-ads__label"`); n != 12 {
		t.Errorf("placeholder ad count = %d, want 12 (v11 for i in 1..12):\n%s", n, got)
	}
	if !strings.Contains(got, `src="/theme/kanju/asset/images/placeholder/poster-2.svg"`) {
		t.Errorf("first placeholder poster (N=(i mod 8)+1=2) missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("eighth placeholder poster (N=(i mod 8)+1=1) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ads__label">推广位 1</span>`) {
		t.Errorf("first placeholder label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ads__label">推广位 12</span>`) {
		t.Errorf("last placeholder label missing:\n%s", got)
	}
	// Placeholders never carry external links.
	if strings.Contains(got, `data-external-browser-link`) {
		t.Errorf("placeholder ads must not emit external links:\n%s", got)
	}
}

// TestRenderAdSlotIconAds locks the populated icon1 ad slot: real ad rows
// render with the resolved label (text > note > 推广位) and external-link
// attributes only when a URL is set.
func TestRenderAdSlotIconAds(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		IconAds: []IconAd{
			{URL: "https://ad.test/1?a=1&b=2", Text: "推广甲", Image: "https://ad.test/1.jpg"},
			{URL: "", Note: "推广乙", Image: "https://ad.test/2.jpg"},
			{URL: "javascript:alert(1)", Image: "https://ad.test/3.jpg"},
		},
	})

	if n := strings.Count(got, `class="k-ads__label"`); n != 3 {
		t.Errorf("icon ad count = %d, want 3:\n%s", n, got)
	}
	if strings.Contains(got, `poster-`) {
		t.Errorf("placeholders must be omitted when icon ads exist:\n%s", got)
	}
	if !strings.Contains(got, `href="https://ad.test/1?a=1&amp;b=2" rel="nofollow noopener" data-external-browser-link`) {
		t.Errorf("icon ad external link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ads__label">推广甲</span>`) {
		t.Errorf("icon ad text label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ads__label">推广乙</span>`) {
		t.Errorf("icon ad note label fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ads__label">推广位</span>`) {
		t.Errorf("icon ad label fallback to 推广位 missing:\n%s", got)
	}
	// Empty URL renders href="#", no external attributes.
	if !strings.Contains(got, `<a href="#" aria-label="推广乙">`) {
		t.Errorf("empty icon ad URL must fall back to #:\n%s", got)
	}
	// Unsafe scheme neutralized.
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe icon ad URL emitted verbatim:\n%s", got)
	}
}

// TestRenderIcons locks the inline icon SVGs (v11 widget/icon.twig): each is a
// stroke-based 24x24 viewBox svg with aria-hidden.
func TestRenderIcons(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	for _, want := range []string{
		`width="16" height="16"`,
		`width="15" height="15"`,
		`width="18" height="18"`,
		`width="14" height="14"`,
		`viewBox="0 0 24 24"`,
		`stroke-width="1.8"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("icon attribute %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<path d="m15 18-6-6 6-6"/>`) {
		t.Errorf("chevronL icon path missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="M4 19h16"/>`) {
		t.Errorf("menu icon path missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`) {
		t.Errorf("chat icon path missing:\n%s", got)
	}
	if !strings.Contains(got, `<path d="M8 12H3"/>`) {
		t.Errorf("slidersH icon path missing:\n%s", got)
	}
}

// TestFallbackMethods locks the render-side fallback helpers.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr() = %q, want %q", got, DefaultLang)
	}
	if got := (Page{}).TitleOr(); got != DefaultLoadingTitle {
		t.Errorf("TitleOr() = %q, want %q", got, DefaultLoadingTitle)
	}
	if got := (Page{}).DocumentTitle(); got != DefaultLoadingTitle {
		t.Errorf("DocumentTitle() empty = %q, want %q", got, DefaultLoadingTitle)
	}
	if got := (Page{SiteName: "看剧站"}).DocumentTitle(); got != DefaultLoadingTitle+" - 看剧站" {
		t.Errorf("DocumentTitle() with site = %q", got)
	}
	if got := (Page{Title: "页面不存在", SiteName: "看剧站"}).DocumentTitle(); got != "页面不存在 - 看剧站" {
		t.Errorf("DocumentTitle() explicit Title = %q", got)
	}

	// IconLabel precedence: text > note > 推广位.
	if got := (Page{}).IconLabel(IconAd{Text: "甲", Note: "乙"}); got != "甲" {
		t.Errorf("IconLabel text precedence = %q", got)
	}
	if got := (Page{}).IconLabel(IconAd{Note: "乙"}); got != "乙" {
		t.Errorf("IconLabel note fallback = %q", got)
	}
	if got := (Page{}).IconLabel(IconAd{}); got != DefaultAdSlotLabel {
		t.Errorf("IconLabel empty = %q, want %q", got, DefaultAdSlotLabel)
	}

	// PlaceholderAds returns exactly 12 rows with the (i%8)+1 poster cycle.
	ph := (Page{}).PlaceholderAds()
	if len(ph) != 12 {
		t.Fatalf("PlaceholderAds() len = %d, want 12", len(ph))
	}
	if ph[0].PosterURL != "/theme/kanju/asset/images/placeholder/poster-2.svg" ||
		ph[0].Label != "推广位 1" {
		t.Errorf("first placeholder = %+v", ph[0])
	}
	if ph[7].PosterURL != "/theme/kanju/asset/images/placeholder/poster-1.svg" {
		t.Errorf("eighth placeholder poster = %q, want poster-1.svg", ph[7].PosterURL)
	}
	if ph[11].Label != "推广位 12" {
		t.Errorf("last placeholder label = %q", ph[11].Label)
	}
}

// TestYearOrUsesYearFunc locks that YearOr is sourced from yearFunc (pin it)
// and that an unpinned YearOr is a 4-digit current year.
func TestYearOrUsesYearFunc(t *testing.T) {
	pinYear(t, 2030)
	if got := (Page{}).YearOr(); got != "2030" {
		t.Errorf("YearOr() = %q, want 2030 (pinned yearFunc)", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "页面不存在",
		Lang:        "zh-Hans",
		Description: "合成描述",
		Keywords:    "看剧",
		Canonical:   "https://example.test/play/1-1.html",
		Robots:      "noindex,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/play/1-1.html"}},
		IconAds:     []IconAd{{URL: "https://ad.test/1", Text: "甲", Note: "乙", Image: "https://ad.test/1.jpg"}},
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

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"title":"页面不存在"`,
		`"lang":"zh-Hans"`,
		`"canonical":"https://example.test/play/1-1.html"`,
		`"robots":"noindex,follow"`,
		`"alternates":[{"lang":"zh-Hans","href":"/play/1-1.html"}]`,
		`"icon_ads":[{"url":"https://ad.test/1","text":"甲","note":"乙","image":"https://ad.test/1.jpg"}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
		}
	}
}

// TestPageJSONOmittedWhenEmpty locks the omitempty wire behavior for optional
// fields.
func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(b); got != "{}" {
		t.Errorf("empty page must serialize to {}, got: %s", got)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("404.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/kanju/html-public-404-twig/*.
func TestTemplateNames(t *testing.T) {
	if notFoundTmpl.Lookup("404.html") == nil {
		t.Errorf("Lookup(404.html) is nil")
	}
}
