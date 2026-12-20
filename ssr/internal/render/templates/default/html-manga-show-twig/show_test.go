package mangashow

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

// TestRenderShowNoJSFirstScreen locks the default theme 全站漫画筛选列表
// document shell: a standalone HTML document whose title/canonical are served
// server-side, escaped, with no <script> dependency.
func TestRenderShowNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <漫画> "标题" & 详情`,
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/manga/show",
		Robots:      "index,follow",
		Pager:       Pager{Page: 1, TotalPages: 3, Total: 42, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "示例漫画", URL: "/manga/1.html", Pic: "/pic/1.jpg", Remarks: "连载中", Sub: "副标题"},
		},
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

	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mid="12"`) || !strings.Contains(got, `data-type-id="0"`) {
		t.Errorf("virtual manga channel (mid=12, type id=0) markers missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderShowTitleFallback asserts the v11 `漫画 - site.name` document title
// fallback, the `第N页` suffix for page > 1 and the bare fallback.
func TestRenderShowTitleFallback(t *testing.T) {
	withSite := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 1}})
	if !strings.Contains(withSite, "<title>漫画 - 默认站</title>") {
		t.Errorf("fallback title = %q, want %q", withSite, "漫画 - 默认站")
	}

	pageN := render(t, Page{SiteName: "默认站", Pager: Pager{Page: 2}})
	if !strings.Contains(pageN, "<title>漫画 - 第2页 - 默认站</title>") {
		t.Errorf("page-2 fallback title = %q, want %q", pageN, "漫画 - 第2页 - 默认站")
	}

	bare := render(t, Page{})
	if !strings.Contains(bare, "<title>漫画</title>") {
		t.Errorf("bare fallback title = %q, want %q", bare, "漫画")
	}
}

// TestRenderShowLangVariant locks the language-prefixed route (/:lang/manga/show):
// the <html lang> resolves through Lang → DefaultLang → zh-Hans, the
// data-lang-routed marker renders only when an active lang is present, the
// canonical is the language-prefixed URL and the hreflang alternates render with
// escaped hrefs — all without JavaScript.
func TestRenderShowLangVariant(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Lang:        "en",
		DefaultLang: "zh-Hans",
		Canonical:   "https://example.test/en/manga/show",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/manga/show"},
			{Lang: "en", Href: "https://example.test/en/manga/show"},
			{Lang: "ja", Href: "https://example.test/ja/manga/show?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-prefixed <html lang> or data-lang-routed marker missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/en/manga/show"`) {
		t.Errorf("lang-prefixed canonical missing:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="alternate" hreflang="zh-Hans" href="https://example.test/manga/show">`,
		`<link rel="alternate" hreflang="en" href="https://example.test/en/manga/show">`,
		`<link rel="alternate" hreflang="ja" href="https://example.test/ja/manga/show?x=1&amp;y=2">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("alternate missing:\n  want: %s\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("lang-prefixed first screen must not depend on JavaScript:\n%s", got)
	}

	withDefault := render(t, Page{SiteName: "默认站", DefaultLang: "zh-Hans"})
	if !strings.Contains(withDefault, `<html lang="zh-Hans">`) {
		t.Errorf("DefaultLang fallback missing:\n%s", withDefault)
	}
	if strings.Contains(withDefault, `data-lang-routed`) {
		t.Errorf("data-lang-routed must be absent without an active lang:\n%s", withDefault)
	}
}

// TestRenderShowGrid asserts the server-rendered manga grid: vod_box cards with
// the escaped title link, the cover image, the remarks badge and the
// sub→remarks→暂无 subtitle fallback, without JavaScript.
func TestRenderShowGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 1, TotalPages: 1, Total: 3, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "热血 <一> 号", URL: "/manga/1.html", Pic: "/pic/1.jpg", Remarks: "连载中", Sub: "副标题"},
			{Title: "二号", URL: "/manga/2.html", Remarks: "完结"},
			{Title: "三号", URL: "/manga/3.html"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist mac-catalog-show__grid vod-show-grid"`) {
		t.Errorf("manga grid missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vodlist_item vod-show-item"`) {
		t.Errorf("grid item missing:\n%s", got)
	}
	if !strings.Contains(got, "热血 &lt;一&gt; 号") {
		t.Errorf("escaped grid title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="pic_text">连载中</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "<p class=\"vodlist_sub vod-show_sub\">副标题</p>") {
		t.Errorf("sub subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, "<p class=\"vodlist_sub vod-show_sub\">完结</p>") {
		t.Errorf("remarks-as-subtitle fallback missing:\n%s", got)
	}
	if !strings.Contains(got, "<p class=\"vodlist_sub vod-show_sub\">暂无</p>") {
		t.Errorf("暂无 subtitle fallback missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("raw grid title markup was not escaped:\n%s", got)
	}
}

// TestRenderShowSortAndTotal asserts the sort entry points and the 共有 count
// with the 部漫画 unit render server-side with the channel base path.
func TestRenderShowSortAndTotal(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 1, TotalPages: 5, Total: 120, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "一", URL: "/manga/1.html"},
		},
	})

	for _, want := range []string{
		`href="/manga/show?order=time">最新</a>`,
		`href="/manga/show?order=hits">人气</a>`,
		`href="/manga/show?order=score">评分</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sort link missing:\n  want: %s\n%s", want, got)
		}
	}
	if !strings.Contains(got, `<span class="sx_total">共有 <em class="mac_total">120</em> 部漫画</span>`) {
		t.Errorf("total count / 部漫画 unit missing:\n%s", got)
	}
}

