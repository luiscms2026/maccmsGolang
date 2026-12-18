package topic_index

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

// TestRenderNoJSFirstScreen asserts the topic list first screen is a
// standalone HTML document whose title, SEO metadata, title bar, card grid and
// hreflang alternates are served server-side, without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		PageTitle:   "专题",
		Title:       `合成 <专题> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "专题,合集",
		Canonical:   "https://example.test/topic",
		Robots:      "index,follow",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic"},
			{Lang: "zh-Hant", Href: "/zh-Hant/topic"},
		},
		Items: []Card{{Name: "春节档合集", URL: "/topic/1.html", Pic: "/p/1.jpg", Remarks: "热门", Sub: "精选合集"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;专题&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="专题,合集">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/topic"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/topic">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hant" href="/zh-Hant/topic">`) {
		t.Errorf("zh-Hant alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">专题</h1>`) {
		t.Errorf("page title <h1> missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-grid k-browse__grid" role="list" aria-label="专题列表">`) {
		t.Errorf("topic grid missing or wrong aria-label:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "专题",
		Items: []Card{
			{Name: "春节档 <b>危险</b>", URL: "/topic/1.html", Pic: "https://example.test/p/1.jpg", Remarks: "热门 <b>!</b>", Sub: "精选 & 合集"},
			{Name: "危险协议", URL: "javascript:alert(1)", Blurb: "第二行 & 续行"},
			{Name: "危险链接", URL: "javascript:alert(2)", Pic: "https://example.test/p/2.jpg?x=1&y=2"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "春节档 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "热门 &lt;b&gt;!&lt;/b&gt;") {
		t.Errorf("escaped card badge missing:\n%s", got)
	}
	if !strings.Contains(got, "精选 &amp; 合集") {
		t.Errorf("ampersand in card sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二行 &amp; 续行") {
		t.Errorf("ampersand in card blurb meta (no badge) not escaped:\n%s", got)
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

// TestRenderCardLinkFallback locks the v11 content_card.twig href resolution
// for the topic card: explicit URL wins; otherwise /play/{id}/1/1.html
// (url_play(id,1,1)); "#" when there is no id at all. A topic card has no
// type_id, so there is no /series branch.
func TestRenderCardLinkFallback(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "专题",
		Items: []Card{
			{Name: "有链接", URL: "/topic/1.html"},
			{Name: "普通", ID: 43},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `href="/topic/1.html"`) {
		t.Errorf("explicit URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/43/1/1.html"`) {
		t.Errorf("id card must fall back to url_play(43,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder instead of an empty grid, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", PageTitle: "专题"})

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

	custom := render(t, Page{SiteName: "噜噜视频", PageTitle: "专题", EmptyText: "暂无专题，稍后再来看看"})
	if !strings.Contains(custom, `>暂无专题，稍后再来看看<`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderPager asserts prev/next/numbered links render server-side, a
// single page renders no pager, and page 1 renders a disabled prev.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		PageTitle: "专题",
		Items:     []Card{{Name: "春节档合集", URL: "/topic/1.html"}},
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
		PageTitle:  "专题",
		Items:      []Card{{Name: "春节档合集", URL: "/topic/1.html"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(single, "lulu-browse__pager") {
		t.Errorf("single-page list must not render a pager:\n%s", single)
	}

	first := render(t, Page{
		SiteName:   "噜噜视频",
		PageTitle:  "专题",
		Items:      []Card{{Name: "春节档合集", URL: "/topic/1.html"}},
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
		PageTitle: "专题",
		Items:     []Card{{Name: "春节档合集", URL: "/topic/1.html"}},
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
		PageTitle:  "专题",
		Items:      []Card{{Name: "春节档合集", URL: "/topic/1.html"}},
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
		PageTitle: "专题",
		Items: []Card{
			{Name: "春节档 <b>危险</b>", URL: "/topic/1.html", Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{Name: "缩略图", URL: "/topic/2.html", PicThumb: "/thumb/2.jpg"},
			{Name: "无图", URL: "/topic/3.html"},
			{Name: "占位标记", URL: "/topic/4.html", Pic: "[db:no-pic]"},
		},
	})

	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `alt="春节档 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("poster alt missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic_thumb poster fallback not rendered:\n%s", got)
	}
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("posterless card must render the placeholder poster:\n%s", got)
	}
	if n := strings.Count(got, "<img"); n != 4 {
		t.Errorf("v11 content_card always emits one <img> per card, want 4, got %d:\n%s", n, got)
	}
	if strings.Contains(got, `src="[db:no-pic]"`) {
		t.Errorf("a [db: no-picture marker must not render as an <img> src:\n%s", got)
	}
}

// TestCardMetaFallback locks the v11 content_card.twig secondary-line
// resolution for the topic card: Sub (when distinct from the title), else
// Blurb (when distinct from the title), else empty (the topic list item has no
// year/area).
func TestCardMetaFallback(t *testing.T) {
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"sub wins", Card{Name: "春节档", Sub: "精选合集"}, "精选合集"},
		{"sub equals name falls back to blurb", Card{Name: "春节档", Sub: "春节档", Blurb: "年度合集"}, "年度合集"},
		{"blurb fallback", Card{Name: "春节档", Blurb: "年度合集"}, "年度合集"},
		{"nothing", Card{Name: "春节档"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDocumentTitle locks the v11 title block: Title wins when set, otherwise
// PageTitle + " - " + SiteName, otherwise PageTitle alone (which defaults to
// 专题).
func TestDocumentTitle(t *testing.T) {
	if got := (Page{Title: "显式标题", PageTitle: "专题", SiteName: "噜噜视频"}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (Page{PageTitle: "专题", SiteName: "噜噜视频"}).DocumentTitle(); got != "专题 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (Page{PageTitle: "专题"}).DocumentTitle(); got != "专题" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (Page{SiteName: "噜噜视频"}).DocumentTitle(); got != "专题 - 噜噜视频" {
		t.Errorf("empty PageTitle must default to 专题, got %q", got)
	}
}

// TestCardTitleFallback locks the name/name_fallback resolution.
func TestCardTitleFallback(t *testing.T) {
	if got := (Card{Name: "春节档", NameFallback: "Spring Festival"}).Title(); got != "春节档" {
		t.Errorf("Name must win, got %q", got)
	}
	if got := (Card{NameFallback: "Spring Festival"}).Title(); got != "Spring Festival" {
		t.Errorf("NameFallback must apply when Name is empty, got %q", got)
	}
	if got := (Card{}).Title(); got != "" {
		t.Errorf("empty card title mismatch, got %q", got)
	}
}

// TestCardPosterFallback locks the pic/pic_thumb resolution (v11 _pic =
// pic|pic_thumb).
func TestCardPosterFallback(t *testing.T) {
	if got := (Card{Pic: "/p/1.jpg", PicThumb: "/p/1_t.jpg"}).Poster(); got != "/p/1.jpg" {
		t.Errorf("Pic must win, got %q", got)
	}
	if got := (Card{PicThumb: "/p/1_t.jpg"}).Poster(); got != "/p/1_t.jpg" {
		t.Errorf("PicThumb must apply when Pic is empty, got %q", got)
	}
	if got := (Card{Pic: "  ", PicThumb: "  "}).Poster(); got != "" {
		t.Errorf("blank posters must resolve to empty, got %q", got)
	}
	if got := (Card{Pic: "[db:no-pic]"}).Poster(); got != "" {
		t.Errorf("no-pic marker must resolve to empty, got %q", got)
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
// for the lulu topic list page: round-trips and carries the id/name/pic/
// pic_thumb/sub/blurb/remarks and pagination fields used by the card and pager.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "专题 - 噜噜视频",
		Description: "专题列表",
		Keywords:    "专题,合集",
		Canonical:   "https://example.test/topic",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/topic"}},
		PageTitle:   "专题",
		Items: []Card{{
			ID:       42,
			Name:     "春节档合集",
			URL:      "/topic/42.html",
			Pic:      "/img/42.jpg",
			PicThumb: "/img/42_t.jpg",
			Sub:      "精选合集",
			Blurb:    "年度大片",
			Remarks:  "热门",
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
		`"alternates":[{"lang":"zh-Hans","href":"/topic"}]`,
		`"page_title":"专题"`,
		`"id":42`,
		`"name":"春节档合集"`,
		`"url":"/topic/42.html"`,
		`"pic":"/img/42.jpg"`,
		`"pic_thumb":"/img/42_t.jpg"`,
		`"sub":"精选合集"`,
		`"blurb":"年度大片"`,
		`"remarks":"热门"`,
		`"pagination":{"page":1,"per_page":20,"total":30,"total_pages":2}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n got: %s", want, b)
		}
	}
	// Go field names must not leak into the wire shape.
	for _, leak := range []string{`"PageTitle"`, `"NameFallback"`, `"PicThumb"`, `"TotalPages"`} {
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
