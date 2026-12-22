package plot

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// failWriter returns an error on the first write, so Render must surface the
// write error instead of swallowing it (错误态 contract).
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju 分集剧情搜索页 is a standalone
// HTML document whose header bar, h1, grid and meta are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Title:     "剧情",
		Canonical: "https://example.test/plot/search",
		Robots:    "index,follow",
		Keywords:  "剧情,搜索",
		Items:     []Item{{ID: 1, Name: "第一集", Year: 2026, Area: "大陆"}},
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
	if !strings.Contains(got, "<title>剧情 - 看剧站</title>") {
		t.Errorf("title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">剧情</span>`) {
		t.Errorf("header bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">剧情</h1>`) {
		t.Errorf("h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju k-page shell missing:\n%s", got)
	}
	if strings.Contains(got, `data-k-browse`) {
		t.Errorf("plot/search must not carry the vod browse chrome (data-k-browse):\n%s", got)
	}
	if strings.Contains(got, `k-browse__grid`) {
		t.Errorf("plot/search grid must be plain k-grid, not k-browse__grid:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot/search">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情,搜索">`) {
		t.Errorf("keywords meta missing (seo_meta site fallback):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
}

// TestRenderNoSearchForm is the faithful-absence counterexample: the kanju
// plot/search page (generic list.twig) renders no keyword form and does not
// echo wd anywhere, unlike the default theme.
func TestRenderNoSearchForm(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1, Name: "第一集"}}})

	if strings.Contains(got, "<form") {
		t.Errorf("kanju plot/search must not render a search form:\n%s", got)
	}
	if strings.Contains(got, `name="wd"`) {
		t.Errorf("kanju plot/search must not echo a keyword input:\n%s", got)
	}
}

// TestRenderEscapesContent is the XSS counterexample: card fields must be
// escaped and unsafe URL schemes neutralized by html/template's contextual URL
// filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `合成 <站> "名" & 详情`,
		Title:    `合成 <剧情> "标题" & 详情`,
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", Remarks: "更新中 & 热", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "第二集 & 续集", PicThumb: "/thumb/2.jpg", Href: "javascript:alert(1)"},
			{ID: 3, Name: "危险协议", Pic: "javascript:alert(2)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "更新中 &amp; 热") {
		t.Errorf("ampersand in remarks not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &amp; 更多") {
		t.Errorf("ampersand in sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &amp; 续集") {
		t.Errorf("ampersand in item name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://cdn.test/a.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// pic_thumb is honored as the poster fallback.
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic thumb fallback not rendered:\n%s", got)
	}
	// The title with markup must be escaped in <title>.
	if strings.Contains(got, "<剧情>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "合成 &lt;剧情&gt; &#34;标题&#34; &amp; 详情 - 合成 &lt;站&gt; &#34;名&#34; &amp; 详情") {
		t.Errorf("escaped title with site suffix missing:\n%s", got)
	}
}

// TestRenderLinks asserts card/canonical/alternate links render server-side
// with correct targets and ampersand escaping.
func TestRenderLinks(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Canonical:  "/plot/search?page=2&wd=x",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/plot/search?page=2&wd=x"}},
		Items:      []Item{{ID: 123, Name: "带参数", Year: 2026}},
	})

	// Card default play URL.
	if !strings.Contains(got, `href="/play/123/1/1.html"`) {
		t.Errorf("card play link missing:\n%s", got)
	}
	// Canonical and alternate query escaping.
	if !strings.Contains(got, `<link rel="canonical" href="/plot/search?page=2&amp;wd=x">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot/search?page=2&amp;wd=x">`) {
		t.Errorf("alternate link missing or unescaped:\n%s", got)
	}
}

