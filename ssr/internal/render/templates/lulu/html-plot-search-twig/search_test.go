package plotsearch

import (
	"encoding/json"
	"errors"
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

// failWriter returns an error on the first write, so Render must surface the
// underlying template write error instead of swallowing it.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

// TestRenderPlotSearchNoJSFirstScreen asserts the lulu plot search first screen
// is a standalone HTML document whose title, SEO metadata (site fallback),
// canonical/robots/alternates, back bar and heading are served server-side,
// without any <script> dependency.
func TestRenderPlotSearchNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <剧情> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "剧情,分集",
		Canonical:   "https://example.test/plot/search",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "https://example.test/plot/search"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}

	const escaped = "合成 &lt;剧情&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情,分集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot/search">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/plot/search">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">剧情</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <剧情>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestDocumentTitle locks the lulu plot search title rule (v11 list.twig title
// block: "{page_title} - {_doc_site}" with no seo_seos override): "剧情 - site".
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "剧情", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "剧情", SiteName: "噜噜视频"}, "剧情 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "剧情 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "剧情"}, "剧情"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderPlotSearchNoSearchForm is the faithfulness counterexample: unlike
// the default theme, the lulu plot/search.twig extends the generic list shell
// and renders NO search form and NO keyword echo — the wd the controller
// passes only filters items server-side. The document must not contain a form,
// a search input or the keyword.
func TestRenderPlotSearchNoSearchForm(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "第一集"}},
	})

	for _, absent := range []string{"<form", "type=\"search\"", "name=\"wd\""} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu plot search must not render %q:\n%s", absent, got)
		}
	}
}

// TestRenderPlotSearchEscapesContent is the XSS counterexample: card names,
// badges, meta lines and unsafe URL schemes must be escaped/neutralized by
// html/template.
func TestRenderPlotSearchEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{ID: 1, Name: "<script>alert(1)</script>", Pic: "/pic/1.jpg", Remarks: "<b>已完结</b>"},
			{ID: 2, Name: "第二集 & 续集", Pic: "/pic/2.jpg?x=1&y=2"},
			{ID: 3, Name: "危险协议", Pic: "javascript:alert(1)", URL: "javascript:alert(1)"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/pic/2.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;b&gt;已完结&lt;/b&gt;") {
		t.Errorf("escaped badge text missing:\n%s", got)
	}
	if strings.Contains(got, "<b>已完结</b>") {
		t.Errorf("badge markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `class="k-lcard"`) {
		t.Errorf("lulu k-lcard class missing:\n%s", got)
	}
}

