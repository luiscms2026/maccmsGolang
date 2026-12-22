package plot_detail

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

// fullPage returns a populated plot detail page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "看剧站",
		Title:       "三体 - 看剧站",
		Description: "合成描述",
		Keywords:    "三体,分集剧情",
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
			Pic:     "https://example.test/vod/1.jpg",
			Classes: []string{"科幻", "悬疑"},
			Year:    "2023",
			Area:    "内地",
			Remarks: "更新至30集",
			Blurb:   "电视剧《三体》改编自刘慈欣同名小说。",
			Content: "剧情介绍正文",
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
	if !strings.Contains(got, `<h1 class="k-detail__title">三体</h1>`) {
		t.Errorf("vod name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">剧情详情</span>`) {
		t.Errorf("title-bar text missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/plot" aria-label="返回">`) {
		t.Errorf("back link to /plot with aria-label 返回 missing:\n%s", got)
	}
	// The kanju plot detail page is a generic detail card, not the default
	// theme's episode list: it must not render a plot list or a related grid.
	if strings.Contains(got, "plot-list") || strings.Contains(got, "plot-item") {
		t.Errorf("kanju plot detail must not render the episode list:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("kanju plot detail must not render a related grid (no `related` passed by Plot::show):\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>三体 - 看剧站</title>") {
		t.Errorf("title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="三体,分集剧情">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot/1">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/plot/1">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}

	// The kanju seo_meta.twig emits only keywords + description; it does not
	// emit Open Graph / Twitter cards (that is a lulu-only divergence), so the
	// kanju plot detail must not leak social meta.
	for _, forbidden := range []string{"og:type", "og:title", "og:image", "twitter:card", "twitter:title"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("kanju plot detail must not emit %q:\n%s", forbidden, got)
		}
	}
}

func TestRenderCoverRatioStyle(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Vod: Vod{Name: "三体"}, CoverW: 2, CoverH: 3})
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("cover aspect-ratio style missing:\n%s", got)
	}

	zero := render(t, Page{SiteName: "看剧站", Vod: Vod{Name: "三体"}})
	if strings.Contains(zero, "aspect-ratio") {
		t.Errorf("zero cover dimensions must not render a cover style:\n%s", zero)
	}
	partial := render(t, Page{SiteName: "看剧站", Vod: Vod{Name: "三体"}, CoverW: 2})
	if strings.Contains(partial, "aspect-ratio") {
		t.Errorf("a single cover dimension must not render a cover style:\n%s", partial)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	const evil = `合成 <影片> "标题" & 详情`
	got := render(t, Page{
		SiteName: "看剧站",
		Vod: Vod{
			Name:    evil,
			Content: "剧情 <b>危险</b>",
			Blurb:   "简介 & <i>斜体</i>",
			Remarks: "备注 <u>下划线</u>",
			Classes: []string{"<危险>", "A&B"},
			Year:    "2023",
			Area:    "<内地>",
		},
	})

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped+"</h1>") {
		t.Errorf("escaped vod name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw markup in name was not escaped:\n%s", got)
	}
	// content is escaped text (documented divergence from v11 |raw).
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("content markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "剧情 &lt;b&gt;危险&lt;/b&gt;") {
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
	if strings.Contains(got, "<内地>") {
		t.Errorf("meta area markup was not escaped:\n%s", got)
	}
	// year·area meta line is rendered with the · separator.
	if !strings.Contains(got, `2023 · &lt;内地&gt;`) {
		t.Errorf("year·area meta line missing or malformed:\n%s", got)
	}
}

func TestRenderCanonicalEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Vod:       Vod{Name: "三体"},
		Canonical: "https://example.test/plot/1?a=1&b=2",
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot/1?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>剧情详情</title>") {
		t.Errorf("empty vod title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">剧情详情</h1>") {
		t.Errorf("empty vod h1 fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("empty poster placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-detail__tags") {
		t.Errorf("tagless vod must not render the tags block:\n%s", got)
	}
	if strings.Contains(got, "k-detail__sub") {
		t.Errorf("empty meta/blurb must not render a sub line:\n%s", got)
	}
	if strings.Contains(got, "k-detail__content") {
		t.Errorf("empty content must not render a content block:\n%s", got)
	}
	if strings.Contains(got, "k-sec") || strings.Contains(got, "k-grid") {
		t.Errorf("plot detail must never render the related grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderTagsTruncated(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Vod: Vod{
			Name:    "三体",
			Classes: []string{"动作", "冒险", "科幻", "悬疑", "犯罪", "武侠", "喜剧", "爱情"},
		},
	})

	if n := countSubstr(got, `<span>`); n != 6 {
		t.Errorf("rendered tag count = %d, want 6 (v11 slice(0,6)):\n%s", n, got)
	}
	if strings.Contains(got, "喜剧") || strings.Contains(got, "爱情") {
		t.Errorf("tags beyond the first 6 must not render:\n%s", got)
	}
}