// TestRenderCardLocksAndMeta asserts vip/coin locks and the year·area meta line
// render faithfully, and are absent when not set.
func TestRenderCardLocksAndMeta(t *testing.T) {
	got := render(t, Page{
		Title: "剧情",
		Items: []Item{
			{ID: 1, Name: "VIP片", VipExclusive: 1, PointsPlay: 50},
			{ID: 2, Name: "积分片", Points: 30, Year: 2025, Area: "美国"},
			{ID: 3, Name: "普通片", Year: 2024},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--vip" title="会员专享"><span>VIP</span></span>`) {
		t.Errorf("vip lock missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 50 金币"><span>50</span></span>`) {
		t.Errorf("coin lock missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 30 金币"><span>30</span></span>`) {
		t.Errorf("points fallback coin lock missing:\n%s", got)
	}
	if !strings.Contains(got, "2025 · 美国") {
		t.Errorf("year · area meta missing:\n%s", got)
	}
	if !strings.Contains(got, "2024") {
		t.Errorf("year-only meta missing:\n%s", got)
	}
	// Two of three items carry locks; the plain item must not.
	if strings.Count(got, "k-lcard__locks") != 2 {
		t.Errorf("expected exactly two k-lcard__locks containers, got %d:\n%s", strings.Count(got, "k-lcard__locks"), got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") {
		t.Errorf("empty page must not render a grid:\n%s", got)
	}
	if strings.Contains(got, "k-pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, Page{SiteName: "看剧站", EmptyText: "暂无剧情"})
	if !strings.Contains(got, `>暂无剧情<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts the plot (non-vod) pager renders prev/next with the
// v11 relative `?page=` hrefs and data-k-page hooks, and is absent on a single
// page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items:    []Item{{ID: 1, Name: "第一集"}},
		Pagination: Pagination{
			Page:       2,
			PerPage:    30,
			Total:      120,
			TotalPages: 4,
		},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-pager__btn" href="?page=1" data-k-page="1">上一页</a>`) {
		t.Errorf("prev pager link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-pager__btn" href="?page=3" data-k-page="3">下一页</a>`) {
		t.Errorf("next pager link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 4</span>`) {
		t.Errorf("pager now indicator missing:\n%s", got)
	}

	// Single page: no pager at all.
	single := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1, Name: "第一集"}}, Pagination: Pagination{Page: 1, TotalPages: 1}})
	if strings.Contains(single, "k-pager") {
		t.Errorf("single page must not render a pager:\n%s", single)
	}

	// Last page: only the prev link renders (no next-page button).
	last := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1, Name: "第一集"}}, Pagination: Pagination{Page: 4, TotalPages: 4}})
	if !strings.Contains(last, `<a class="k-pager__btn" href="?page=3" data-k-page="3">上一页</a>`) {
		t.Errorf("last page must render the prev link:\n%s", last)
	}
	if strings.Contains(last, `href="?page=5"`) {
		t.Errorf("last page must not render a next-page link:\n%s", last)
	}
}

