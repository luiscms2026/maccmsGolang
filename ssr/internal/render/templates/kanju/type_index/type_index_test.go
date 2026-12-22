package type_index

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p TypeIndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// pinYear overrides the package year source so the movie year-chip window can
// be asserted deterministically, restoring the original on cleanup.
func pinYear(t *testing.T, y int) {
	t.Helper()
	old := yearFunc
	yearFunc = func() int { return y }
	t.Cleanup(func() { yearFunc = old })
}

// TestRenderTypeIndexNoJSFirstScreen asserts the type index first screen is a
// standalone HTML document whose type name is server-rendered into <title> and
// <h1> (escaped), whose SEO metadata is present, and which has no <script>.
func TestRenderTypeIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName:    "看剧站",
		TypeName:    `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/type/1.html",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/type/1.html"}},
		Items:       []Card{{Name: "第一集", URL: "/play/1-1.html"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	// The document title falls back to "{type} - {site}".
	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped composed title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped type name missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escaped+`</span>`) {
		t.Errorf("escaped type name missing from the page bar:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw type name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/type/1.html"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,动作">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/type/1.html">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/vod"`) {
		t.Errorf("back link to /vod missing:\n%s", got)
	}
}

// TestRenderTypeIndexTitleFallback locks the <title> fallback chain:
// explicit Title wins; otherwise "{name} - {site}"; otherwise the bare name;
// and an empty type name falls back to "分类" (v11 pt_type).
func TestRenderTypeIndexTitleFallback(t *testing.T) {
	t.Run("explicit-title-wins", func(t *testing.T) {
		got := render(t, TypeIndexPage{SiteName: "站", TypeName: "电影", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("explicit title missing:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, TypeIndexPage{SiteName: "站", TypeName: "电影"})
		if !strings.Contains(got, "<title>电影 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("type-only", func(t *testing.T) {
		got := render(t, TypeIndexPage{TypeName: "电影"})
		if !strings.Contains(got, "<title>电影</title>") {
			t.Errorf("type-only title missing:\n%s", got)
		}
	})
	t.Run("empty-type-name-falls-back-to-category", func(t *testing.T) {
		got := render(t, TypeIndexPage{SiteName: "站"})
		if !strings.Contains(got, "<title>分类 - 站</title>") {
			t.Errorf("empty type name must fall back to 分类 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">分类</h1>`) {
			t.Errorf("empty type name must fall back to 分类 in <h1>:\n%s", got)
		}
	})
}

// TestRenderTypeIndexChildren asserts the child category chips render with the
// active "全部" link and each child's resolved URL, and that the "全部" active
// chip points at the base URL (defaulting to "/type").
func TestRenderTypeIndexChildren(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "看剧站",
		TypeName: "电影",
		BaseURL:  "/type/dianying.html",
		Children: []Category{
			{Name: "动作片", ID: 2, URL: "/type/dongzuo.html"},
			{Name: "喜剧片", ID: 3, URL: "/type/xiju.html"},
		},
	})

	if !strings.Contains(got, `<nav class="k-browse-chans" aria-label="筛选">`) {
		t.Errorf("children nav missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-browse-chans__item is-active" href="/type/dianying.html">全部`) {
		t.Errorf("active 全部 chip missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-browse-chans__item" href="/type/dongzuo.html">动作片`) {
		t.Errorf("child chip 动作片 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-browse-chans__item" href="/type/xiju.html">喜剧片`) {
		t.Errorf("child chip 喜剧片 missing:\n%s", got)
	}
}

// TestRenderTypeIndexChildHrefFallback asserts that a child chip whose URL is
// empty falls back to the v11 `_base?tid={{c.id}}` link instead of emitting an
// empty href.
func TestRenderTypeIndexChildHrefFallback(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "站",
		TypeName: "电影",
		BaseURL:  "/type/movie.html",
		Children: []Category{
			{Name: "有链接", ID: 2, URL: "/type/action.html"},
			{Name: "空链接", ID: 3},
		},
	})

	if !strings.Contains(got, `href="/type/action.html">有链接`) {
		t.Errorf("resolved child link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/movie.html?tid=3">空链接`) {
		t.Errorf("child ?tid fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderTypeIndexMovieYearChipsDerived asserts a movie type (Mid == 1)
// without an explicit Years override derives the v11 10-year descending window
// from the current year.
func TestRenderTypeIndexMovieYearChipsDerived(t *testing.T) {
	pinYear(t, 2026)
	got := render(t, TypeIndexPage{SiteName: "站", TypeName: "电影", Mid: 1, BaseURL: "/type/movie.html"})

	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="年份" data-k-filter>`) {
		t.Errorf("year chips nav (with data-k-filter) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-chips__label">年份</span>`) {
		t.Errorf("year label missing:\n%s", got)
	}
	for y := 2026; y >= 2017; y-- {
		if !strings.Contains(got, fmt.Sprintf(`href="/type/movie.html?year=%d">%d`, y, y)) {
			t.Errorf("derived year chip %d missing:\n%s", y, got)
		}
	}
	if strings.Contains(got, "year=2016") {
		t.Errorf("year chip outside the 10-year window rendered:\n%s", got)
	}
}

// TestRenderTypeIndexMovieYearChipsOverride asserts an explicit Years override
// is used verbatim for movie types.
func TestRenderTypeIndexMovieYearChipsOverride(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "站",
		TypeName: "电影",
		Mid:      1,
		BaseURL:  "/type/movie.html",
		Years:    []int{2026, 2025, 2024},
	})

	if !strings.Contains(got, `href="/type/movie.html?year=2026">2026`) {
		t.Errorf("year chip 2026 missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/movie.html?year=2024">2024`) {
		t.Errorf("year chip 2024 missing:\n%s", got)
	}
	if strings.Contains(got, "year=2023") {
		t.Errorf("override must be used verbatim, not derived:\n%s", got)
	}
}

// TestRenderTypeIndexNonMovieIgnoresYears asserts a non-movie type never
// renders year chips, even when the wire Years slice is populated (the v11
// `_mid == 1` gate).
func TestRenderTypeIndexNonMovieIgnoresYears(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "站",
		TypeName: "剧集",
		Mid:      2,
		BaseURL:  "/type/tv.html",
		Years:    []int{2026, 2025},
	})

	if strings.Contains(got, "k-chips--filters") {
		t.Errorf("non-movie type must not render year chips:\n%s", got)
	}
	if strings.Contains(got, "?year=") {
		t.Errorf("non-movie type must not render year links:\n%s", got)
	}
}

// TestRenderTypeIndexChildrenCapsAt16 asserts at most 16 child chips render
// (v11 `_kids|slice(0, 16)`), regardless of how many children the API carries.
func TestRenderTypeIndexChildrenCapsAt16(t *testing.T) {
	kids := make([]Category, 20)
	for i := range kids {
		kids[i] = Category{Name: "子类", ID: int64(i + 1), URL: "/type/x.html"}
	}
	got := render(t, TypeIndexPage{SiteName: "站", TypeName: "电影", Children: kids})

	if n := strings.Count(got, `class="k-browse-chans__item"`); n != 16 {
		t.Errorf("children chip count = %d, want 16 (v11 `_kids|slice(0, 16)`):\n%s", n, got)
	}
	if !strings.Contains(got, `class="k-browse-chans__item is-active" href="/type">全部`) {
		t.Errorf("active 全部 chip missing:\n%s", got)
	}
}

// TestRenderTypeIndexItemsEscaped asserts the content grid renders each card
// server-side and escaped, with unsafe markup neutralized and no JavaScript.
func TestRenderTypeIndexItemsEscaped(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "看剧站",
		TypeName: "电影",
		Items: []Card{
			{Name: "第一集 <b>危险</b>", URL: "/play/1-1.html"},
			{Name: "第二集 & 续集", URL: "/play/2-1.html"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1-1.html"`) {
		t.Errorf("first-screen item link missing:\n%s", got)
	}
}

// TestRenderTypeIndexCardHrefFallback asserts the v11 content_card fallback:
// an empty card URL falls back to url_play(id,1,1) when id > 0, otherwise "#",
// and never emits an empty href.
func TestRenderTypeIndexCardHrefFallback(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName: "站",
		TypeName: "电影",
		Items: []Card{
			{Name: "有链接", URL: "/play/1-1.html", ID: 1},
			{Name: "空链接有id", ID: 7},
			{Name: "空链接无id"},
		},
	})

	if !strings.Contains(got, `href="/play/1-1.html"`) {
		t.Errorf("resolved card link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/7/1/1.html"`) {
		t.Errorf("card url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card '#' fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderTypeIndexEmptyState asserts the server-rendered empty placeholder
// appears when there are no items, still without JavaScript, and that a custom
// empty_text overrides the default.
func TestRenderTypeIndexEmptyState(t *testing.T) {
	got := render(t, TypeIndexPage{SiteName: "看剧站", TypeName: "电影"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, TypeIndexPage{SiteName: "看剧站", TypeName: "电影", EmptyText: "该分类下暂无影片"})
	if !strings.Contains(custom, `<div class="k-rail-empty">该分类下暂无影片</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderTypeIndexPager asserts prev/next render server-side for a
// non-movie type with multiple pages, with the page numbers clamped correctly,
// the v11 pager aria-label ("下一页"), and the pager empty when only one page.
func TestRenderTypeIndexPager(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName:   "看剧站",
		TypeName:   "剧集",
		Mid:        2,
		Page:       2,
		TotalPages: 3,
		Items:      []Card{{Name: "剧集", URL: "/play/1-1.html"}},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager (with v11 aria-label) missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=1">上一页`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=3">下一页`) {
		t.Errorf("next link missing:\n%s", got)
	}

	single := render(t, TypeIndexPage{
		SiteName: "看剧站", TypeName: "剧集", Mid: 2, Page: 1, TotalPages: 1,
		Items: []Card{{Name: "剧集", URL: "/play/1-1.html"}},
	})
	if strings.Contains(single, "k-pager__btn") {
		t.Errorf("single-page list must not render pager buttons:\n%s", single)
	}
}

// TestRenderTypeIndexPageDefaultsToOne asserts a zero Page resolves to 1
// (v11 `_pg.page|default(1)`) in both the pager position and the
// infinite-scroll data-k-page attribute.
func TestRenderTypeIndexPageDefaultsToOne(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName:   "站",
		TypeName:   "剧集",
		Mid:        2,
		Page:       0,
		TotalPages: 2,
		Items:      []Card{{Name: "剧集", URL: "/play/1-1.html"}},
	})

	if !strings.Contains(got, `<span class="k-pager__now">1 / 2</span>`) {
		t.Errorf("zero page must default to 1 in the pager:\n%s", got)
	}
	if strings.Contains(got, `data-k-page="0"`) {
		t.Errorf("zero page must not leak into data-k-page:\n%s", got)
	}
}

// TestRenderTypeIndexInfiniteScroll asserts a movie type (Mid == 1) with more
// than one page renders the infinite-scroll hook and the v11 load-more hint
// ("加载中…" + data-k-inf-hint) instead of the pager, and that a movie with a
// single page renders neither.
func TestRenderTypeIndexInfiniteScroll(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName:   "看剧站",
		TypeName:   "电影",
		Mid:        1,
		Page:       1,
		TotalPages: 5,
		PerPage:    24,
		Items:      []Card{{Name: "电影", URL: "/play/1-1.html"}},
	})

	if !strings.Contains(got, `data-k-inf-target data-k-infinite`) {
		t.Errorf("infinite-scroll hook missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-endpoint="/api/vods"`) {
		t.Errorf("infinite-scroll endpoint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-page="1"`) || !strings.Contains(got, `data-k-total="5"`) || !strings.Contains(got, `data-k-perpage="24"`) {
		t.Errorf("infinite-scroll pagination attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-loadmore"`) {
		t.Errorf("load-more hint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-inf-hint`) {
		t.Errorf("load-more hint data-k-inf-hint missing:\n%s", got)
	}
	if !strings.Contains(got, "加载中…") {
		t.Errorf("load-more hint text (v11 load_more) missing:\n%s", got)
	}
	if strings.Contains(got, "k-pager__btn") {
		t.Errorf("infinite-scroll movie must not render the pager:\n%s", got)
	}

	single := render(t, TypeIndexPage{
		SiteName: "看剧站", TypeName: "电影", Mid: 1, Page: 1, TotalPages: 1,
		Items: []Card{{Name: "电影", URL: "/play/1-1.html"}},
	})
	if strings.Contains(single, "data-k-infinite") || strings.Contains(single, "k-loadmore") || strings.Contains(single, "k-pager__btn") {
		t.Errorf("single-page movie must render no infinite hook and no pager:\n%s", single)
	}
}

// TestRenderTypeIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as executable
// javascript:).
func TestRenderTypeIndexLinkEscaping(t *testing.T) {
	got := render(t, TypeIndexPage{
		SiteName:  "看剧站",
		TypeName:  "电影",
		BaseURL:   "/type/1.html",
		Canonical: "https://example.test/type/1.html?a=1&b=2",
		Children:  []Category{{Name: "子类", ID: 2, URL: "/type/2.html?x=1&y=2"}},
		Items: []Card{
			{Name: "带参数", URL: "/p/1?x=1&y=2"},
			{Name: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/type/1.html?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/2.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in child href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestTypeIndexPageJSONContract locks the wire shape the internal page API
// must produce for the kanju type index page: the reused field names, the new
// card/child id fields used for the v11 URL fallback, and the omitempty
// behavior. Round-trip through json must preserve the value.
func TestTypeIndexPageJSONContract(t *testing.T) {
	p := TypeIndexPage{
		SiteName:    "看剧站",
		TypeName:    "电影",
		Title:       "电影 - 看剧站",
		Description: "示例描述",
		Canonical:   "https://example.test/type/dianying.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Mid:         1,
		BaseURL:     "/type/dianying.html",
		Children:    []Category{{Name: "动作片", ID: 3, URL: "/type/dongzuo.html"}},
		Years:       []int{2026, 2025},
		Items:       []Card{{Name: "第一集", URL: "/play/1-1.html", ID: 5}},
		Page:        1,
		TotalPages:  2,
		PerPage:     20,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Lock the field names and the card/child id fields the URL fallback reads.
	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"type_name":"电影"`,
		`"mid":1`,
		`"base_url":"/type/dianying.html"`,
		`"children":[{"name":"动作片","id":3,"url":"/type/dongzuo.html"}]`,
		`"years":[2026,2025]`,
		`"items":[{"name":"第一集","url":"/play/1-1.html","id":5}]`,
		`"page":1`,
		`"total_pages":2`,
		`"per_page":20`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
		}
	}

	var back TypeIndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTypeIndexPageCardOmitEmpty locks the omitempty wire behavior for the
// optional card/child id and url fields (an unresolved URL or a zero id must
// serialize away, so the API may omit them).
func TestTypeIndexPageCardOmitEmpty(t *testing.T) {
	p := TypeIndexPage{
		TypeName: "电影",
		Children: []Category{{Name: "空链接", ID: 3}},
		Items:    []Card{{Name: "空链接无id"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"children":[{"name":"空链接","id":3}]`) {
		t.Errorf("child omitempty url not honored:\n%s", s)
	}
	if !strings.Contains(s, `"items":[{"name":"空链接无id"}]`) {
		t.Errorf("card omitempty url/id not honored:\n%s", s)
	}
}

// TestRenderTypeIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("type_index.html"), which is the exact value the
// internal page API must dispatch on once the shared renderer learns theme
// dispatch. A rename here breaks that lookup.
func TestRenderTypeIndexTemplateName(t *testing.T) {
	if tmpl.Name() != "type_index.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "type_index.html")
	}
	if tmpl.Lookup("type_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "type_index.html")
	}
}
