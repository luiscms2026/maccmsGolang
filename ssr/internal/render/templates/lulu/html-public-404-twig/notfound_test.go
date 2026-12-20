package public404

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

// fullPage returns a populated 404 page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Title:       defaultNotFoundTitle, // "页面不存在"
		Description: "合成站点描述",
		Keywords:    "视频,电影",
		Canonical:   "https://example.test/404",
		Robots:      "noindex",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/404"},
			{Lang: "zh-Hant", Href: "/zh-Hant/404"},
		},
		Year: 2026,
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
	if !strings.Contains(got, `<h1 class="k-watch__title">正在读取影片</h1>`) {
		t.Errorf("watch heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-errbox" role="alert">`) {
		t.Errorf("error alert box missing (role=alert):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>页面不存在 - 噜噜视频</title>`) {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成站点描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="视频,电影">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/404">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/404">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/404">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}

	// v11 seo_meta.twig emits keywords before description.
	kw := strings.Index(got, `<meta name="keywords"`)
	ds := strings.Index(got, `<meta name="description"`)
	if kw < 0 || ds < 0 || kw > ds {
		t.Errorf("keywords meta must precede description meta (v11 seo_meta.twig order):\n%s", got)
	}
}

func TestRenderBodyCopy(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<p class="k-watch__sub">2026</p>`,
		`<a class="k-watch__back" href="/" aria-label="返回">`,
		`data-k-theme-toggle aria-label="切换主题"`,
		`data-k-open="feedback" aria-label="反馈"`,
		`<h2 class="k-errbox__title">服务器正在更新中</h2>`,
		`<p class="k-errbox__desc">影片信息暂时未准备好，请重新读取或稍后再试</p>`,
		`data-k-reload>重新读取</button>`,
		`aria-label="信息栏" data-k-tabs="3"`,
		`data-k-eps-tab aria-current="page"`,
		`讨论(0)`,
		`<div class="k-eps__title">选集</div>`,
		`<div class="k-rail-empty">暂无选集信息</div>`,
		`class="k-fab" data-k-open="feedback" aria-label="快捷操作" title="快捷操作"`,
		`<span>快捷操作</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("body copy missing %q:\n%s", want, got)
		}
	}
}

func TestRenderAdSlotEmptyState(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<section class="k-ads" aria-label="推广位">`) {
		t.Errorf("ad slot section missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>广告</span>`) {
		t.Errorf("ad slot ads_label missing:\n%s", got)
	}

	// The 404 default renders the 12 placeholder posters with the
	// (i % 8) + 1 numbering: 2,3,4,5,6,7,8,1,2,3,4,5.
	posters := []int{2, 3, 4, 5, 6, 7, 8, 1, 2, 3, 4, 5}
	for i, poster := range posters {
		n := i + 1
		if !strings.Contains(got, placeholderAssetBase+itoa(poster)+`.svg`) {
			t.Errorf("placeholder poster %d missing:\n%s", n, got)
		}
		if !strings.Contains(got, "推广位 "+itoa(n)) {
			t.Errorf("placeholder label %d missing:\n%s", n, got)
		}
	}
}