// TestRenderDefaults asserts page-level defaults (lang, title) are applied when
// fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>剧情 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link missing:\n%s", got)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors
// (错误态 contract) instead of swallowing them.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "看剧站", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /plot/search page: exact field names and lossless round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "剧情",
		Lang:        "zh-Hans",
		Description: "分集剧情搜索",
		Keywords:    "剧情,搜索",
		Canonical:   "/plot/search",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/plot/search"}},
		Items: []Item{{
			ID: 1, Name: "第一集", Pic: "/p/1.jpg", PicThumb: "/p/1.t.jpg",
			Remarks: "更新中", Sub: "副题", Blurb: "简介", Year: 2026, Area: "大陆",
			VipExclusive: 1, PointsPlay: 50, Points: 30, Href: "/custom",
		}},
		Pagination: Pagination{Page: 1, PerPage: 30, Total: 120, TotalPages: 4},
		EmptyText:  "暂无剧情",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"alternates"`,
		`"pic_thumb"`, `"type_is_vip_exclusive"`, `"vod_points_play"`,
		`"total_pages"`, `"empty_text"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"Description"`, `"VipExclusive"`, `"PointsPlay"`, `"TotalPages"`, `"PicThumb"`} {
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

// TestItemCardHelpers locks the card field resolution helpers.
func TestItemCardHelpers(t *testing.T) {
	if got := (Item{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Item{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (Item{Pic: "/a.jpg", PicThumb: "/t.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Item{PicThumb: "/t.jpg"}).Poster(); got != "/t.jpg" {
		t.Errorf("Poster fallback = %q, want /t.jpg", got)
	}

	if got := (Item{ID: 7}).CardHref(); got != "/play/7/1/1.html" {
		t.Errorf("CardHref default = %q, want /play/7/1/1.html", got)
	}
	if got := (Item{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// Meta resolution: sub > blurb > year·area > year > area > empty.
	cases := []struct {
		it   Item
		want string
	}{
		{Item{Sub: "副题", Year: 2026, Area: "大陆"}, "副题"},
		{Item{Sub: "正名", Name: "正名", Year: 2026, Area: "大陆"}, "2026 · 大陆"}, // sub == name → derive
		{Item{Blurb: "简介", Name: "正名"}, "简介"},
		{Item{Name: "正名", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
		{Item{Name: "正名", Year: 2026}, "2026"},
		{Item{Name: "正名", Area: "大陆"}, "大陆"},
		{Item{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.it.Meta(); got != c.want {
			t.Errorf("case %d Meta = %q, want %q", i, got, c.want)
		}
	}

	if got := (Item{PointsPlay: 50, Points: 30}).CoinPrice(); got != 50 {
		t.Errorf("CoinPrice = %d, want 50", got)
	}
	if got := (Item{Points: 30}).CoinPrice(); got != 30 {
		t.Errorf("CoinPrice fallback = %d, want 30", got)
	}
	if !(Item{VipExclusive: 1}).HasVip() {
		t.Errorf("HasVip should be true")
	}
	if !(Item{VipExclusive: 1}).HasLock() || !(Item{Points: 1}).HasLock() {
		t.Errorf("HasLock should be true for vip or coins")
	}
	if (Item{}).HasLock() {
		t.Errorf("HasLock should be false when no lock")
	}
}

// TestPagerHelpers locks the pager resolution helpers (page value clamping,
// prev/next clamping).
func TestPagerHelpers(t *testing.T) {
	if got := (Page{}).PageValue(); got != 1 {
		t.Errorf("PageValue empty = %d, want 1", got)
	}
	if got := (Page{Pagination: Pagination{Page: 2, TotalPages: 4}}).PrevPage(); got != 1 {
		t.Errorf("PrevPage = %d, want 1", got)
	}
	if got := (Page{Pagination: Pagination{Page: 1, TotalPages: 4}}).PrevPage(); got != 1 {
		t.Errorf("PrevPage clamp = %d, want 1", got)
	}
	if got := (Page{Pagination: Pagination{Page: 2, TotalPages: 4}}).NextPage(); got != 3 {
		t.Errorf("NextPage = %d, want 3", got)
	}
	if got := (Page{Pagination: Pagination{Page: 4, TotalPages: 4}}).NextPage(); got != 4 {
		t.Errorf("NextPage clamp = %d, want 4", got)
	}
	if (Page{Pagination: Pagination{Page: 1, TotalPages: 4}}).HasPager() != true {
		t.Errorf("HasPager should be true when total > 1")
	}
	if (Page{Pagination: Pagination{Page: 1, TotalPages: 1}}).HasPager() != false {
		t.Errorf("HasPager should be false when single page")
	}
	if (Page{Pagination: Pagination{Page: 2, TotalPages: 4}}).HasPrev() != true {
		t.Errorf("HasPrev should be true on page 2")
	}
	if (Page{Pagination: Pagination{Page: 4, TotalPages: 4}}).HasNext() != false {
		t.Errorf("HasNext should be false on last page")
	}
}
