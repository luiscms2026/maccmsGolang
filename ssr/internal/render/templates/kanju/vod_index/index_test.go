package kanjuvodindex

import (
	"encoding/json"
	"io"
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

// TestRenderNoJSFirstScreen asserts the kanju /vod page is a standalone HTML
// document whose header bar, h1, filters and cards are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <影片> "标题" & 详情`
	got := render(t, Page{
		SiteName:  "看剧站",
		Title:     title,
		Canonical: "https://example.test/vod",
		Children:  []Channel{{ID: 1, En: "movie", Name: "电影"}},
		Years:     []int{2026, 2025},
		Items:     []Item{{ID: 1, Name: "第一集", Year: 2026, Area: "大陆"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-browse" data-k-browse="vod">`) {
		t.Errorf("kanju browse page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Title: "视频",
		Items: []Item{
			{ID: 1, Name: "第一集 <b>危险</b>", Remarks: "更新中 & 热", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "第二集", PicThumb: "/thumb/2.jpg", Href: "javascript:alert(1)"},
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
	if !strings.Contains(got, `src="https://cdn.test/a.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in poster src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// pic_thumb is honored as the poster fallback.
	if !strings.Contains(got, "第二集") {
		t.Errorf("name not rendered:\n%s", got)
	}
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic thumb fallback not rendered:\n%s", got)
	}
}

// TestRenderLinks asserts channel/year/card/canonical/alternate links render
// server-side with correct targets and ampersand escaping.
func TestRenderLinks(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       "视频",
		Canonical:   "/vod?page=2&order=time",
		ChannelBase: "/vod",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod?page=2&order=time"}},
		Children: []Channel{
			{ID: 1, En: "movie", Name: "电影"},
			{ID: 2, Name: "无en频道"},
		},
		Years: []int{2026},
		Items: []Item{{ID: 123, Name: "带参数", Year: 2026}},
	})

	// Channel top-nav: en → factory url_type; no en → ?tid=.
	if !strings.Contains(got, `<a class="k-browse-chans__item" href="/type/movie.html">电影</a>`) {
		t.Errorf("channel url_type link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-browse-chans__item" href="/vod?tid=2">无en频道</a>`) {
		t.Errorf("channel ?tid fallback link missing:\n%s", got)
	}
	// Filter chips always use ?tid=.
	if !strings.Contains(got, `<a href="/vod?tid=1">电影</a>`) {
		t.Errorf("filter chip ?tid link missing:\n%s", got)
	}
	// Year filter.
	if !strings.Contains(got, `<a href="/vod?year=2026">2026</a>`) {
		t.Errorf("year filter link missing:\n%s", got)
	}
	// Card default play URL.
	if !strings.Contains(got, `href="/play/123/1/1.html"`) {
		t.Errorf("card play link missing:\n%s", got)
	}
	// Canonical and alternate query escaping.
	if !strings.Contains(got, `<link rel="canonical" href="/vod?page=2&amp;order=time">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod?page=2&amp;order=time">`) {
		t.Errorf("alternate link missing or unescaped:\n%s", got)
	}
}

// TestRenderCardLocksAndMeta asserts vip/coin locks and the year·area meta line
// render faithfully, and are absent when not set.
func TestRenderCardLocksAndMeta(t *testing.T) {
	got := render(t, Page{
		Title: "视频",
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
// placeholder and no grid or load-more, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{Title: "视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-browse__grid") {
		t.Errorf("empty page must not render a grid:\n%s", got)
	}
	if strings.Contains(got, "k-loadmore") {
		t.Errorf("empty page must not render load-more:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, Page{Title: "视频", EmptyText: "暂无影片"})
	if !strings.Contains(got, `>暂无影片<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderInfiniteScroll asserts the infinite-scroll hint only appears when
// total_pages > 1 (v11 _inf_on), and carries the pagination data attributes.
func TestRenderInfiniteScroll(t *testing.T) {
	got := render(t, Page{
		Title:      "视频",
		Items:      []Item{{ID: 1, Name: "第一集"}},
		Pagination: Pagination{Page: 2, PerPage: 20, Total: 100, TotalPages: 5},
	})

	if !strings.Contains(got, `data-k-infinite data-k-endpoint="/api/vods"`) {
		t.Errorf("infinite-scroll hint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-page="2"`) || !strings.Contains(got, `data-k-total="5"`) || !strings.Contains(got, `data-k-perpage="20"`) {
		t.Errorf("pagination data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-inf-hint`) {
		t.Errorf("load-more hint missing:\n%s", got)
	}

	// Single page: no infinite hint, no load-more.
	single := render(t, Page{Title: "视频", Items: []Item{{ID: 1, Name: "第一集"}}, Pagination: Pagination{TotalPages: 1}})
	if strings.Contains(single, "data-k-infinite") || strings.Contains(single, "k-loadmore") {
		t.Errorf("single page must not render infinite-scroll hint:\n%s", single)
	}
}

// TestRenderMeta asserts the SEO metadata (title/description/keywords/canonical)
// and the v11 kanju base-shell referrer/theme-color meta render server-side and
// are escaped contextually (v11 layout/base.twig + widget/seo_meta.twig).
func TestRenderMeta(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       "视频",
		Description: `合成 <影片> 描述 & "详情"`,
		Keywords:    "电影, 动作 & 冒险",
		Robots:      "index,follow",
		Canonical:   "https://example.test/vod",
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影, 动作 &amp; 冒险">`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成 &lt;影片&gt; 描述 &amp; &#34;详情&#34;">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if strings.Contains(got, "<影片> 描述") {
		t.Errorf("raw description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>视频 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}

	// Empty description/keywords must not emit empty meta tags.
	bare := render(t, Page{Title: "视频"})
	if strings.Contains(bare, `name="description"`) || strings.Contains(bare, `name="keywords"`) {
		t.Errorf("empty description/keywords must not emit meta tags:\n%s", bare)
	}
}

// TestRenderErrorState asserts the error state takes precedence over both the
// grid and the empty state: when Error is set, the page renders a controlled
// error block and never renders cards, the infinite-scroll hint or the empty
// state, still without JavaScript.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Error:    "影片列表加载失败，请稍后重试",
		Items: []Item{
			{ID: 1, Name: "第一集"},
		},
		Pagination: Pagination{Page: 1, TotalPages: 2},
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">影片列表加载失败，请稍后重试</div>`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if strings.Contains(got, "k-browse__grid") {
		t.Errorf("error page must not render the card grid:\n%s", got)
	}
	if strings.Contains(got, "data-k-infinite") || strings.Contains(got, "k-loadmore") {
		t.Errorf("error page must not render the infinite-scroll hint:\n%s", got)
	}
	if strings.Contains(got, "k-rail-empty") {
		t.Errorf("error page must not render the empty state:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">视频</h1>`) {
		t.Errorf("error page must keep the title bar:\n%s", got)
	}
}

// TestRenderEscapesErrorState is the XSS counter-example for the error state:
// a hostile error message must not inject markup.
func TestRenderEscapesErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Error:    `加载失败 <b>危险</b> & "重试"`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("error-state markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `加载失败 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;重试&#34;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// failingWriter errors on every Write, mirroring the SSR handler's controlled
// 502 path: a render error must propagate to the caller, not be swallowed.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// TestRenderErrorPropagation locks the render error path: when the writer
// fails, Render must surface the error (the SSR handler maps it to a 502
// controlled error page; the template slice itself does not render an error
// page for a transport failure, matching v11 which has no template-level error
// state for transport failures).
func TestRenderErrorPropagation(t *testing.T) {
	if err := Render(failingWriter{}, Page{SiteName: "看剧站"}); err == nil {
		t.Fatal("Render must propagate a writer error, got nil")
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /vod page: exact field names and lossless round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "视频",
		Description: "电影电视剧在线观看",
		Keywords:    "电影,电视剧",
		Lang:        "zh-Hans",
		Canonical:   "/vod",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod"}},
		ChannelBase: "/vod",
		Children:    []Channel{{ID: 1, En: "movie", Name: "电影"}},
		Years:       []int{2026, 2025},
		Items: []Item{{
			ID: 1, Name: "第一集", Pic: "/p/1.jpg", PicThumb: "/p/1.t.jpg",
			Remarks: "更新中", Year: 2026, Area: "大陆", VipExclusive: 1, PointsPlay: 50,
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 100, TotalPages: 5},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"channel_base"`, `"alternates"`, `"children"`,
		`"description"`, `"keywords"`,
		`"type_is_vip_exclusive"`, `"vod_points_play"`, `"total_pages"`,
		`"pic_thumb"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"ChannelBase"`, `"Description"`, `"Keywords"`, `"VipExclusive"`, `"PointsPlay"`, `"TotalPages"`, `"NameFallback"`} {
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

// TestYearFilter locks the descending 10-year range (v11 range(now, now-9)).
func TestYearFilter(t *testing.T) {
	got := YearFilter(2026)
	want := []int{2026, 2025, 2024, 2023, 2022, 2021, 2020, 2019, 2018, 2017}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("YearFilter = %v, want %v", got, want)
	}
	if len(got) != 10 {
		t.Errorf("YearFilter len = %d, want 10", len(got))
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

// TestChannelHrefOr locks the channel navigation URL resolution.
func TestChannelHrefOr(t *testing.T) {
	if got := (Channel{ID: 1, En: "movie"}).HrefOr("/vod"); got != "/type/movie.html" {
		t.Errorf("HrefOr en = %q, want /type/movie.html", got)
	}
	if got := (Channel{ID: 2}).HrefOr("/vod"); got != "/vod?tid=2" {
		t.Errorf("HrefOr no-en = %q, want /vod?tid=2", got)
	}
	if got := (Channel{ID: 1, En: "movie", Href: "/custom"}).HrefOr("/vod"); got != "/custom" {
		t.Errorf("HrefOr override = %q, want /custom", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, channel base, title
// fallback) are applied when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>视频 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/vod">全部</a>`) {
		t.Errorf("default channel base '全部' link missing:\n%s", got)
	}
}
