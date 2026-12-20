package seriesindex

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

// fullPage returns a populated series list page for positive-path assertions.
func fullPage() Page {
	return Page{
		SiteName:    "噜噜视频",
		Brand:       "噜噜",
		Description: "合成剧集简介",
		Keywords:    "剧集,合集",
		Canonical:   "https://example.test/series",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/series"},
			{Lang: "zh-Hant", Href: "/zh-Hant/series"},
		},
		Keyword: "测试",
		Total:   48,
		TypeID:  7,
		CoverRatio: CoverRatio{
			W: 2,
			H: 3,
		},
		Items: []Card{
			{Title: "春节档剧集", Pic: "https://example.test/p/1.jpg", Badge: "已完结", Tag: "已更新 12/12 集", Href: "/series/1"},
			{Title: "都市情缘", Pic: "https://example.test/p/2.jpg", Badge: "更新中", Tag: "更新至 30 集", Href: "/series/2"},
			{Title: "无图剧集", Tag: "更新至 3 集", Href: "/series/3"},
		},
		Pagination: Pagination{Page: 2, TotalPages: 3},
		Ads: []Ad{
			{URL: "https://ads.example.test/a", Image: "https://ads.example.test/a.jpg", Label: "合成广告"},
		},
	}
}

func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<header class="site-header site-header--compact" data-mode="section" role="banner">`) {
		t.Errorf("compact section header missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">剧集</strong>`) {
		t.Errorf("header title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="series-section-title" class="vv-section-layout__title">剧集</h2>`) {
		t.Errorf("section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="series-page__search" role="search" method="get" action="/series">`) {
		t.Errorf("search form missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-series.css">`) {
		t.Errorf("lulu-series stylesheet missing:\n%s", got)
	}
}

func TestRenderMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "<title>剧集 - 噜噜</title>") {
		t.Errorf("title must prefer the lulu brand (v11 _doc_site):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成剧集简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧集,合集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/series"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/series">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/series">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}

	// DocSite fallback: no brand -> site name.
	fallback := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(fallback, "<title>剧集 - 噜噜视频</title>") {
		t.Errorf("title must fall back to SiteName when Brand is empty:\n%s", fallback)
	}
	if !strings.Contains(fallback, `lang="zh-Hans"`) {
		t.Errorf("default lang must be zh-Hans:\n%s", fallback)
	}

	// No site at all -> title is just "剧集".
	nosite := render(t, Page{})
	if !strings.Contains(nosite, "<title>剧集</title>") {
		t.Errorf("no-site title must be just 剧集:\n%s", nosite)
	}
}

func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Keyword:  `<"搜索&注入">`,
		Items: []Card{
			{Title: "春节档 <b>危险</b>", Pic: "https://example.test/p/1.jpg?x=1&y=2", Badge: "已完结 <b>!</b>", Tag: "已更新 12/12 集", Href: "/series/1"},
			{Title: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "春节档 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "已完结 &lt;b&gt;!&lt;/b&gt;") {
		t.Errorf("escaped card badge missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `value="&lt;&#34;搜索&amp;注入&#34;&gt;"`) {
		t.Errorf("search keyword not escaped in input value:\n%s", got)
	}
}

func TestRenderCardLink(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{Title: "有链接", Href: "/series/9"},
			{Title: "无ID"},
		},
	})

	if !strings.Contains(got, `href="/series/9"`) {
		t.Errorf("explicit href must win:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

func TestRenderCoverImageConditional(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			{Title: "有图", Pic: "https://example.test/p/1.jpg", Href: "/series/1"},
			{Title: "无图", Href: "/series/2"},
		},
	})

	if !strings.Contains(got, `<img class="vv-image__element" src="https://example.test/p/1.jpg" alt="有图" loading="eager" decoding="async" style="object-fit: cover;">`) {
		t.Errorf("pic card must render an eager <img> (index 0 < 6):\n%s", got)
	}
	if !strings.Contains(got, `<span class="vv-image vv-image--loaded" data-state="loaded">`) {
		t.Errorf("pic card must use the loaded vv-image state:\n%s", got)
	}
	if !strings.Contains(got, `<span class="vv-image" data-state="empty">`) {
		t.Errorf("pic-less card must use the empty vv-image state:\n%s", got)
	}
	if n := strings.Count(got, "<img"); n != 1 {
		t.Errorf("pic-less card must not render an <img>, want 1 img total, got %d:\n%s", n, got)
	}
}

func TestRenderImageLoadingThreshold(t *testing.T) {
	items := make([]Card, 7)
	for i := range items {
		items[i] = Card{Title: "剧集", Pic: "https://example.test/p.jpg", Href: "/series/1"}
	}
	got := render(t, Page{SiteName: "噜噜视频", Items: items})

	// The first six images (index 0..5) are eager; the seventh (index 6) is lazy.
	if got == "" {
		t.Fatal("empty output")
	}
	lazy := strings.Count(got, `loading="lazy"`)
	eager := strings.Count(got, `loading="eager"`)
	if eager != 6 {
		t.Errorf("first 6 images must be eager, got %d:\n%s", eager, got)
	}
	if lazy != 1 {
		t.Errorf("7th image must be lazy, got %d:\n%s", lazy, got)
	}
}

func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<p class="series-page__empty">暂无剧集</p>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="vv-video-card"`) {
		t.Errorf("empty page must not render cards:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

func TestRenderSummary(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Total: 48})

	if !strings.Contains(got, `<div class="series-page__summary">`) {
		t.Errorf("summary block missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>48 部</span>`) {
		t.Errorf("summary total missing:\n%s", got)
	}
}

func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Keyword:    "测试",
		Items:      []Card{{Title: "春节档剧集", Href: "/series/1"}},
		Pagination: Pagination{Page: 2, TotalPages: 3},
	})

	if !strings.Contains(got, `data-page="2"`) {
		t.Errorf("pager data-page missing:\n%s", got)
	}
	if !strings.Contains(got, `data-total="3"`) {
		t.Errorf("pager data-total missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page-url="/series?keyword=%E6%B5%8B%E8%AF%95&amp;page=PAGELINK"`) {
		t.Errorf("pager data-page-url missing or keyword not RFC3986-encoded:\n%s", got)
	}
	if !strings.Contains(got, `data-page-sp="-"`) {
		t.Errorf("pager data-page-sp missing:\n%s", got)
	}
	// prev -> page 1, next -> page 3, both carrying the encoded keyword.
	if !strings.Contains(got, `href="/series?keyword=%E6%B5%8B%E8%AF%95&amp;page=1"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/series?keyword=%E6%B5%8B%E8%AF%95&amp;page=3"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `>2</span><span aria-hidden="true">/</span><span`) {
		t.Errorf("pager summary missing:\n%s", got)
	}
}

// TestRenderPagerKeywordEncoding locks the RFC 3986 keyword encoding used by the
// pager: Twig's url_encode (PHP rawurlencode) encodes a space as %20 (not the
// form-urlencoded '+'), and reserved characters (&, =, /) as %XX so they cannot
// break the query-string structure.
func TestRenderPagerKeywordEncoding(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Keyword:    "都市 剧集 & 更多=1/2",
		Items:      []Card{{Title: "春节档剧集", Href: "/series/1"}},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	// space -> %20, & -> %26, = -> %3D, / -> %2F (RFC 3986).
	const want = "%E9%83%BD%E5%B8%82%20%E5%89%A7%E9%9B%86%20%26%20%E6%9B%B4%E5%A4%9A%3D1%2F2"
	if !strings.Contains(got, `href="/series?keyword=`+want+`&amp;page=2"`) {
		t.Errorf("next link keyword not RFC3986-encoded:\n%s", got)
	}
	if strings.Contains(got, "keyword="+want+"+") {
		t.Errorf("space must encode to %%20, not '+':\n%s", got)
	}
}

func TestRenderPagerNoKeywordAndClamp(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{Title: "春节档剧集", Href: "/series/1"}},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	if !strings.Contains(got, `data-page-url="/series?page=PAGELINK"`) {
		t.Errorf("no-keyword data-page-url must be plain /series?page=PAGELINK:\n%s", got)
	}
	if !strings.Contains(got, `href="/series?page=2"`) {
		t.Errorf("no-keyword next link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("page 1 must render a disabled prev:\n%s", got)
	}

	// Clamp: page beyond last must be clamped to the last page.
	clamped := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{Title: "春节档剧集", Href: "/series/1"}},
		Pagination: Pagination{Page: 99, TotalPages: 2},
	})
	if !strings.Contains(clamped, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("out-of-range page was not clamped to last page:\n%s", clamped)
	}
	if strings.Contains(clamped, `href="/series?page=3"`) {
		t.Errorf("clamped pager must not link beyond the last page:\n%s", clamped)
	}
}

func TestRenderPagerWindowAndEllipsis(t *testing.T) {
	got := render(t, Page{
		SiteName:   "噜噜视频",
		Items:      []Card{{Title: "春节档剧集", Href: "/series/1"}},
		Pagination: Pagination{Page: 5, TotalPages: 10},
	})

	// mac_paging half=5 window around page 5: 3..7, plus first(1)+ellipsis and
	// last(10)+ellipsis.
	for _, n := range []int{1, 3, 4, 6, 7, 10} {
		if !strings.Contains(got, `href="/series?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page number %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-ellipsis" aria-hidden="true">…</span>`) {
		t.Errorf("ellipsis separator missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
}

func TestRenderAds(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Ads: []Ad{
			{URL: "https://ads.example.test/a", Image: "https://ads.example.test/a.jpg", Label: "合成广告 <b>!</b>"},
			{URL: "https://ads.example.test/b", Image: "", Label: "无图广告"},
			{URL: "", Image: "https://ads.example.test/c.jpg", Label: "无链广告"},
		},
	})

	if !strings.Contains(got, `<section class="series-page__ads" data-lulu-series-list-ads aria-label="剧集列表广告">`) {
		t.Errorf("ads section missing:\n%s", got)
	}
	// Only the first ad (image+url) renders; the others are filtered out.
	if n := strings.Count(got, "vv-ad-card__action"); n != 1 {
		t.Errorf("only ads with both image and url render, want 1 ad, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `rel="nofollow noopener sponsored"`) {
		t.Errorf("ad rel attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "合成广告 &lt;b&gt;!&lt;/b&gt;") {
		t.Errorf("ad label not escaped:\n%s", got)
	}

	// No ads at all -> no section.
	noAds := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(noAds, "series-page__ads") {
		t.Errorf("no ads must not render the ads section:\n%s", noAds)
	}
}

func TestRenderRowStyleAttr(t *testing.T) {
	// TypeID with a resolved ratio -> --k-cover-ratio: w / h.
	got := render(t, Page{SiteName: "噜噜视频", TypeID: 7, CoverRatio: CoverRatio{W: 2, H: 3}})
	if !strings.Contains(got, `style="--k-cover-ratio: 2 / 3;"`) {
		t.Errorf("type cover ratio style missing:\n%s", got)
	}

	// TypeID without a resolved ratio -> no style attribute at all.
	noCover := render(t, Page{SiteName: "噜噜视频", TypeID: 7})
	if strings.Contains(noCover, `data-size="wide" style=`) {
		t.Errorf("type without a cover ratio must render no style attribute:\n%s", noCover)
	}

	// No type id -> the literal 16/9 default style.
	def := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(def, `style="--k-cover-ratio: 16 / 9; --vv-video-card-aspect-ratio: 16 / 9;"`) {
		t.Errorf("default 16/9 style missing:\n%s", def)
	}
}

func TestRenderCardStaticAspectStyle(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Card{{Title: "春节档剧集", Href: "/series/1"}},
	})
	if !strings.Contains(got, `style="--vv-video-card-aspect-ratio: var(--k-cover-ratio, 16 / 9); --vv-video-card-title-lines: 2;"`) {
		t.Errorf("card aspect-ratio style missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu series list page: round-trips and carries the keyword/total/
// type_id/cover_ratio/items/ads/pagination fields used by the template.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Brand:       "噜噜",
		Description: "合成剧集简介",
		Keywords:    "剧集,合集",
		Canonical:   "https://example.test/series",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/series"}},
		Keyword:     "测试",
		Total:       48,
		TypeID:      7,
		CoverRatio:  CoverRatio{W: 2, H: 3},
		Items:       []Card{{Title: "春节档剧集", Pic: "https://example.test/p/1.jpg", Badge: "已完结", Tag: "已更新 12/12 集", Href: "/series/1"}},
		Pagination:  Pagination{Page: 2, TotalPages: 3},
		Ads:         []Ad{{URL: "https://ads.example.test/a", Image: "https://ads.example.test/a.jpg", Label: "合成广告"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"brand":"噜噜"`,
		`"alternates":[{"lang":"zh-Hans","href":"/series"}]`,
		`"keyword":"测试"`,
		`"total":48`,
		`"type_id":7`,
		`"cover_ratio":{"w":2,"h":3}`,
		`"title":"春节档剧集"`,
		`"href":"/series/1"`,
		`"badge":"已完结"`,
		`"tag":"已更新 12/12 集"`,
		`"pagination":{"page":2,"total_pages":3}`,
		`"ads":[{"url":"https://ads.example.test/a","image":"https://ads.example.test/a.jpg","label":"合成广告"}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}
	// Go field names must not leak into the wire shape.
	for _, leak := range []string{`"SiteName"`, `"Keyword"`, `"TypeID"`, `"CoverRatio"`, `"TotalPages"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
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

// TestDocTitle locks the v11 title block `剧集 - {{ _doc_site }}`.
func TestDocTitle(t *testing.T) {
	if got := (Page{Brand: "噜噜", SiteName: "噜噜视频"}).DocTitle(); got != "剧集 - 噜噜" {
		t.Errorf("Brand must win, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频"}).DocTitle(); got != "剧集 - 噜噜视频" {
		t.Errorf("SiteName fallback mismatch, got %q", got)
	}
	if got := (Page{}).DocTitle(); got != "剧集" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
}