func TestRenderConfiguredAds(t *testing.T) {
	got := render(t, Page{
		Title: "页面不存在",
		Year:  2026,
		AdLinks: []AdLink{
			{URL: "https://ads.example/a", Image: "https://ads.example/a.jpg", Label: "推广A"},
			{URL: "", Image: "https://ads.example/b.jpg"},
		},
	})

	if !strings.Contains(got, `href="https://ads.example/a" rel="nofollow noopener" data-external-browser-link aria-label="推广A"`) {
		t.Errorf("configured ad link missing/wrong attributes:\n%s", got)
	}
	if !strings.Contains(got, `href="#" aria-label="推广位"`) {
		t.Errorf("ad link without URL must fall back to href=# and 推广位 label:\n%s", got)
	}
	if strings.Contains(got, "推广位 1") {
		t.Errorf("placeholder grid must not render when AdLinks is non-empty:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	// No Title → the v11 err_loading fallback "正在读取影片" (not the
	// web.page_not_found "页面不存在").
	if !strings.Contains(got, "<title>正在读取影片</title>") {
		t.Errorf("empty title fallback missing:\n%s", got)
	}
	// The body heading is always the fixed err_loading text, independent of
	// the document title.
	if !strings.Contains(got, "<h1 class=\"k-watch__title\">正在读取影片</h1>") {
		t.Errorf("empty body heading missing:\n%s", got)
	}
	// The empty page still renders the full error shell and placeholder grid.
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("empty page must keep the alert box:\n%s", got)
	}
	if !strings.Contains(got, `<section class="k-ads" aria-label="推广位">`) {
		t.Errorf("empty page must keep the ad slot:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderLangFallback locks the render-path <html lang> resolution. This is
// the regression test for the earlier P1: Render must NOT force Lang to
// DefaultLang, otherwise Page.DefaultLang (v11 site.default_lang) is masked and
// the three-level fallback collapses to a two-level one.
func TestRenderLangFallback(t *testing.T) {
	if got := render(t, Page{}); !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if got := render(t, Page{DefaultLang: "en"}); !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("DefaultLang must apply on the render path when Lang is empty:\n%s", got)
	}
	if got := render(t, Page{Lang: "ja", DefaultLang: "en"}); !strings.Contains(got, `<html lang="ja">`) {
		t.Errorf("active Lang must win over DefaultLang on the render path:\n%s", got)
	}
}

func TestRenderEscapesTitleAndSite(t *testing.T) {
	const evil = `<script>alert("x")</script> & 详情`
	got := render(t, Page{
		SiteName: "噜噜视频<script>",
		Title:    evil,
		Year:     2026,
	})

	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in Title/SiteName was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped Title missing:\n%s", got)
	}
	if !strings.Contains(got, "噜噜视频&lt;script&gt;") {
		t.Errorf("escaped SiteName missing:\n%s", got)
	}
}

func TestRenderEscapesAdLink(t *testing.T) {
	got := render(t, Page{
		Title: "页面不存在",
		AdLinks: []AdLink{
			{URL: "https://ads.example/a?x=1&y=2", Image: `https://ads.example/i.jpg?q="1"`, Label: `<img src=x>`},
		},
	})

	if strings.Contains(got, `<img src=x>`) {
		t.Errorf("raw markup in ad label was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="&lt;img src=x&gt;"`) {
		t.Errorf("escaped ad label missing:\n%s", got)
	}
	// Ampersand in URL and image attributes is escaped.
	if !strings.Contains(got, `href="https://ads.example/a?x=1&amp;y=2"`) {
		t.Errorf("ampersand in ad URL not escaped:\n%s", got)
	}
	// A double quote inside a URL-valued attribute (img src) is percent-encoded
	// by html/template's URL filter, not entity-encoded.
	if !strings.Contains(got, `src="https://ads.example/i.jpg?q=%221%22"`) {
		t.Errorf("double quote in ad image URL not URL-escaped:\n%s", got)
	}
}

func TestRenderUnsafeAdURLNeutralized(t *testing.T) {
	got := render(t, Page{
		Title: "页面不存在",
		AdLinks: []AdLink{
			{URL: "javascript:alert(1)", Image: "https://ads.example/a.jpg", Label: "A"},
		},
	})

	// html/template neutralizes unsafe URL schemes in URL-valued attributes.
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe ad URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, `href="#ZgotmplZ"`) {
		t.Errorf("unsafe ad URL not neutralized:\n%s", got)
	}
}

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "噜噜视频", Title: "页面不存在"}).DocumentTitle(); got != "页面不存在 - 噜噜视频" {
		t.Errorf("explicit title composition mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频"}).DocumentTitle(); got != "正在读取影片 - 噜噜视频" {
		t.Errorf("err_loading fallback composition mismatch, got %q", got)
	}
	if got := (Page{Title: "页面不存在"}).DocumentTitle(); got != "页面不存在" {
		t.Errorf("no-site title must not emit dangling dash, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "正在读取影片" {
		t.Errorf("bare fallback mismatch, got %q", got)
	}
}

func TestLangOr(t *testing.T) {
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("empty LangOr must default to %s, got %q", DefaultLang, got)
	}
	if got := (Page{Lang: "zh-Hant"}).LangOr(); got != "zh-Hant" {
		t.Errorf("explicit Lang must win, got %q", got)
	}
	if got := (Page{DefaultLang: "en"}).LangOr(); got != "en" {
		t.Errorf("DefaultLang must apply when Lang empty, got %q", got)
	}
	if got := (Page{Lang: "ja", DefaultLang: "en"}).LangOr(); got != "ja" {
		t.Errorf("Lang must win over DefaultLang, got %q", got)
	}
}

func TestYearOr(t *testing.T) {
	if got := (Page{Year: 2026}).YearOr(); got != "2026" {
		t.Errorf("explicit Year must win, got %q", got)
	}
	// Unset Year falls back to the current year (4 digits, >= 2025).
	got := (Page{}).YearOr()
	if len(got) != 4 {
		t.Errorf("unset Year must be a 4-digit year, got %q", got)
	}
}

func TestAdPlaceholdersNumbering(t *testing.T) {
	got := (Page{}).AdPlaceholders()
	if len(got) != adSlotPlaceholderCount {
		t.Fatalf("placeholder count = %d, want %d", len(got), adSlotPlaceholderCount)
	}
	posters := []int{2, 3, 4, 5, 6, 7, 8, 1, 2, 3, 4, 5}
	for i, p := range got {
		if p.N != i+1 {
			t.Errorf("placeholder[%d].N = %d, want %d", i, p.N, i+1)
		}
		wantSrc := placeholderAssetBase + itoa(posters[i]) + ".svg"
		if p.Src != wantSrc {
			t.Errorf("placeholder[%d].Src = %q, want %q", i, p.Src, wantSrc)
		}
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
		`"title":"页面不存在"`,
		`"description":"合成站点描述"`,
		`"keywords":"视频,电影"`,
		`"canonical":"https://example.test/404"`,
		`"robots":"noindex"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/404"},{"lang":"zh-Hant","href":"/zh-Hant/404"}]`,
		`"year":2026`,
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
	for _, key := range []string{`"site_name"`, `"title"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`, `"lang"`, `"default_lang"`, `"alternates"`, `"year"`, `"ad_links"`} {
		if strings.Contains(got, key) {
			t.Errorf("unset field %s must be omitted, got: %s", key, got)
		}
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("notfound.html"), the exact value the internal page API must
// return in page.Model.Template once the render embed glob includes
// templates/lulu/html-public-404-twig/*.html.
func TestRenderTemplateName(t *testing.T) {
	if notFoundTmpl.Name() != "notfound.html" {
		t.Errorf("template base name = %q, want %q", notFoundTmpl.Name(), "notfound.html")
	}
	if notFoundTmpl.Lookup("notfound.html") == nil {
		t.Errorf("Lookup(%q) is nil", "notfound.html")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