func TestVodTagSources(t *testing.T) {
	// Classes win over Class, matching the Twig `classes|length` guard.
	if got := (Vod{Classes: []string{"甲"}, Class: "乙,丙"}).Tags(); !reflect.DeepEqual(got, []string{"甲"}) {
		t.Errorf("Classes must win over Class, got %v", got)
	}
	// Class is split verbatim (no trim), matching Twig split(',').
	if got := (Vod{Class: "科幻, 悬疑"}).Tags(); !reflect.DeepEqual(got, []string{"科幻", " 悬疑"}) {
		t.Errorf("Class split mismatch, got %v", got)
	}
	if got := (Vod{}).Tags(); got != nil {
		t.Errorf("empty tags must be nil, got %v", got)
	}
}

func TestVodMetaAndSub(t *testing.T) {
	if got := (Vod{Year: "2023", Area: "内地"}).Meta(); got != "2023 · 内地" {
		t.Errorf("Meta() = %q, want %q", got, "2023 · 内地")
	}
	// "0"/empty year and area are filtered out (v11 _meta filter).
	if got := (Vod{Year: "0", Area: ""}).Meta(); got != "" {
		t.Errorf("Meta() with filtered year/area = %q, want %q", got, "")
	}
	if got := (Vod{Blurb: "简介", Sub: "副"}).Subtext(); got != "简介" {
		t.Errorf("Subtext() blurb must win, got %q", got)
	}
	if got := (Vod{Sub: "副"}).Subtext(); got != "副" {
		t.Errorf("Subtext() fallback mismatch, got %q", got)
	}
}

func TestVodPosterFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Vod: Vod{
			Name:     "有主图",
			Pic:      "https://example.test/vod/1.jpg?x=1&y=2",
			PicThumb: "https://example.test/vod/1_t.jpg",
		},
	})
	if !strings.Contains(got, `src="https://example.test/vod/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}

	thumb := render(t, Page{SiteName: "看剧站", Vod: Vod{Name: "缩略图", PicThumb: "https://example.test/vod/2_t.jpg"}})
	if !strings.Contains(thumb, `src="https://example.test/vod/2_t.jpg"`) {
		t.Errorf("pic_thumb fallback missing:\n%s", thumb)
	}
}

func TestDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "看剧站", Vod: Vod{Name: "三体"}}).DocumentTitle(); got != "三体 - 看剧站" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{Vod: Vod{Name: "三体"}}).DocumentTitle(); got != "三体" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocumentTitle(); got != "剧情详情" {
		t.Errorf("empty vod fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "看剧站", Title: "显式标题", Vod: Vod{Name: "三体"}}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{}).BarTitle(); got != "剧情详情" {
		t.Errorf("empty BarTitle must default to 剧情详情, got %q", got)
	}
	if got := (Page{PageTitle: "自定义"}).BarTitle(); got != "自定义" {
		t.Errorf("explicit PageTitle must win, got %q", got)
	}
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("empty Lang must default to zh-Hans, got %q", got)
	}
	if got := (Page{Lang: "zh-Hant"}).LangOr(); got != "zh-Hant" {
		t.Errorf("explicit Lang must win, got %q", got)
	}
	if got := (Page{}).BackHref(); got != "/plot" {
		t.Errorf("BackHref must be /plot, got %q", got)
	}
	if got := (Page{}).BackLabel(); got != "返回" {
		t.Errorf("BackLabel must be 返回, got %q", got)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"title":"三体 - 看剧站"`,
		`"description":"合成描述"`,
		`"keywords":"三体,分集剧情"`,
		`"canonical":"https://example.test/plot/1"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"alternates":[{"lang":"zh-Hans","href":"/plot/1"},{"lang":"zh-Hant","href":"/zh-Hant/plot/1"}]`,
		`"page_title":"剧情详情"`,
		`"cover_w":2`,
		`"cover_h":3`,
		`"vod":{"id":1,"type_id":8,"name":"三体","pic":"https://example.test/vod/1.jpg","classes":["科幻","悬疑"],"year":"2023","area":"内地","remarks":"更新至30集","blurb":"电视剧《三体》改编自刘慈欣同名小说。","content":"剧情介绍正文"}`,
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
	p := Page{Vod: Vod{Name: "三体"}}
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
	// vod.id is always present (v11 vod.id has no omitempty); only the name
	// is populated.
	if !strings.Contains(got, `"vod":{"id":0,"name":"三体"}`) {
		t.Errorf("vod field must be present, got: %s", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("detail.html"), the exact value the internal page API must return
// in page.Model.Template once the render embed glob includes
// templates/kanju/plot_detail/*.html.
func TestTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