// TestRenderShowPager asserts the no-JS pager renders the first/prev/page
// window/next/last links with the channel base path and the active marker.
func TestRenderShowPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 3, TotalPages: 5, Total: 120, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "一", URL: "/manga/1.html"},
		},
	})

	if !strings.Contains(got, `<nav class="mac-paging" aria-label="分页">`) {
		t.Errorf("pager nav missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/show?page=1"`) {
		t.Errorf("first page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/show?page=2"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/show?page=4"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/show?page=5"`) {
		t.Errorf("last page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="active"><a href="/manga/show?page=3">3</a></li>`) {
		t.Errorf("active page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="page_tips">第 3 / 共 5 页</div>`) {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderShowEmptyState asserts the server-rendered empty placeholder appears
// when there are no items and no error, with the list absent and no JavaScript
// dependency.
func TestRenderShowEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<div class="mac-catalog-show__empty">`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="nodata-txt">暂无内容~~</p>`) {
		t.Errorf("empty placeholder text missing:\n%s", got)
	}
	if strings.Contains(got, `class="vodlist"`) {
		t.Errorf("item grid must be absent without items:\n%s", got)
	}
	if strings.Contains(got, `class="mac-catalog-show__error"`) {
		t.Errorf("error block must be absent without an error:\n%s", got)
	}
	if strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager must be absent for an empty single page:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderShowErrorState asserts the server error block renders with role=alert,
// the escaped message, and the list/pager suppressed.
func TestRenderShowErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Error:    "上游 <服务> 暂时不可用 & 请重试",
		Pager:    Pager{Page: 1, TotalPages: 3, Total: 120, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "不应渲染", URL: "/manga/1.html"},
		},
	})

	if !strings.Contains(got, `<div class="mac-catalog-show__error" role="alert">`) {
		t.Errorf("error block missing:\n%s", got)
	}
	if !strings.Contains(got, "上游 &lt;服务&gt; 暂时不可用 &amp; 请重试") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "<服务>") {
		t.Errorf("raw error markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, `class="vodlist"`) {
		t.Errorf("item grid must be suppressed on error:\n%s", got)
	}
	if strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("pager must be suppressed on error:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderShowLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as javascript:).
func TestRenderShowLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/manga/show?a=1&b=2",
		Pager:     Pager{Page: 1, TotalPages: 2, Total: 1, Base: "/manga/show"},
		Items: []MangaItem{
			{Title: "危险项", URL: "javascript:alert(1)", Pic: "javascript:alert(1)"},
			{Title: "带参项", URL: "/manga/1.html?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/manga/show?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in href:\n%s", got)
	}
	if strings.Contains(got, `src="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in img src:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderShowTemplateName locks the lookup name: ParseFS names the template
// by its base name ("show.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/default/html-manga-show-twig/*.
func TestRenderShowTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for /manga/show must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "漫画 - 默认站",
		Keywords:    "漫画,热血",
		Description: "示例描述",
		Canonical:   "https://example.test/manga/show",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/manga/show"},
			{Lang: "en", Href: "https://example.test/en/manga/show"},
		},
		Items: []MangaItem{
			{ID: 1, Title: "示例", URL: "/manga/1.html", Pic: "/pic/1.jpg", Remarks: "完结", Sub: "简介"},
		},
		Pager: Pager{Page: 2, TotalPages: 5, Total: 120, Base: "/manga/show"},
		Error: "上游不可用",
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

// TestRenderShowPagerLastGapBoundary locks the v11 trailing-ellipsis rule:
// the explicit last-page link renders when cur+2 < total, but the ellipsis
// before it renders only when cur+2 < total-1 (an adjacent last page emits no
// ellipsis).
func TestRenderShowPagerLastGapBoundary(t *testing.T) {
	adjacent := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 2, TotalPages: 5, Total: 120, Base: "/manga/show"},
		Items:    []MangaItem{{Title: "一", URL: "/manga/1.html"}},
	})
	if !strings.Contains(adjacent, `href="/manga/show?page=5"`) {
		t.Errorf("explicit last-page link missing when cur+2 == total-1:\n%s", adjacent)
	}
	if strings.Contains(adjacent, "...") {
		t.Errorf("adjacent last page must not emit a trailing ellipsis (cur+2 == total-1):\n%s", adjacent)
	}

	gapped := render(t, Page{
		SiteName: "默认站",
		Pager:    Pager{Page: 1, TotalPages: 8, Total: 200, Base: "/manga/show"},
		Items:    []MangaItem{{Title: "一", URL: "/manga/1.html"}},
	})
	if !strings.Contains(gapped, `class="btns_disad">...</span>`) {
		t.Errorf("trailing ellipsis missing when cur+2 < total-1:\n%s", gapped)
	}
	if !strings.Contains(gapped, `href="/manga/show?page=8"`) {
		t.Errorf("explicit last-page link missing when cur+2 < total-1:\n%s", gapped)
	}
}

// TestPagerHelpers locks the pager window and gap calculations.
func TestPagerHelpers(t *testing.T) {
	p := Pager{Page: 5, TotalPages: 10, Total: 250, Base: "/manga/show"}
	if !p.HasPages() {
		t.Errorf("HasPages() = false, want true")
	}
	if p.PrevPage() != 4 || p.NextPage() != 6 {
		t.Errorf("PrevPage/NextPage = %d/%d, want 4/6", p.PrevPage(), p.NextPage())
	}
	if !p.ShowFirstGap() || !p.ShowLastGap() {
		t.Errorf("ShowFirstGap/ShowLastGap = %v/%v, want true/true", p.ShowFirstGap(), p.ShowLastGap())
	}
	if !p.ShowLastPage() {
		t.Errorf("ShowLastPage() = false, want true")
	}
	got := p.Pages()
	want := []int{3, 4, 5, 6, 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Pages() = %v, want %v", got, want)
	}

	// cur+2 == total-1: the explicit last page is adjacent, no ellipsis.
	adj := Pager{Page: 2, TotalPages: 5, Total: 120, Base: "/manga/show"}
	if !adj.ShowLastPage() {
		t.Errorf("ShowLastPage(adjacent) = false, want true")
	}
	if adj.ShowLastGap() {
		t.Errorf("ShowLastGap(adjacent) = true, want false (cur+2 == total-1)")
	}

	single := Pager{Page: 1, TotalPages: 1, Total: 1, Base: "/manga/show"}
	if single.HasPages() {
		t.Errorf("single page must not render a pager")
	}
	if single.PrevPage() != 1 || single.NextPage() != 1 {
		t.Errorf("single-page PrevPage/NextPage must clamp to 1")
	}
}

// TestMangaItemShowSub locks the vod_box subtitle fallback chain
// (sub → remarks → 暂无).
func TestMangaItemShowSub(t *testing.T) {
	cases := []struct {
		name string
		item MangaItem
		want string
	}{
		{"sub", MangaItem{Sub: "副标题", Remarks: "完结"}, "副标题"},
		{"remarks", MangaItem{Remarks: "完结"}, "完结"},
		{"fallback", MangaItem{}, "暂无"},
	}
	for _, tc := range cases {
		if got := tc.item.ShowSub(); got != tc.want {
			t.Errorf("ShowSub(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}
