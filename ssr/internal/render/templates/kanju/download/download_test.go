package download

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

// fullPage returns a populated download page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "看剧站",
		Description: "合成描述",
		Keywords:    "看剧,应用下载",
		Canonical:   "https://example.test/download",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/download"},
			{Lang: "zh-Hant", Href: "/zh-Hant/download"},
		},
		AndroidURL: "https://example.test/app.apk",
		IOSURL:     "https://example.test/app.ipa",
	}
}

// TestRenderNoJSFirstScreen asserts the download page is a standalone HTML
// document whose heading and content are server-rendered (escaped) and which
// has no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-dl__title">应用下载</h1>`) {
		t.Errorf("download heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-ais__ctrl k-page__back k-ais__back k-lib__bar-back" href="/"`) {
		t.Errorf("header back link missing or wrong classes (v11 download.twig):\n%s", got)
	}
	if !strings.Contains(got, `aria-label="返回"`) {
		t.Errorf("back link aria-label (v11 page_back) missing:\n%s", got)
	}
}

// TestRenderMetadata asserts the SEO metadata (title/description/keywords/
// canonical/robots/lang/alternates) is present.
func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>应用下载 - 看剧站</title>") {
		t.Errorf("title missing from <title> (v11 dl_nav - site.name):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="看剧,应用下载">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/download">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/download">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/download">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
}

// TestRenderBothPlatforms asserts both download cards render with the two-card
// grid class, the platform labels/badges/descriptions, the download button and
// the resolved links.
func TestRenderBothPlatforms(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="k-dl__grid k-dl__grid--two">`) {
		t.Errorf("two-platform grid class missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-dl__plat">安卓手机</span>`) {
		t.Errorf("android platform label missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-dl__plat">iOS</span>`) {
		t.Errorf("ios platform label missing:\n%s", got)
	}
	if n := strings.Count(got, `<span class="k-dl__ok">可下载</span>`); n != 2 {
		t.Errorf("available badge count = %d, want 2:\n%s", n, got)
	}
	if !strings.Contains(got, `<p class="k-dl__desc">适用于 Android 8 及以上手机，安装包格式 APK。</p>`) {
		t.Errorf("android description missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-dl__desc">iOS 全新自签版本，按页面指引安装。</p>`) {
		t.Errorf("ios description missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/app.apk" rel="nofollow noopener" data-external-browser-link>`) {
		t.Errorf("android download link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/app.ipa" rel="nofollow noopener" data-external-browser-link>`) {
		t.Errorf("ios download link missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-btn k-btn--primary k-dl__btn"`); n != 2 {
		t.Errorf("download button count = %d, want 2:\n%s", n, got)
	}
	if n := strings.Count(got, "下载"); n < 2 {
		t.Errorf("button label 下载 missing (v11 dl_btn):\n%s", got)
	}
}

// TestRenderSinglePlatform asserts that when only one platform link is
// configured the one-card grid class is used and the other platform's card is
// omitted (v11 `_n == 1`).
func TestRenderSinglePlatform(t *testing.T) {
	androidOnly := render(t, Page{SiteName: "看剧站", AndroidURL: "https://example.test/app.apk"})
	if !strings.Contains(androidOnly, `<div class="k-dl__grid k-dl__grid--one">`) {
		t.Errorf("single-platform grid class missing:\n%s", androidOnly)
	}
	if !strings.Contains(androidOnly, `<span class="k-dl__plat">安卓手机</span>`) {
		t.Errorf("android card missing:\n%s", androidOnly)
	}
	if strings.Contains(androidOnly, `<span class="k-dl__plat">iOS</span>`) {
		t.Errorf("ios card must be omitted when only android is configured:\n%s", androidOnly)
	}

	iosOnly := render(t, Page{SiteName: "看剧站", IOSURL: "https://example.test/app.ipa"})
	if !strings.Contains(iosOnly, `<div class="k-dl__grid k-dl__grid--one">`) {
		t.Errorf("single-platform grid class missing (ios):\n%s", iosOnly)
	}
	if !strings.Contains(iosOnly, `<span class="k-dl__plat">iOS</span>`) {
		t.Errorf("ios card missing:\n%s", iosOnly)
	}
	if strings.Contains(iosOnly, `<span class="k-dl__plat">安卓手机</span>`) {
		t.Errorf("android card must be omitted when only ios is configured:\n%s", iosOnly)
	}
}

// TestRenderEmptyState asserts the v11 muted 未配置 cards render when neither
// platform link is configured, with no download buttons and no external links.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-dl__grid k-dl__grid--two" aria-hidden="true">`) {
		t.Errorf("empty-state muted grid missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-dl__card k-dl__card--muted"`); n != 2 {
		t.Errorf("muted card count = %d, want 2:\n%s", n, got)
	}
	if n := strings.Count(got, `<span class="k-dl__na">未配置</span>`); n != 2 {
		t.Errorf("not-configured badge count = %d, want 2 (v11 dl_na):\n%s", n, got)
	}
	if strings.Contains(got, `class="k-btn k-btn--primary k-dl__btn"`) {
		t.Errorf("empty state must not render download buttons:\n%s", got)
	}
	if strings.Contains(got, `data-external-browser-link`) {
		t.Errorf("empty state must not render external download links:\n%s", got)
	}
	if strings.Contains(got, `<span class="k-dl__ok">可下载</span>`) {
		t.Errorf("empty state must not render the available badge:\n%s", got)
	}
	// The tips section still renders in the empty state (v11 renders it
	// unconditionally).
	if !strings.Contains(got, `<h2 class="k-dl__tips-title">安装说明</h2>`) {
		t.Errorf("tips section missing in empty state:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderTips asserts the fixed install-tips list renders (v11 dl_tips_title
// + dl_tip_1..4).
func TestRenderTips(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", AndroidURL: "https://example.test/app.apk"})

	if !strings.Contains(got, `<h2 class="k-dl__tips-title">安装说明</h2>`) {
		t.Errorf("tips title missing:\n%s", got)
	}
	for _, tip := range []string{
		"从本站下载页获取安装包。",
		"打开安装包并按系统提示完成安装。",
		"若系统拦截，请允许当前浏览器或文件管理器安装未知应用。",
		"安装完成后打开应用即可使用。",
	} {
		if !strings.Contains(got, "<li>"+tip+"</li>") {
			t.Errorf("tip %q missing:\n%s", tip, got)
		}
	}
}

// TestRenderAppDlOverrides asserts the theme app_dl title/subtitle/btn override
// the zh-Hans defaults in the h1, subtitle and button label.
func TestRenderAppDlOverrides(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Heading:     "下载看剧 App",
		Subtitle:    "随时随地在手机上追剧。",
		ButtonLabel: "立即下载",
		AndroidURL:  "https://example.test/app.apk",
	})

	if !strings.Contains(got, `<h1 class="k-dl__title">下载看剧 App</h1>`) {
		t.Errorf("app_dl.title override missing in h1:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-dl__sub">随时随地在手机上追剧。</p>`) {
		t.Errorf("app_dl.subtitle override missing:\n%s", got)
	}
	if !strings.Contains(got, "立即下载") {
		t.Errorf("app_dl.btn override missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts the heading/subtitle/button/URL values are
// context-escaped and unsafe markup never survives.
func TestRenderEscapesContent(t *testing.T) {
	const evil = `<script>alert("x")</script> & 详情`
	got := render(t, Page{
		SiteName:    "看剧站",
		Heading:     evil,
		Subtitle:    `<img src=x onerror=alert(1)>`,
		ButtonLabel: `<b>下载</b>`,
		AndroidURL:  "https://example.test/app.apk?a=1&b=2",
		Canonical:   "https://example.test/download?a=1&b=2",
	})

	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in heading was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped heading missing:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("raw markup in subtitle was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped subtitle missing:\n%s", got)
	}
	if strings.Contains(got, "<b>下载</b>") {
		t.Errorf("raw markup in button label was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;b&gt;下载&lt;/b&gt;") {
		t.Errorf("escaped button label missing:\n%s", got)
	}
	// Ampersand escaping in URL attributes.
	if !strings.Contains(got, `href="https://example.test/app.apk?a=1&amp;b=2"`) {
		t.Errorf("ampersand in download URL not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/download?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
}

// TestRenderUnsafeURLNeutralized asserts html/template neutralizes unsafe URL
// schemes in URL-valued attributes instead of emitting them.
func TestRenderUnsafeURLNeutralized(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		AndroidURL: "javascript:alert(1)",
		IOSURL:     "data:text/html,<script>alert(1)</script>",
		Canonical:  "javascript:alert(1)",
	})

	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe download URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe download URL not neutralized:\n%s", got)
	}
	if strings.Contains(got, `href="data:`) {
		t.Errorf("data: URL emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, `<link rel="canonical" href="javascript:`) {
		t.Errorf("unsafe canonical URL emitted verbatim:\n%s", got)
	}
}

// TestRenderErrorState asserts the whole-page error state renders with
// role=alert, escapes the message, and suppresses the download content.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Error:      "下载数据加载失败 <重试>",
		AndroidURL: "https://example.test/app.apk",
	})

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must be announced with role=alert:\n%s", got)
	}
	if !strings.Contains(got, "下载数据加载失败 &lt;重试&gt;") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<重试>") {
		t.Errorf("raw markup in the error message was not escaped:\n%s", got)
	}
	// The normal download content is suppressed.
	if strings.Contains(got, `class="k-dl__grid"`) {
		t.Errorf("error state must suppress the download grid:\n%s", got)
	}
	if strings.Contains(got, `class="k-dl__tips"`) {
		t.Errorf("error state must suppress the tips section:\n%s", got)
	}
	if strings.Contains(got, `<p class="k-dl__sub">`) {
		t.Errorf("error state must suppress the subtitle:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderBannerAd asserts the banner1 ad slot renders server-side with the
// data-k-theme-ads hook, is capped at one row (v11 limit: 1), and escapes ad
// data.
func TestRenderBannerAd(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		AndroidURL: "https://example.test/app.apk",
		BannerAds: []AdItem{
			{URL: "https://ad.test/1", Label: "横幅广告", Image: "https://ad.test/1.jpg"},
			{URL: "https://ad.test/2", Label: "第二横幅", Image: "https://ad.test/2.jpg"},
		},
	})

	if !strings.Contains(got, `<aside class="k-ads-banner1" data-k-theme-ads="banner1" aria-label="广告">`) {
		t.Errorf("banner ad hook missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-ads-banner1__item"`); n != 1 {
		t.Errorf("banner ad count = %d, want 1 (v11 limit: 1):\n%s", n, got)
	}
	if !strings.Contains(got, `href="https://ad.test/1" target="_blank" rel="nofollow noopener"`) {
		t.Errorf("banner ad link missing:\n%s", got)
	}
	if !strings.Contains(got, `title="横幅广告"`) {
		t.Errorf("banner ad title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://ad.test/1.jpg"`) {
		t.Errorf("banner ad image missing:\n%s", got)
	}
	if strings.Contains(got, "https://ad.test/2") {
		t.Errorf("banner ad must be capped at one row:\n%s", got)
	}

	// Escaping of a hostile ad label and URL.
	escaped := render(t, Page{
		SiteName:  "看剧站",
		BannerAds: []AdItem{{URL: "javascript:alert(1)", Label: `<img src=x>`, Image: "https://ad.test/x.jpg?a=1&b=2"}},
	})
	if strings.Contains(escaped, "javascript:") {
		t.Errorf("unsafe ad URL emitted verbatim:\n%s", escaped)
	}
	if strings.Contains(escaped, "<img src=x>") {
		t.Errorf("raw markup in ad label not escaped:\n%s", escaped)
	}
	if !strings.Contains(escaped, `src="https://ad.test/x.jpg?a=1&amp;b=2"`) {
		t.Errorf("ampersand in ad image URL not escaped:\n%s", escaped)
	}
}

// TestDocumentTitleFallback locks the <title> fallback chain.
func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "看剧站"}).DocumentTitle(); got != "应用下载 - 看剧站" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "应用下载" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "看剧站", Title: "显式标题"}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{NavTitle: "下载中心", SiteName: "看剧站"}).DocumentTitle(); got != "下载中心 - 看剧站" {
		t.Errorf("NavTitle must drive the title composition, got %q", got)
	}
	if got := (Page{}).NavTitleOr(); got != DefaultNavTitle {
		t.Errorf("empty NavTitleOr must default to %s, got %q", DefaultNavTitle, got)
	}
	if got := (Page{}).HeadingOr(); got != DefaultHeading {
		t.Errorf("empty HeadingOr must default to %s, got %q", DefaultHeading, got)
	}
	if got := (Page{}).SubtitleOr(); got != DefaultSubtitle {
		t.Errorf("empty SubtitleOr must default, got %q", got)
	}
	if got := (Page{}).ButtonOr(); got != DefaultButton {
		t.Errorf("empty ButtonOr must default to %s, got %q", DefaultButton, got)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("empty LangOr must default to %s, got %q", DefaultLang, got)
	}
	if got := (Page{}).ErrorOr(); got != DefaultErrorText {
		t.Errorf("empty ErrorOr must default to %s, got %q", DefaultErrorText, got)
	}
}

// TestPlatformPredicates locks the has/download/count predicates driving the
// grid rendering.
func TestPlatformPredicates(t *testing.T) {
	if got := (Page{AndroidURL: "a", IOSURL: "b"}); !got.HasDownload() || !got.HasBoth() || !got.HasAndroid() || !got.HasIOS() {
		t.Errorf("both-platform page predicates wrong: %+v", got)
	}
	if got := (Page{AndroidURL: "a"}); !got.HasDownload() || got.HasBoth() || !got.HasAndroid() || got.HasIOS() {
		t.Errorf("android-only page predicates wrong: %+v", got)
	}
	if got := (Page{}); got.HasDownload() || got.HasBoth() || got.HasAndroid() || got.HasIOS() {
		t.Errorf("empty page predicates wrong: %+v", got)
	}
	if got := (Page{BannerAds: []AdItem{{}, {}, {}}}).AdList(); len(got) != 1 {
		t.Errorf("AdList must cap at 1, got %d", len(got))
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the kanju download page, with round-trip preservation.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "应用下载 - 看剧站",
		NavTitle:    "应用下载",
		Heading:     "下载看剧 App",
		Subtitle:    "随时随地在手机上追剧。",
		ButtonLabel: "立即下载",
		Description: "合成描述",
		Keywords:    "看剧,下载",
		Canonical:   "https://example.test/download",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/download"}},
		AndroidURL:  "https://example.test/app.apk",
		IOSURL:      "https://example.test/app.ipa",
		BannerAds:   []AdItem{{URL: "https://ad.test/1", Label: "横幅广告", Image: "https://ad.test/1.jpg"}},
		Error:       "失败",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"title":"应用下载 - 看剧站"`,
		`"nav_title":"应用下载"`,
		`"heading":"下载看剧 App"`,
		`"subtitle":"随时随地在手机上追剧。"`,
		`"button_label":"立即下载"`,
		`"description":"合成描述"`,
		`"keywords":"看剧,下载"`,
		`"canonical":"https://example.test/download"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/download"}]`,
		`"android_url":"https://example.test/app.apk"`,
		`"ios_url":"https://example.test/app.ipa"`,
		`"banner_ads":[{"url":"https://ad.test/1","label":"横幅广告","image":"https://ad.test/1.jpg"}]`,
		`"error":"失败"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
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

// TestPageJSONOmittedWhenEmpty locks the omitempty wire behavior for the
// optional fields.
func TestPageJSONOmittedWhenEmpty(t *testing.T) {
	b, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	if got != "{}" {
		t.Errorf("empty page must serialize to {}, got: %s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("download.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/kanju/download/*.html.
func TestRenderTemplateName(t *testing.T) {
	if downloadTmpl.Name() != "download.html" {
		t.Errorf("template base name = %q, want %q", downloadTmpl.Name(), "download.html")
	}
	if downloadTmpl.Lookup("download.html") == nil {
		t.Errorf("Lookup(%q) is nil", "download.html")
	}
}
