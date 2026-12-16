package vodshow

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderShowNoJSFirstScreen asserts the lulu vod-show page first screen is
// a standalone HTML document whose title, SEO metadata, title bar, filter
// chips and cards are served server-side, without any <script> dependency.
func TestRenderShowNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "噜噜视频",
		PageTitle:   "全部影片",
		Title:       `合成 <影片> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "影片,合成",
		Canonical:   "https://example.test/vod/show",
		Robots:      "index,follow",
		Children:    []FilterChip{{ID: 1, Name: "电影"}, {ID: 2, Name: "剧集"}},
		Years:       []int{2026, 2025},
		Items:       []Card{{Name: "第一集", URL: "/vod/1.html", Pic: "https://example.test/p/1.jpg", Remarks: "高清", Sub: "2026 · 大陆"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="影片,合成">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">全部影片</h1>`) {
		t.Errorf("page title <h1> missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">返回</a>`) {
		t.Errorf("back link missing or wrong label (v11 page_back = 返回):\n%s", got)
	}
}

// TestRenderShowEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual filtering.
func TestRenderShowEscapesContent(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Items: []Card{
			{Name: "第一集 <b>危险</b>", URL: "/vod/1.html", Pic: "https://example.test/p/1.jpg", Remarks: "高清 <b>!</b>", Sub: "2026 & 大陆"},
			{Name: "危险协议", URL: "javascript:alert(1)", Sub: "第二集 & 续集"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded card markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "高清 &lt;b&gt;!&lt;/b&gt;") {
		t.Errorf("escaped card badge missing:\n%s", got)
	}
	if !strings.Contains(got, "2026 &amp; 大陆") {
		t.Errorf("ampersand in card meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in card meta (no badge) not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderShowFilterChipsTruncatesTo16 locks the v11 `children|slice(0, 16)`
// cap: with 17 children only the first 16 render as ?tid= links and tid=17 must
// not appear.
func TestRenderShowFilterChipsTruncatesTo16(t *testing.T) {
	children := make([]FilterChip, 0, 17)
	for i := 1; i <= 17; i++ {
		children = append(children, FilterChip{ID: i, Name: "分类" + string(rune('0'+i%10))})
	}
	got := render(t, ShowPage{
		SiteName:    "噜噜视频",
		PageTitle:   "全部影片",
		ChannelBase: "/vod/show",
		Children:    children,
	})

	if !strings.Contains(got, `<a class="k-chips__all" href="/vod/show">全部</a>`) {
		t.Errorf("category all-link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/show?tid=1">`) {
		t.Errorf("first category chip missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/show?tid=16">`) {
		t.Errorf("16th category chip missing:\n%s", got)
	}
	if strings.Contains(got, `?tid=17`) {
		t.Errorf("17th category chip must be truncated away (v11 slice(0,16)):\n%s", got)
	}
	if n := strings.Count(got, "?tid="); n != 16 {
		t.Errorf("want exactly 16 category chips, got %d:\n%s", n, got)
	}
}

// TestRenderShowDefaultYears locks the v11 `_years` default: with children
// present and Years unset, the template generates the current year down to
// currentYear-9 (10 links); an explicit Years list wins.
func TestRenderShowDefaultYears(t *testing.T) {
	now := time.Now().Year()
	got := render(t, ShowPage{
		SiteName:    "噜噜视频",
		PageTitle:   "全部影片",
		ChannelBase: "/vod/show",
		Children:    []FilterChip{{ID: 1, Name: "电影"}},
	})

	if !strings.Contains(got, `<span class="k-chips__label">年份</span>`) {
		t.Errorf("year chip label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/show?year=`+strconv.Itoa(now)+`">`+strconv.Itoa(now)+`</a>`) {
		t.Errorf("current-year chip missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/show?year=`+strconv.Itoa(now-9)+`">`+strconv.Itoa(now-9)+`</a>`) {
		t.Errorf("currentYear-9 chip missing:\n%s", got)
	}
	if n := strings.Count(got, "?year="); n != 10 {
		t.Errorf("default year filter must render 10 links, got %d:\n%s", n, got)
	}

	explicit := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Children:  []FilterChip{{ID: 1, Name: "电影"}},
		Years:     []int{2024, 2023},
	})
	if n := strings.Count(explicit, "?year="); n != 2 {
		t.Errorf("explicit Years must be used verbatim (2 links), got %d:\n%s", n, explicit)
	}
	if !strings.Contains(explicit, `href="/vod/show?year=2024">2024</a>`) {
		t.Errorf("explicit year 2024 chip missing:\n%s", explicit)
	}

	noChildren := render(t, ShowPage{SiteName: "噜噜视频", PageTitle: "全部影片"})
	if strings.Contains(noChildren, "k-chips") {
		t.Errorf("filter chips must not render without children:\n%s", noChildren)
	}
}

// TestRenderShowCardLinkFallback locks the v11 content_card.twig href
// resolution: explicit URL wins; otherwise /series/{id} for a series type,
// /play/{id}/1/1.html otherwise; "#" when there is no id at all.
func TestRenderShowCardLinkFallback(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:      "噜噜视频",
		PageTitle:     "全部影片",
		SeriesTypeIDs: []int{5, 7},
		Items: []Card{
			{Name: "有链接", URL: "/vod/1.html"},
			{Name: "剧集", ID: 42, TypeID: 5},
			{Name: "电影", ID: 43, TypeID: 1},
			{Name: "无ID"},
		},
	})

	if !strings.Contains(got, `href="/vod/1.html"`) {
		t.Errorf("explicit URL must win:\n%s", got)
	}
	if !strings.Contains(got, `href="/series/42"`) {
		t.Errorf("series-type card must link to /series/42:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/43/1/1.html"`) {
		t.Errorf("non-series card must fall back to url_play(43,1,1):\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("id-less card must fall back to \"#\":\n%s", got)
	}
}

// TestRenderShowEmptyState asserts an itemless page renders the server-side
// placeholder instead of an empty grid, still without JavaScript.
func TestRenderShowEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频", PageTitle: "全部影片"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, ShowPage{SiteName: "噜噜视频", PageTitle: "全部影片", EmptyText: "暂时没有影片"})
	if !strings.Contains(custom, "暂时没有影片") {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderShowPager asserts prev/next render server-side with rel hints and
// ampersand escaping, that a single page renders no pager, and that page 1
// renders a disabled prev without a link.
func TestRenderShowPager(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Items:     []Card{{Name: "第一集", URL: "/vod/1.html"}},
		Pagination: Pagination{
			Page:       2,
			TotalPages: 3,
			Prev:       "/vod/show?page=1&sort=desc",
			Next:       "/vod/show?page=3&sort=desc",
		},
	})

	if !strings.Contains(got, `rel="prev" href="/vod/show?page=1&amp;sort=desc"`) {
		t.Errorf("prev link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/vod/show?page=3&amp;sort=desc"`) {
		t.Errorf("next link missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__summary">2/3</span>`) {
		t.Errorf("pager summary missing:\n%s", got)
	}

	single := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Items:     []Card{{Name: "第一集", URL: "/vod/1.html"}},
		Pagination: Pagination{
			Page:       1,
			TotalPages: 1,
		},
	})
	if strings.Contains(single, "k-pager") {
		t.Errorf("single-page list must not render a pager:\n%s", single)
	}

	first := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Items:     []Card{{Name: "第一集", URL: "/vod/1.html"}},
		Pagination: Pagination{
			Page:       1,
			TotalPages: 2,
			Next:       "/vod/show?page=2",
		},
	})
	if !strings.Contains(first, `<span class="k-pager__prev is-disabled">上一页</span>`) {
		t.Errorf("page 1 must render a disabled prev, not a link:\n%s", first)
	}
	if !strings.Contains(first, `rel="next" href="/vod/show?page=2"`) {
		t.Errorf("page 1 next link missing:\n%s", first)
	}
}

