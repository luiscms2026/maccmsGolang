package websiteindex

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

// TestRenderNoJSFirstScreen asserts the website list first screen is a
// standalone HTML document whose title, SEO metadata, title bar, card grid and
// hreflang alternates are served server-side, without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		PageTitle:   "网址",
		Title:       `合成 <网址> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "网址导航,友情链接",
		Canonical:   "https://example.test/website",
		Robots:      "index,follow",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website"},
			{Lang: "zh-Hant", Href: "/zh-Hant/website"},
		},
		Items: []Card{{Name: "示例站", URL: "/website/1.html", Pic: "/p/1.jpg", Sub: "示例网站"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;网址&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="网址导航,友情链接">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/website"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/website">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/website">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">网址</h1>`) {
		t.Errorf("page title <h1> missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-grid k-browse__grid" role="list" aria-label="网址列表">`) {
		t.Errorf("website grid missing or wrong aria-label:\n%s", got)
	}
}

// TestRenderEscapesContent is the XSS counter-example: card fields must be
// escaped and unsafe URL schemes neutralized by html/template's contextual URL
// filtering, so a hostile website name / sub / area / URL cannot inject markup.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items: []Card{
			{Name: "示例站 <b>危险</b>", URL: "/website/1.html", Pic: "https://example.test/p/1.jpg", Sub: "简介 <b>!</b>"},
			{Name: "危险协议", URL: "javascript:alert(1)"},
			{Name: "危险链接", URL: "javascript:alert(2)", Pic: "https://example.test/p/2.jpg?x=1&y=2"},
			{Name: "危险地区", Sub: "美国 <script>alert(3)</script>", Area: "北美"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "示例站 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "简介 &lt;b&gt;!&lt;/b&gt;") {
		t.Errorf("escaped card meta missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(3)</script>") {
		t.Errorf("embedded script in meta was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/p/2.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
}

// TestRenderEscapesErrorState asserts the error state is also escaped: a
// hostile error message must not inject markup.
func TestRenderEscapesErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Error:     `加载失败 <b>危险</b> & "重试"`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("error-state markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `加载失败 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;重试&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// TestRenderCardLinkFallback locks the v11 content_card.twig href resolution
// for the website card: explicit URL wins; otherwise /play/{id}/1/1.html
// (url_play(id,1,1)); "#" when there is no id at all. A website card has no
// type_id, so there is no /series branch.
func TestRenderCardLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items: []Card{
			{Name: "有链接", URL: "/website/1.html"},
			{Name: "普通", ID: 43},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `href="/website/1.html"`) {
		t.Errorf("explicit URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/43/1/1.html"`) {
		t.Errorf("id card must fall back to url_play(43,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

// TestRenderEmptyState is the missing-data counter-example: an itemless page
// renders the server-side placeholder instead of an empty grid, still without
// JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "网址"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, Page{SiteName: "噜噜视频", PageTitle: "网址", EmptyText: "暂无网址，稍后再来看看"})
	if !strings.Contains(custom, `>暂无网址，稍后再来看看<`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderErrorState asserts the error state takes precedence over both the
// grid and the empty state: when Error is set, the page renders a controlled
// error block and never renders cards or a pager, still without JavaScript.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Error:     "网址列表加载失败，请稍后重试",
		Items: []Card{
			{Name: "示例站", URL: "/website/1.html"},
		},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">网址列表加载失败，请稍后重试</div>`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") {
		t.Errorf("error page must not render the card grid:\n%s", got)
	}
	if strings.Contains(got, "lulu-browse__pager") {
		t.Errorf("error page must not render a pager:\n%s", got)
	}
	if strings.Contains(got, "k-rail-empty") {
		t.Errorf("error page must not render the empty state:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">网址</h1>`) {
		t.Errorf("error page must keep the title bar:\n%s", got)
	}
}

// TestRenderPager asserts prev/next/numbered links render server-side, a
// single page renders no pager, and page 1 renders a disabled prev.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items:     []Card{{Name: "示例站", URL: "/website/1.html"}},
		Pagination: Pagination{
			Page:       2,
			PerPage:    20,
			Total:      60,
			TotalPages: 3,
		},
	})

	if !strings.Contains(got, `href="?page=1"`) {
		t.Errorf("prev page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=3"`) {
		t.Errorf("next page link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `>2</span><span aria-hidden="true">/</span><span`) {
		t.Errorf("pager summary missing:\n%s", got)
	}

	single := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "网址",
		Items:      []Card{{Name: "示例站", URL: "/website/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(single, "lulu-browse__pager") {
		t.Errorf("single-page list must not render a pager:\n%s", single)
	}

	first := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "网址",
		Items:      []Card{{Name: "示例站", URL: "/website/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
		t.Errorf("page 1 must render a disabled prev, not a link:\n%s", first)
	}
	if !strings.Contains(first, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?page=2"`) {
		t.Errorf("page 1 next link missing:\n%s", first)
	}
}

// TestRenderPagerWindowAndClamp asserts the numbered window centers on the
// current page and out-of-range page/total inputs are clamped.
func TestRenderPagerWindowAndClamp(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items:     []Card{{Name: "示例站", URL: "/website/1.html"}},
		Pagination: Pagination{
			Page:       5,
			TotalPages: 10,
		},
	})

	// Window around page 5: 3..7.
	for _, n := range []int{3, 4, 6, 7} {
		if !strings.Contains(got, `href="?page=`+strconv.Itoa(n)+`"`) {
			t.Errorf("page number %d link missing:\n%s", n, got)
		}
	}
	if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">5</span>`) {
		t.Errorf("current page marker missing:\n%s", got)
	}

	clamped := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "网址",
		Items:      []Card{{Name: "示例站", URL: "/website/1.html"}},
		Pagination: Pagination{Page: 99, TotalPages: 2},
	})
	if !strings.Contains(clamped, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">2</span>`) {
		t.Errorf("out-of-range page was not clamped to last page:\n%s", clamped)
	}
	if strings.Contains(clamped, `href="?page=3"`) {
		t.Errorf("clamped pager must not link beyond the last page:\n%s", clamped)
	}
}

// TestRenderPosterConditional asserts a poster <img> renders with the escaped
// alt when the card has a usable poster, and that a posterless card renders
// the placeholder poster (v11 content_card.twig always emits an <img>).
func TestRenderPosterConditional(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items: []Card{
			{Name: "示例站 <b>危险</b>", URL: "/website/1.html", Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{Name: "无图", URL: "/website/2.html"},
			{Name: "占位标记", URL: "/website/3.html", Pic: "[db:no-pic]"},
		},
	})

	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `alt="示例站 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("poster alt missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("posterless card must render the placeholder poster:\n%s", got)
	}
	if n := strings.Count(got, "<img"); n != 3 {
		t.Errorf("v11 content_card always emits one <img> per card, want 3, got %d:\n%s", n, got)
	}
	if strings.Contains(got, `src="[db:no-pic]"`) {
		t.Errorf("a [db: no-picture marker must not render as an <img> src:\n%s", got)
	}
}

// TestRenderMetaLine locks the v11 content_card.twig behaviour for the website
// card: Sub renders the secondary meta line; when Sub is empty or equals the
// name, Area is used; when both are empty no meta line renders; there is no
// remarks badge (the website list item has no remarks).
func TestRenderMetaLine(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "网址",
		Items: []Card{
			{Name: "有简介", URL: "/website/1.html", Sub: "一个示例网站"},
			{Name: "同名站", URL: "/website/2.html", Sub: "同名站", Area: "中国大陆"},
			{Name: "无简介", URL: "/website/3.html", Area: "美国"},
			{Name: "全空", URL: "/website/4.html"},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__title">有简介</span>`) {
		t.Errorf("card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">一个示例网站</span>`) {
		t.Errorf("card meta (sub) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">中国大陆</span>`) {
		t.Errorf("card meta (area fallback when sub == name) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">美国</span>`) {
		t.Errorf("card meta (area fallback when sub empty) missing:\n%s", got)
	}
	if strings.Contains(got, "k-lcard__badge") {
		t.Errorf("website card must not render a remarks badge:\n%s", got)
	}
	// The "全空" card has no meta line at all; exactly 3 meta lines render.
	if n := strings.Count(got, "k-lcard__meta\">"); n != 3 {
		t.Errorf("want 3 meta lines, got %d:\n%s", n, got)
	}
}

// TestDocumentTitle locks the v11 title block: Title wins when set, otherwise
// PageTitle + " - " + SiteName, otherwise PageTitle alone (which defaults to
// 网址).
func TestDocumentTitle(t *testing.T) {
	if got := (Page{Title: "显式标题", PageTitle: "网址", SiteName: "噜噜视频"}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{PageTitle: "网址", SiteName: "噜噜视频"}).DocumentTitle(); got != "网址 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{PageTitle: "网址"}).DocumentTitle(); got != "网址" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频"}).DocumentTitle(); got != "网址 - 噜噜视频" {
		t.Errorf("empty PageTitle must default to 网址, got %q", got)
	}
}

// TestCardTitleFallback locks the name/name_fallback resolution.
func TestCardTitleFallback(t *testing.T) {
	if got := (Card{Name: "示例站", NameFallback: "Example"}).Title(); got != "示例站" {
		t.Errorf("Name must win, got %q", got)
	}
	if got := (Card{NameFallback: "Example"}).Title(); got != "Example" {
		t.Errorf("NameFallback must apply when Name is empty, got %q", got)
	}
	if got := (Card{}).Title(); got != "" {
		t.Errorf("empty card title mismatch, got %q", got)
	}
}

// TestCardMetaFallback locks the sub/area meta-line resolution.
func TestCardMetaFallback(t *testing.T) {
	if got := (Card{Name: "示例站", Sub: "一个网站", Area: "中国大陆"}).Meta(); got != "一个网站" {
		t.Errorf("Sub must win, got %q", got)
	}
	if got := (Card{Name: "同名站", Sub: "同名站", Area: "中国大陆"}).Meta(); got != "中国大陆" {
		t.Errorf("area fallback when Sub == Name, got %q", got)
	}
	if got := (Card{Name: "无简介", Area: "美国"}).Meta(); got != "美国" {
		t.Errorf("area fallback when Sub empty, got %q", got)
	}
	if got := (Card{Name: "全空"}).Meta(); got != "" {
		t.Errorf("empty meta mismatch, got %q", got)
	}
	if got := (Card{Name: "有简介", Sub: "  一个网站  ", Area: "中国大陆"}).Meta(); got != "一个网站" {
		t.Errorf("Sub must be trimmed, got %q", got)
	}
}

// TestCardHrefFallback locks the content_card.twig href resolution.
func TestCardHrefFallback(t *testing.T) {
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"explicit", Card{ID: 1, URL: "/website/1.html"}, "/website/1.html"},
		{"id", Card{ID: 42}, "/play/42/1/1.html"},
		{"no-id", Card{}, "#"},
	}
	for _, tc := range cases {
		if got := tc.c.CardHref(); got != tc.want {
			t.Errorf("CardHref() (%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestPageLinksWindow locks the browse_pager non-template windowing algorithm:
// up to 5 pages, centered on the current page, clamped to [1,total].
func TestPageLinksWindow(t *testing.T) {
	cases := []struct {
		page, total int
		want        []int
	}{
		{1, 1, nil},
		{1, 3, []int{1, 2, 3}},
		{1, 10, []int{1, 2, 3, 4, 5}},
		{5, 10, []int{3, 4, 5, 6, 7}},
		{10, 10, []int{6, 7, 8, 9, 10}},
		{2, 3, []int{1, 2, 3}},
	}
	for _, c := range cases {
		got := (Pagination{Page: c.page, TotalPages: c.total}).PageLinks()
		var nums []int
		for _, l := range got {
			nums = append(nums, l.Num)
		}
		if !reflect.DeepEqual(nums, c.want) {
			t.Errorf("PageLinks(%d,%d) = %v, want %v", c.page, c.total, nums, c.want)
		}
		for _, l := range got {
			if l.Active != (l.Num == c.page) {
				t.Errorf("PageLinks(%d,%d): link %d active=%v, want %v", c.page, c.total, l.Num, l.Active, l.Num == c.page)
			}
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu website list page: round-trips and carries the id/name/pic/
// sub/area and pagination fields used by the card and pager, plus the error
// field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "网址 - 噜噜视频",
		Description: "网址导航",
		Keywords:    "网址导航,友情链接",
		Canonical:   "https://example.test/website",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/website"}},
		PageTitle:   "网址",
		Items: []Card{{
			ID:   42,
			Name: "示例站",
			URL:  "/website/42.html",
			Pic:  "/img/42.jpg",
			Sub:  "一个示例网站",
			Area: "中国大陆",
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 30, TotalPages: 2},
		EmptyText:  "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"alternates":[{"lang":"zh-Hans","href":"/website"}]`,
		`"page_title":"网址"`,
		`"id":42`,
		`"name":"示例站"`,
		`"url":"/website/42.html"`,
		`"pic":"/img/42.jpg"`,
		`"sub":"一个示例网站"`,
		`"area":"中国大陆"`,
		`"pagination":{"page":1,"per_page":20,"total":30,"total_pages":2}`,
		`"empty_text":"暂无内容"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}
	// Go field names must not leak into the wire shape.
	for _, leak := range []string{`"PageTitle"`, `"NameFallback"`, `"TotalPages"`, `"CardHref"`, `"Meta"`} {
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
