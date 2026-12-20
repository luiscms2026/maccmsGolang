package plotindex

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

// TestRenderPlotIndexNoJSFirstScreen asserts the lulu plot list first screen is
// a standalone HTML document whose title, SEO metadata (maccms.seo.plot 出厂
// 值), referrer/theme-color, canonical/robots/alternates, back bar, heading
// and card grid are served server-side, without any <script> dependency.
func TestRenderPlotIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <剧情> "标题" & 详情`,
		Description: "提供最新的剧情信息",
		Keywords:    "剧情连载,剧情更新",
		Canonical:   "https://example.test/plot",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "https://example.test/plot"}},
		Items:       []Item{{ID: 1, Name: "第一集", URL: "/play/1/1/1.html", Pic: "/p/1.jpg", Remarks: "更新"}},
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
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/plot">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back bar link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">剧情</h1>`) {
		t.Errorf("page heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-grid" data-k-inf-target>`) {
		t.Errorf("card grid missing:\n%s", got)
	}
	if strings.Contains(got, "合成 <剧情>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestDocumentTitle locks the lulu plot list title rule (v11 list.twig title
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

// TestRenderPlotIndexNoFilterChips is a faithfulness assertion: the lulu
// plot/index.twig extends the generic list shell with module='plot', so it
// must render NO vod type/year filter chips (those require module == 'vod').
func TestRenderPlotIndexNoFilterChips(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "第一集"}},
	})

	for _, absent := range []string{"k-chips", "data-k-filter", "data-k-infinite", "data-k-endpoint"} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu plot list must not render %q (module=plot ≠ vod):\n%s", absent, got)
		}
	}
}

// TestRenderPlotIndexNoSearchForm is the faithfulness counterexample: unlike
// the default theme, the lulu plot/index.twig extends the generic list shell
// and renders NO search form and NO keyword echo.
func TestRenderPlotIndexNoSearchForm(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{ID: 1, Name: "第一集"}},
	})

	for _, absent := range []string{"<form", "type=\"search\"", "name=\"wd\""} {
		if strings.Contains(got, absent) {
			t.Errorf("lulu plot list must not render %q:\n%s", absent, got)
		}
	}
}

// TestRenderPlotIndexMetaFactory locks the seo_module='plot' meta rule: the
// maccms.seo.plot.des/key 出厂值 are always emitted when the page API provides
// no override, and an explicit override wins.
func TestRenderPlotIndexMetaFactory(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新,剧情前瞻,剧情完结">`) {
		t.Errorf("factory keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("factory description meta missing:\n%s", got)
	}

	over := render(t, Page{SiteName: "噜噜视频", Keywords: "自定义,关键词", Description: "自定义描述"})
	if !strings.Contains(over, `<meta name="keywords" content="自定义,关键词">`) {
		t.Errorf("keyword override not honored:\n%s", over)
	}
	if !strings.Contains(over, `<meta name="description" content="自定义描述">`) {
		t.Errorf("description override not honored:\n%s", over)
	}
	if strings.Contains(over, "剧情连载,剧情更新,剧情前瞻,剧情完结") {
		t.Errorf("factory keywords must not leak when overridden:\n%s", over)
	}
}

// TestRenderPlotIndexEscapesContent is the XSS counterexample: card names,
// badges, meta lines and unsafe URL schemes must be escaped/neutralized by
// html/template.
func TestRenderPlotIndexEscapesContent(t *testing.T) {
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

// TestRenderPlotIndexCardLinks locks the v11 content_card.twig href rule:
// resolved URL wins; otherwise /series/:id for series types, else
// url_play(id,1,1) = /play/{id}/1/1.html; a card with neither URL nor id is "#".
func TestRenderPlotIndexCardLinks(t *testing.T) {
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

// TestRenderPlotIndexCardMeta locks the v11 content_card.twig _sub fallback:
// sub/blurb wins (unless equal to the name), then "{year} · {area}", "{year}",
// "{area}" or empty.
func TestRenderPlotIndexCardMeta(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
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

// TestRenderPlotIndexCoverFallback locks the v11 content_card.twig cover rule:
// a "no pic" sentinel or empty pic renders the built-in poster-1.svg placeholder.
func TestRenderPlotIndexCoverFallback(t *testing.T) {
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

// TestRenderPlotIndexCoverStyle locks the v11 cover_ratio.twig rule: a card
// whose type has a configured cover ratio renders the exact
// "aspect-ratio: w / h; --k-cover-ratio: w / h; height: auto;" style attribute
// (NOT neutralized by html/template's CSS-context filter, which would emit
// ZgotmplZ); TypeID is consulted before TypeID1 (v11 _type_id order); a card
// without a configured ratio renders no style attribute.
func TestRenderPlotIndexCoverStyle(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		TypeCovers: []TypeCover{{TypeID: 7, W: 16, H: 9}, {TypeID: 8, W: 2, H: 3}},
		Items: []Item{
			{ID: 1, Name: "16:9 封面", TypeID: 7},
			{ID: 2, Name: "回退 type_id_1", TypeID1: 8},
			{ID: 3, Name: "无比例", TypeID: 99},
			{ID: 4, Name: "type_id 优先", TypeID: 7, TypeID1: 8},
		},
	})

	const wide = `style="aspect-ratio: 16 / 9; --k-cover-ratio: 16 / 9; height: auto;"`
	const narrow = `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`
	if n := strings.Count(got, wide); n != 2 {
		t.Errorf("16/9 cover style must render for the two TypeID=7 cards, got %d:\n%s", n, got)
	}
	if n := strings.Count(got, narrow); n != 1 {
		t.Errorf("2/3 cover style must render once (TypeID1 fallback), got %d:\n%s", n, got)
	}
	if strings.Contains(got, "ZgotmplZ") {
		t.Errorf("cover style must not be neutralized by the CSS filter:\n%s", got)
	}

	// A card with no matching ratio renders no style attribute at all.
	noRatio := render(t, Page{SiteName: "噜噜视频", Items: []Item{{ID: 1, Name: "无比例"}}})
	if strings.Contains(noRatio, "aspect-ratio") {
		t.Errorf("a card without a configured ratio must not render a cover style:\n%s", noRatio)
	}

	// A configured ratio with a non-positive dimension is ignored (v11
	// mac_type_cover returns w/h and cover_ratio.twig requires both > 0).
	invalid := render(t, Page{
		SiteName:   "噜噜视频",
		TypeCovers: []TypeCover{{TypeID: 7, W: 0, H: 9}},
		Items:      []Item{{ID: 1, Name: "坏比例", TypeID: 7}},
	})
	if strings.Contains(invalid, "aspect-ratio") {
		t.Errorf("a non-positive cover dimension must not render a cover style:\n%s", invalid)
	}
}

// TestRenderPlotIndexEmptyState is the missing-data counterexample: a list with
// no items must render the server-side empty placeholder, still without
// JavaScript and without item rows or a pager.
func TestRenderPlotIndexEmptyState(t *testing.T) {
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

// TestRenderPlotIndexEmptyTextOverride locks the custom empty text winning
// over the default.
func TestRenderPlotIndexEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无剧情，稍后再来看看"})

	if !strings.Contains(got, "暂无剧情，稍后再来看看") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "暂无内容") {
		t.Errorf("default empty text must not leak when overridden:\n%s", got)
	}
}

// TestRenderPlotIndexLangFallback locks the <html lang> default: an empty Lang
// renders "zh-Hans".
func TestRenderPlotIndexLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Episode guides"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestRenderPlotIndexPager locks the browse_pager composition: page links are
// plain "?page=N", the current page is marked active, and a single-page result
// renders no pager at all.
func TestRenderPlotIndexPager(t *testing.T) {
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

// TestRenderPlotIndexPagerClamps locks the v11 browse_pager clamp: an
// out-of-range page (page=7 of 3) clamps to the total and renders no negative
// window.
func TestRenderPlotIndexPagerClamps(t *testing.T) {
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

// TestRenderPlotIndexErrorPropagation asserts Render surfaces template write
// errors (错误态: the SSR handler maps a non-nil error to the controlled 502
// error page; this slice must not swallow it).
func TestRenderPlotIndexErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "噜噜视频", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu plot list: field names, and that it round-trips losslessly.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "剧情 - 噜噜视频",
		Description:   "提供最新的剧情信息",
		Keywords:      "剧情连载,剧情更新",
		Canonical:     "/plot",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		Alternates:    []Alternate{{Lang: "zh-Hans", Href: "/plot"}},
		PageTitle:     "剧情",
		EmptyText:     "暂无内容",
		SeriesTypeIDs: []int64{9},
		TypeCovers:    []TypeCover{{TypeID: 7, W: 16, H: 9}},
		Items:         []Item{{ID: 1, Name: "剧情片", TypeID: 9, TypeID1: 7}},
		Pagination:    Pagination{Page: 1, TotalPages: 2},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"description":"提供最新的剧情信息"`,
		`"keywords":"剧情连载,剧情更新"`,
		`"canonical":"/plot"`,
		`"alternates":[{"lang":"zh-Hans","href":"/plot"}]`,
		`"page_title":"剧情"`,
		`"empty_text":"暂无内容"`,
		`"series_type_ids":[9]`,
		`"type_covers":[{"type_id":7,"w":16,"h":9}]`,
		`"items":[{"id":1,"type_id":9,"type_id_1":7,"name":"剧情片"`,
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
// includes templates/lulu/html-plot-index-twig/*.
func TestTemplateName(t *testing.T) {
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(index.html) is nil")
	}
}