// TestRenderShowDocumentTitle locks the v11 title block: Title wins when set,
// otherwise PageTitle + " - " + SiteName, otherwise SiteName alone.
func TestRenderShowDocumentTitle(t *testing.T) {
	if got := (ShowPage{Title: "显式标题", PageTitle: "全部影片", SiteName: "噜噜视频"}).DocumentTitle(); got != "显式标题" {
		t.Errorf("explicit Title must win, got %q", got)
	}
	if got := (ShowPage{PageTitle: "全部影片", SiteName: "噜噜视频"}).DocumentTitle(); got != "全部影片 - 噜噜视频" {
		t.Errorf("fallback title composition mismatch, got %q", got)
	}
	if got := (ShowPage{PageTitle: "全部影片"}).DocumentTitle(); got != "全部影片" {
		t.Errorf("no-site fallback mismatch, got %q", got)
	}
	if got := (ShowPage{SiteName: "噜噜视频"}).DocumentTitle(); got != "噜噜视频" {
		t.Errorf("site-only fallback mismatch, got %q", got)
	}
}

// TestRenderShowPosterConditional asserts a poster <img> renders with the
// escaped alt when the card has a usable poster, and that a posterless card
// renders the placeholder poster (v11 content_card.twig always emits an <img>).
func TestRenderShowPosterConditional(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "噜噜视频",
		PageTitle: "全部影片",
		Items: []Card{
			{Name: "第一集 <b>危险</b>", URL: "/vod/1.html", Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{Name: "无图", URL: "/vod/2.html"},
			{Name: "占位标记", URL: "/vod/3.html", Pic: "[db:no-pic]"},
		},
	})

	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if !strings.Contains(got, `alt="第一集 &lt;b&gt;危险&lt;/b&gt;"`) {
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

// TestCardMetaFallback locks the v11 content_card.twig secondary-line
// resolution: Sub, else Blurb, else "year · area"/year/area; empty when Sub
// equals the title and no year/area is available.
func TestCardMetaFallback(t *testing.T) {
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"sub wins", Card{Name: "片名", Sub: "副标题"}, "副标题"},
		{"blurb fallback", Card{Name: "片名", Blurb: "简介"}, "简介"},
		{"year and area", Card{Name: "片名", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
		{"year only", Card{Name: "片名", Year: 2026}, "2026"},
		{"area only", Card{Name: "片名", Area: "大陆"}, "大陆"},
		{"sub equals name falls back", Card{Name: "片名", Sub: "片名", Year: 2025}, "2025"},
		{"nothing", Card{Name: "片名"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestYearsFrom locks the deterministic v11 `_years` generator.
func TestYearsFrom(t *testing.T) {
	got := YearsFrom(2026)
	want := []int{2026, 2025, 2024, 2023, 2022, 2021, 2020, 2019, 2018, 2017}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("YearsFrom(2026) = %v, want %v", got, want)
	}
	if len(YearsFrom(2000)) != 10 {
		t.Errorf("YearsFrom must always return 10 values")
	}
}

// TestFilterChildrenCap locks the slice(0,16) helper.
func TestFilterChildrenCap(t *testing.T) {
	p := ShowPage{Children: []FilterChip{{ID: 1}, {ID: 2}}}
	if got := p.FilterChildren(); len(got) != 2 {
		t.Errorf("fewer than 16 children must pass through, got %d", len(got))
	}
	children := make([]FilterChip, 20)
	for i := range children {
		children[i] = FilterChip{ID: i + 1}
	}
	p.Children = children
	got := p.FilterChildren()
	if len(got) != 16 {
		t.Errorf("FilterChildren must cap at 16, got %d", len(got))
	}
	if got[15].ID != 16 {
		t.Errorf("16th chip must be id 16, got %d", got[15].ID)
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the lulu vod-show page: exact field names, declaration order and
// the nested card/pagination shapes.
func TestShowPageJSONContract(t *testing.T) {
	p := ShowPage{
		SiteName:      "噜噜视频",
		Title:         "全部影片 - 噜噜视频",
		Description:   "全部影片列表",
		Keywords:      "影片,电影,剧集",
		Canonical:     "https://example.test/vod/show",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		PageTitle:     "全部影片",
		ChannelBase:   "/vod/show",
		Children:      []FilterChip{{ID: 1, Name: "电影"}, {ID: 2, Name: "剧集"}},
		Years:         []int{2026, 2025},
		SeriesTypeIDs: []int{5},
		Items: []Card{{
			ID:      42,
			TypeID:  5,
			Name:    "第一集",
			URL:     "/series/42",
			Pic:     "https://example.test/p/1.jpg",
			Remarks: "高清",
			Sub:     "2026 · 大陆",
			Year:    2026,
			Area:    "大陆",
		}},
		Pagination: Pagination{Page: 1, TotalPages: 3, Next: "/vod/show?page=2"},
		EmptyText:  "暂无内容",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"全部影片 - 噜噜视频","description":"全部影片列表","keywords":"影片,电影,剧集","canonical":"https://example.test/vod/show","robots":"index,follow","lang":"zh-Hans","page_title":"全部影片","channel_base":"/vod/show","children":[{"id":1,"name":"电影"},{"id":2,"name":"剧集"}],"years":[2026,2025],"series_type_ids":[5],"items":[{"id":42,"type_id":5,"name":"第一集","url":"/series/42","pic":"https://example.test/p/1.jpg","remarks":"高清","sub":"2026 · 大陆","year":2026,"area":"大陆"}],"pagination":{"page":1,"total_pages":3,"next":"/vod/show?page=2"},"empty_text":"暂无内容"}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