// TestRenderPlotSearchCardLinks locks the v11 content_card.twig href rule:
// resolved URL wins; otherwise /series/:id for series types, else
// url_play(id,1,1) = /play/{id}/1/1.html; a card with neither URL nor id is "#".
func TestRenderPlotSearchCardLinks(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		SeriesTypeIDs: []int64{9},
		Items: []Item{
			{ID: 1, Name: "普通剧情片"},
			{ID: 2, Name: "系列片", TypeID: 9},
			{ID: 3, Name: "带直链", URL: "/custom/3"},
			{Name: "无 id"},
		},
	})

	for _, want := range []string{
		`href="/play/1/1/1.html"`,
		`href="/series/2"`,
		`href="/custom/3"`,
		`href="#"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("card link %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPlotSearchCardMeta locks the v11 content_card.twig _sub fallback:
// sub/blurb wins (unless equal to the name), then "{year} · {area}", "{year}",
// "{area}" or empty.
func TestRenderPlotSearchCardMeta(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	got := render(t, p)
	if strings.Contains(got, `class="k-lcard__meta"`) {
		t.Errorf("meta line must be absent when all meta inputs are empty:\n%s", got)
	}

	got = render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{ID: 1, Name: "片名", Sub: "副标题"},
			{ID: 2, Name: "片名", Blurb: "简介"},
			{ID: 3, Name: "片名", Sub: "片名", Year: "2024", Area: "大陆"},
			{ID: 4, Name: "片名", Year: "2025"},
			{ID: 5, Name: "片名", Area: "香港"},
		},
	})
	for _, want := range []string{
		`class="k-lcard__meta">副标题</span>`,
		`class="k-lcard__meta">简介</span>`,
		`class="k-lcard__meta">2024 · 大陆</span>`,
		`class="k-lcard__meta">2025</span>`,
		`class="k-lcard__meta">香港</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("meta line %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPlotSearchCoverFallback locks the v11 content_card.twig cover rule:
// a "no pic" sentinel or empty pic renders the built-in poster-1.svg placeholder.
func TestRenderPlotSearchCoverFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{ID: 1, Name: "有图", Pic: "/pic/a.jpg"},
			{ID: 2, Name: "空图"},
			{ID: 3, Name: "哨兵", Pic: "nopic.jpg"},
			{ID: 4, Name: "库占位", Pic: "[db:xxx]"},
			{ID: 5, Name: "缩略图", Pic: "", PicThumb: "/thumb/5.jpg"},
		},
	})

	if !strings.Contains(got, `src="/pic/a.jpg"`) {
		t.Errorf("resolved poster missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/thumb/5.jpg"`) {
		t.Errorf("pic_thumb fallback missing:\n%s", got)
	}
	if n := strings.Count(got, `src="/theme/lulu/asset/images/placeholder/poster-1.svg"`); n != 3 {
		t.Errorf("expected 3 placeholder covers (empty/nopic/[db:), got %d:\n%s", n, got)
	}
}

// TestRenderPlotSearchEmptyState is the missing-data counterexample: a search
// with no items must render the server-side empty placeholder, still without
// JavaScript and without item rows or a pager.
func TestRenderPlotSearchEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render item cards:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderPlotSearchEmptyTextOverride locks the custom empty text winning
// over the default.
func TestRenderPlotSearchEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "没有找到相关剧情"})

	if !strings.Contains(got, "没有找到相关剧情") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderPlotSearchLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderPlotSearchLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Episode guides"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestRenderPlotSearchMetadataOmitted locks the v11 lulu plot search metadata
// shape: with no description/keywords/canonical/robots/alternates the
// corresponding tags are absent (the search stub sets no robots meta).
func TestRenderPlotSearchMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, absent := range []string{
		`name="description"`,
		`name="keywords"`,
		`rel="canonical"`,
		`name="robots"`,
		`rel="alternate"`,
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%s must be absent when the field is empty:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "<title>剧情 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestRenderPlotSearchPager locks the browse_pager composition: page links are
// plain "?page=N", the current page is marked active, and a single-page result
// renders no pager at all.
func TestRenderPlotSearchPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "剧情片"}},
		Pagination: Pagination{
			Page:       3,
			TotalPages: 8,
		},
	})

	if !strings.Contains(got, `class="lulu-browse__pager"`) {
		t.Errorf("pager nav missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page="3"`) || !strings.Contains(got, `data-total="8"`) {
		t.Errorf("pager data-page/data-total attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=2"`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=4"`) {
		t.Errorf("next link missing:\n%s", got)
	}
	// Windowed page numbers around the current page (page 3 of 8 → 1..5).
	for _, want := range []string{
		`href="?page=1"`,
		`href="?page=5"`,
		`class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">3</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pager %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `class="lulu-browse__pager-summary-cur">3</span>`) {
		t.Errorf("pager summary current page missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-summary-total">8</span>`) {
		t.Errorf("pager summary total missing:\n%s", got)
	}

	// First page renders a disabled prev button.
	first := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "剧情片"}},
		Pagination: Pagination{
			Page:       1,
			TotalPages: 8,
		},
	})
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("first page must render a disabled prev button:\n%s", first)
	}

	// Single-page result renders no pager navigation at all.
	single := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "剧情片"}},
		Pagination: Pagination{
			Page:       1,
			TotalPages: 1,
		},
	})
	if strings.Contains(single, "lulu-browse__pager") {
		t.Errorf("single-page result must not render a pager:\n%s", single)
	}
}

// TestRenderPlotSearchPagerClamps locks the v11 browse_pager clamp: an
// out-of-range page (page=7 of 3) clamps to the total and renders no negative
// window.
func TestRenderPlotSearchPagerClamps(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "剧情片"}},
		Pagination: Pagination{
			Page:       7,
			TotalPages: 3,
		},
	})

	if !strings.Contains(got, `data-page="3"`) {
		t.Errorf("out-of-range page must clamp to total:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
		t.Errorf("clamped last page must render a disabled next button:\n%s", got)
	}
}

// TestRenderPlotSearchErrorPropagation asserts Render surfaces template write
// errors (错误态: the SSR handler maps a non-nil error to the controlled 502
// error page; this slice must not swallow it).
func TestRenderPlotSearchErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "噜噜视频", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu plot search: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "剧情 - 噜噜视频",
		Description:   "示例描述",
		Keywords:      "剧情,分集",
		Canonical:     "/plot/search",
		Robots:        "noindex",
		Lang:          "zh-Hans",
		Alternates:    []Alternate{{Lang: "zh-Hans", Href: "/plot/search"}},
		PageTitle:     "剧情",
		EmptyText:     "暂无内容",
		SeriesTypeIDs: []int64{9},
		Items:         []Item{{ID: 1, Name: "剧情片", TypeID: 9}},
		Pagination:    Pagination{Page: 1, TotalPages: 2},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"canonical":"/plot/search"`,
		`"alternates":[{"lang":"zh-Hans","href":"/plot/search"}]`,
		`"page_title":"剧情"`,
		`"empty_text":"暂无内容"`,
		`"series_type_ids":[9]`,
		`"items":[{"id":1,"type_id":9,"name":"剧情片"`,
		`"pagination":{"page":1,"total_pages":2}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model marshals only the non-omittable Pagination value field
	// (encoding/json omitempty does not omit struct values), matching the
	// sibling lulu slices that also model Pagination as a value.
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{"pagination":{}}` {
		t.Errorf("minimal Page = %s, want {\"pagination\":{}}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-plot-search-twig/*.
func TestTemplateName(t *testing.T) {
	if searchTmpl.Lookup("search.html") == nil {
		t.Errorf("Lookup(search.html) is nil")
	}
}
