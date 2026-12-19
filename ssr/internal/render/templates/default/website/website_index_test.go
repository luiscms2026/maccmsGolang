package websiteindex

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

// TestRenderNoJSFirstScreen locks the default theme 网址导航列表页 document
// shell: a standalone HTML document whose title/keywords/description/canonical/
// robots are all served server-side, escaped, with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <网址> "标题" & 导航`,
		Keywords:    "网址导航,友情链接",
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/website",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}

	const escaped = "合成 &lt;网址&gt; &#34;标题&#34; &amp; 导航"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="网址导航,友情链接">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/website"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<网址>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderMetadataDefaults locks the v11 fallback chain: title/keywords/
// description each fall back to "网址首页" (theme_lang title_website_home), and
// the document title is the SEO title verbatim — no " - site.name" suffix.
func TestRenderMetadataDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, "<title>网址首页</title>") {
		t.Errorf("fallback <title> missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="网址首页">`) {
		t.Errorf("fallback keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="网址首页">`) {
		t.Errorf("fallback description meta missing:\n%s", got)
	}
	if strings.Contains(got, "网址首页 - 默认站") {
		t.Errorf("document title must not carry a site.name suffix (v11 block title is _wn only):\n%s", got)
	}
}

// TestRenderAlternates locks the hreflang alternates for every enabled language.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/website"},
			{Lang: "en", Href: "https://example.test/en/website"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/website">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/website">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderPCTable locks the v11 PC table: 最近更新/类型/标签/更新时间 column
// headers and one row per item (name linked via url_website, lang in the 类型
// column, area in the 标签 column, updated_at in the 更新时间 column), all
// server-side and escaped, without JavaScript.
func TestRenderPCTable(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Website{
			{ID: 1, Name: "示例站", Lang: "中文", Area: "中国大陆", UpdatedAt: "2026-01-02"},
			{ID: 2, Name: "外文 <站> & 导航", Lang: "英语", Area: "美国", UpdatedAt: "2025-12-31"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="ui-box ui-qire fn-clear show-pc" id="qire-lasted"`) {
		t.Errorf("PC table box missing:\n%s", got)
	}
	if !strings.Contains(got, `<ul class="lasted-list fn-clear website-list">`) {
		t.Errorf("PC table list missing:\n%s", got)
	}
	for _, col := range []string{"最近更新", "类型", "标签", "更新时间"} {
		if !strings.Contains(got, col) {
			t.Errorf("PC column header %q missing:\n%s", col, got)
		}
	}
	if !strings.Contains(got, `<a href="/website/1.html" title="示例站">示例站</a>`) {
		t.Errorf("website name link (url_website default) missing:\n%s", got)
	}
	if !strings.Contains(got, "外文 &lt;站&gt; &amp; 导航") {
		t.Errorf("escaped website name missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>中文</span>") {
		t.Errorf("lang value (类型 column) missing:\n%s", got)
	}
	if !strings.Contains(got, "<span>中国大陆</span>") {
		t.Errorf("area value (标签 column) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="table-body lasted-time fn-right">2026-01-02</div>`) {
		t.Errorf("updated_at date missing:\n%s", got)
	}
	if strings.Contains(got, "<站>") {
		t.Errorf("raw website name markup was not escaped:\n%s", got)
	}
}

// TestRenderMobileList locks the v11 show-mobile card list (网站名称/语言/地区/
// 更新时间 rows), server-side and escaped.
func TestRenderMobileList(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Website{
			{ID: 1, Name: "移动站", Lang: "中文", Area: "中国大陆", UpdatedAt: "2026-01-02"},
		},
	})

	if !strings.Contains(got, `<div class="show-mobile" id="qire-lasted">`) {
		t.Errorf("mobile list container missing:\n%s", got)
	}
	for _, row := range []string{"网站名称", "语言", "地区", "更新时间"} {
		if !strings.Contains(got, row) {
			t.Errorf("mobile row label %q missing:\n%s", row, got)
		}
	}
	if !strings.Contains(got, `<p class="left">网站名称</p>`) {
		t.Errorf("mobile 网站名称 label missing:\n%s", got)
	}
	if !strings.Contains(got, "移动站") {
		t.Errorf("mobile website name missing:\n%s", got)
	}
}

// TestRenderMobileNavAndBreadcrumb locks the mobile nav bar (网址导航模块首页)
// and the 网址导航 breadcrumb, with a plain "/" home link (no javascript:).
func TestRenderMobileNavAndBreadcrumb(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `class="m-nav"`) {
		t.Errorf("mobile nav missing:\n%s", got)
	}
	if !strings.Contains(got, "网址导航模块首页") {
		t.Errorf("mobile nav title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="breadcrumb"`) {
		t.Errorf("breadcrumb missing:\n%s", got)
	}
	if !strings.Contains(got, "网址导航") {
		t.Errorf("breadcrumb label missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("no-JS first screen must not emit javascript: links:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty placeholder (暂无内容~~)
// when there are no items: no table, no mobile list and no pager, and no
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<div class="no_list">`) {
		t.Errorf("empty placeholder container missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无内容~~") {
		t.Errorf("empty placeholder text missing:\n%s", got)
	}
	if strings.Contains(got, "website-list") {
		t.Errorf("no items must render no list rows:\n%s", got)
	}
	if strings.Contains(got, "mac-paging") {
		t.Errorf("no pagination data must render no pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPager locks the server-side pager (首页/上一页/下一页/尾页 + tips)
// rendered only when total_pages > 1, with disabled states on the first/last
// page and links built from Base + "?page=N".
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Base:       "/website",
		Page:       2,
		TotalPages: 5,
		Total:      90,
		Items:      []Website{{ID: 1, Name: "示例站"}},
	})

	if !strings.Contains(got, `<div class="mac-paging" aria-label="分页">`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website?page=1"`) {
		t.Errorf("首页 link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website?page=1"`) || !strings.Contains(got, "上一页") {
		t.Errorf("上一页 link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website?page=3"`) || !strings.Contains(got, "下一页") {
		t.Errorf("下一页 link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website?page=5"`) || !strings.Contains(got, "尾页") {
		t.Errorf("尾页 link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 2 页 / 共 5 页") {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderPagerClamping locks the first/last page disabled states and the
// page-number clamping (v11 page_prev/page_next).
func TestRenderPagerClamping(t *testing.T) {
	first := render(t, Page{SiteName: "默认站", Page: 1, TotalPages: 3, Items: []Website{{ID: 1, Name: "示例站"}}})
	if !strings.Contains(first, `href="/website?page=1" class="btns_disad"`) {
		t.Errorf("首页 must be disabled on the first page:\n%s", first)
	}
	if strings.Contains(first, `href="/website?page=0"`) {
		t.Errorf("上一页 must clamp to 1, not 0:\n%s", first)
	}

	last := render(t, Page{SiteName: "默认站", Page: 3, TotalPages: 3, Items: []Website{{ID: 1, Name: "示例站"}}})
	if !strings.Contains(last, `href="/website?page=3" class="btns_disad"`) {
		t.Errorf("尾页 must be disabled on the last page:\n%s", last)
	}
	if strings.Contains(last, `href="/website?page=4"`) {
		t.Errorf("下一页 must clamp to the last page, not exceed it:\n%s", last)
	}
}

// TestRenderPagerAbsent locks: a page with total_pages <= 1 renders no pager.
func TestRenderPagerAbsent(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Page: 1, TotalPages: 1, Items: []Website{{ID: 1, Name: "示例站"}}})
	if strings.Contains(got, "mac-paging") {
		t.Errorf("total_pages=1 must not render a pager:\n%s", got)
	}
}

// TestRenderLinkEscaping locks contextual escaping: ampersands in hrefs are
// escaped, and unsafe URL schemes are neutralized by html/template (never
// emitted as javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/website?a=1&b=2",
		Items: []Website{
			{ID: 1, Name: "带参数", Href: "/website/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/website?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/website/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("index.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/default/website/*.
func TestRenderTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestPageHelpers locks the model helper contract.
func TestPageHelpers(t *testing.T) {
	if got := (Page{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr() = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{Title: "自定"}).TitleOr(); got != "自定" {
		t.Errorf("TitleOr() = %q, want 自定", got)
	}
	if got := (Page{}).KeywordsOr(); got != DefaultTitle {
		t.Errorf("KeywordsOr() = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{}).DescriptionOr(); got != DefaultTitle {
		t.Errorf("DescriptionOr() = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{Title: "网址列表"}).DocumentTitle(); got != "网址列表" {
		t.Errorf("DocumentTitle() = %q, want 网址列表 (no site suffix)", got)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr() = %q, want %q", got, DefaultLang)
	}
	if got := (Page{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr() = %q, want %q", got, DefaultEmptyText)
	}
	if got := (Page{}).PageURL(3); got != "/website?page=3" {
		t.Errorf("PageURL(3) = %q, want /website?page=3", got)
	}
	if got := (Page{Base: "/en/website"}).PageURL(2); got != "/en/website?page=2" {
		t.Errorf("PageURL(2) with Base = %q, want /en/website?page=2", got)
	}
	if got := (Page{Page: 0}).CurrentPage(); got != 1 {
		t.Errorf("CurrentPage() = %d, want 1", got)
	}
	if !(Page{TotalPages: 5}).HasPager() {
		t.Errorf("HasPager() = false, want true for total_pages=5")
	}
	if (Page{TotalPages: 1}).HasPager() {
		t.Errorf("HasPager() = true, want false for total_pages=1")
	}
	if got := (Page{Page: 2}).PrevPage(); got != 1 {
		t.Errorf("PrevPage() = %d, want 1", got)
	}
	if got := (Page{Page: 2, TotalPages: 5}).NextPage(); got != 3 {
		t.Errorf("NextPage() = %d, want 3", got)
	}
	if got := (Page{Page: 5, TotalPages: 5}).NextPage(); got != 5 {
		t.Errorf("NextPage() = %d, want 5 (clamped)", got)
	}
}

// TestWebsiteURL locks the website detail-link fallback chain.
func TestWebsiteURL(t *testing.T) {
	cases := []struct {
		name string
		w    Website
		want string
	}{
		{"explicit", Website{ID: 1, Href: "/website/custom/1.html"}, "/website/custom/1.html"},
		{"default", Website{ID: 42}, "/website/42.html"},
		{"no-id", Website{}, "#"},
	}
	for _, tc := range cases {
		if got := tc.w.URL(); got != tc.want {
			t.Errorf("URL() (%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := DefaultWebsiteURL(42); got != "/website/42.html" {
		t.Errorf("DefaultWebsiteURL(42) = %q, want /website/42.html", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the website list must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "网址首页",
		Keywords:    "网址导航,友情链接",
		Description: "网址导航列表页",
		Canonical:   "https://example.test/website",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "https://example.test/website"}},
		Base:        "/website",
		Page:        2,
		TotalPages:  5,
		Total:       90,
		PerPage:     20,
		Items: []Website{
			{ID: 1, Name: "示例站", Lang: "中文", Area: "中国大陆", UpdatedAt: "2026-01-02", Href: "/website/1.html"},
		},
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
}
