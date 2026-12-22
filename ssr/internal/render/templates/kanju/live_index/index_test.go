package kanjuliveindex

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

// TestRenderNoJSFirstScreen asserts the kanju /live page is a standalone HTML
// document whose header bar, h1 and category filter are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <直播> "标题" & 详情`
	got := render(t, Page{
		SiteName:       "看剧站",
		Title:          title,
		Canonical:      "https://example.test/live",
		LiveCategories: []LiveCategory{{ID: 1, Name: "央视", En: "cctv"}},
		CateID:         1,
		Items:          []LiveItem{{ID: 1, Name: "CCTV-1"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;直播&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<直播>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju live page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
}

// TestRenderMetadata asserts the SEO description/keywords meta render for the
// list page (v11 seo_meta.twig fallback to site_config().description/keywords)
// and are contextually escaped; empty values emit no meta tag.
func TestRenderMetadata(t *testing.T) {
	got := render(t, Page{
		Title:       "直播",
		Description: `综合 <直播> "频道" & 节目单`,
		Keywords:    "直播,频道,央视",
		Canonical:   "https://example.test/live",
	})

	if !strings.Contains(got, `<meta name="description" content="综合 &lt;直播&gt; &#34;频道&#34; &amp; 节目单">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="直播,频道,央视">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if strings.Contains(got, "<直播>") {
		t.Errorf("raw description markup was not escaped:\n%s", got)
	}

	// Empty description/keywords emit no meta tag.
	empty := render(t, Page{Title: "直播"})
	if strings.Contains(empty, `<meta name="description"`) || strings.Contains(empty, `<meta name="keywords"`) {
		t.Errorf("empty SEO fields must not render meta tags:\n%s", empty)
	}
}

// TestRenderHeadMetas asserts the referrer/theme-color/robots head metas (part
// of the kanju base layout head) are emitted when set.
func TestRenderHeadMetas(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Robots:   "index,follow",
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (title, lang, live base)
// are applied when fields are empty, matching the v11 pt_live/zh-Hans factory
// configuration.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>直播 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">直播</h1>`) {
		t.Errorf("default h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 1, Name: "CCTV-1 <b>危险</b>", Sub: "综合 & 高清", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "CCTV-2", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "CCTV-1 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "综合 &amp; 高清") {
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
}

// TestRenderCategoryFilter asserts the category filter renders each enabled
// category server-side with the current category (cate_id) marked active, and
// is omitted when there are no categories.
func TestRenderCategoryFilter(t *testing.T) {
	got := render(t, Page{
		Title:          "直播",
		LiveBase:       "/live",
		LiveCategories: []LiveCategory{{ID: 1, Name: "央视", En: "cctv"}, {ID: 2, Name: "卫视", En: "weishi"}},
		CateID:         2,
		Items:          []LiveItem{{ID: 1, Name: "CCTV-1"}},
	})

	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="直播分类" data-k-filter>`) {
		t.Errorf("category filter nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/live?cate_id=1">央视</a>`) {
		t.Errorf("category 央视 link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/live?cate_id=2" class="is-active" aria-current="true">卫视</a>`) {
		t.Errorf("active category 卫视 link missing:\n%s", got)
	}
	// Exactly one category carries the active marker.
	if n := strings.Count(got, "is-active"); n != 1 {
		t.Errorf("expected exactly one active category, got %d:\n%s", n, got)
	}

	empty := render(t, Page{Title: "直播", Items: []LiveItem{{ID: 1, Name: "CCTV-1"}}})
	if strings.Contains(empty, "k-chips--filters") {
		t.Errorf("no-category page must not render the filter nav:\n%s", empty)
	}
}

// TestRenderCategoryLinkEscaping asserts the category query link escapes
// ampersands and unsafe schemes in a pre-resolved base.
func TestRenderCategoryLinkEscaping(t *testing.T) {
	got := render(t, Page{
		Title:          "直播",
		Canonical:      "/live?cate_id=1&page=2",
		LiveBase:       "/zh-Hans/live",
		LiveCategories: []LiveCategory{{ID: 1, Name: "央视"}},
		CateID:         1,
	})

	if !strings.Contains(got, `<link rel="canonical" href="/live?cate_id=1&amp;page=2">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/zh-Hans/live?cate_id=1" class="is-active"`) {
		t.Errorf("lang-prefixed category link missing:\n%s", got)
	}
}

// TestRenderCardLinks asserts card links render server-side with the
// url_live fallback and the API-resolved Href override.
func TestRenderCardLinks(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 123, Name: "CCTV-1"},
			{ID: 456, Name: "CCTV-2", Href: "/live/cctv2.html"},
		},
	})

	if !strings.Contains(got, `href="/live/123.html"`) {
		t.Errorf("card url_live default link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/cctv2.html"`) {
		t.Errorf("card resolved Href override missing:\n%s", got)
	}
}

// TestRenderCardPosterFallback asserts a channel without a poster renders the
// built-in placeholder, and one with a poster renders it escaped.
func TestRenderCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		Title: "直播",
		Items: []LiveItem{
			{ID: 1, Name: "有台标", Pic: "/p/1.jpg"},
			{ID: 2, Name: "无台标"},
		},
	})

	if !strings.Contains(got, `src="/p/1.jpg"`) {
		t.Errorf("poster src missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	// The placeholder must be scoped to the second (poster-less) card.
	if n := strings.Count(got, "placeholder/poster-1.svg"); n != 1 {
		t.Errorf("placeholder poster count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{Title: "直播"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-live__grid") {
		t.Errorf("empty page must not render a grid:\n%s", got)
	}
	if strings.Contains(got, "k-pager") {
		t.Errorf("empty page must not render a pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	// Custom empty text is honored.
	got = render(t, Page{Title: "直播", EmptyText: "暂无直播频道"})
	if !strings.Contains(got, `>暂无直播频道<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts prev/next render server-side for a multi-page list
// with page numbers clamped correctly, and the pager is absent on a single
// page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 2, PerPage: 48, Total: 100, TotalPages: 3},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live?page=1">上一页`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live?page=3">下一页`) {
		t.Errorf("next link missing:\n%s", got)
	}

	single := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(single, "k-pager__btn") {
		t.Errorf("single-page list must not render pager buttons:\n%s", single)
	}
}

// TestRenderPagerPreservesCateID asserts the pager keeps the current cate_id
// filter in its links (v11 default live_index `page_url`
// `?cate_id={cate}&page={n}`), so paging a non-default category never falls
// back to the first enabled category.
func TestRenderPagerPreservesCateID(t *testing.T) {
	got := render(t, Page{
		Title:      "直播",
		LiveBase:   "/live",
		CateID:     7,
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 2, PerPage: 48, Total: 100, TotalPages: 3},
	})

	if !strings.Contains(got, `href="/live?cate_id=7&amp;page=1">上一页`) {
		t.Errorf("prev link must preserve cate_id:\n%s", got)
	}
	if !strings.Contains(got, `href="/live?cate_id=7&amp;page=3">下一页`) {
		t.Errorf("next link must preserve cate_id:\n%s", got)
	}

	// CateID == 0 (no category) falls back to the bare page query.
	got = render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 2, TotalPages: 3},
	})
	if !strings.Contains(got, `href="/live?page=1">上一页`) {
		t.Errorf("no-category prev link wrong:\n%s", got)
	}
	if strings.Contains(got, "cate_id") {
		t.Errorf("no-category pager must not carry cate_id:\n%s", got)
	}
}

// TestRenderPageDefaultsToOne asserts a zero Page resolves to 1 in the pager
// position and the prev link is clamped away.
func TestRenderPageDefaultsToOne(t *testing.T) {
	got := render(t, Page{
		Title:      "直播",
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
		Pagination: Pagination{Page: 0, TotalPages: 2},
	})

	if !strings.Contains(got, `<span class="k-pager__now">1 / 2</span>`) {
		t.Errorf("zero page must default to 1 in the pager:\n%s", got)
	}
	if strings.Contains(got, ">上一页") {
		t.Errorf("first page must not render a prev link:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /live page: exact field names and lossless round-trip,
// including the delivered live-category and live list-item shapes.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "直播",
		Description: "综合频道直播",
		Keywords:    "直播,央视",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Canonical:   "/live",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/live"},
		},
		LiveBase: "/live",
		LiveCategories: []LiveCategory{
			{ID: 1, Name: "央视", En: "cctv", Pic: "/p/cctv.jpg"},
		},
		CateID: 1,
		Items: []LiveItem{{
			ID: 1, CateID: 1, Name: "CCTV-1", Sub: "综合", En: "cctv1",
			Pic: "/p/1.jpg", Blurb: "综合频道", Hits: 100, HitsDay: 10,
			HitsWeek: 50, HitsMonth: 80, UpdatedAt: "2026-12-17 10:00:00",
			Href: "/live/1.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 48, Total: 100, TotalPages: 3},
		EmptyText:  "暂无直播频道",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"robots"`, `"live_base"`,
		`"alternates"`, `"live_categories"`, `"cate_id"`, `"cate_id":1`,
		`"hits_day"`, `"hits_week"`, `"hits_month"`, `"updated_at"`,
		`"total_pages"`, `"empty_text"`, `"href"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"Description"`, `"Keywords"`, `"LiveBase"`, `"CateID"`, `"TotalPages"`, `"HitsDay"`, `"UpdatedAt"`} {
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

// TestPageOmitEmpty locks the omitempty wire behavior for optional scalar
// fields and the optional Href override.
func TestPageOmitEmpty(t *testing.T) {
	p := Page{
		Title: "直播",
		Items: []LiveItem{{ID: 1, Name: "CCTV-1"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, `"site_name"`) || strings.Contains(s, `"live_base"`) || strings.Contains(s, `"description"`) || strings.Contains(s, `"keywords"`) || strings.Contains(s, `"href"`) {
		t.Errorf("omitempty optional fields not honored:\n%s", s)
	}
	if !strings.Contains(s, `"items":[{"id":1,"name":"CCTV-1"}]`) {
		t.Errorf("minimal item shape wrong:\n%s", s)
	}
}

// TestItemCardHelpers locks the card field resolution helpers.
func TestItemCardHelpers(t *testing.T) {
	if got := (LiveItem{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (LiveItem{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (LiveItem{Pic: "/a.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}

	if got := (LiveItem{ID: 7}).CardHref(); got != "/live/7.html" {
		t.Errorf("CardHref default = %q, want /live/7.html", got)
	}
	if got := (LiveItem{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (LiveItem{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// Meta resolution: sub > blurb > empty; sub == name falls through to the
	// year·area derivation, which for live items (no year/area) is empty.
	cases := []struct {
		it   LiveItem
		want string
	}{
		{LiveItem{Sub: "综合", Blurb: "简介"}, "综合"},
		{LiveItem{Sub: "正名", Name: "正名", Blurb: "简介"}, ""},
		{LiveItem{Name: "正名", Blurb: "简介"}, "简介"},
		{LiveItem{Name: "正名", Blurb: "正名"}, ""},
		{LiveItem{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.it.Meta(); got != c.want {
			t.Errorf("case %d Meta = %q, want %q", i, got, c.want)
		}
	}
}

// TestCategoryHelpers locks the category href and active-state helpers.
func TestCategoryHelpers(t *testing.T) {
	p := Page{LiveBase: "/zh-Hans/live", CateID: 2}
	if got := p.CategoryHref(LiveCategory{ID: 1}); got != "/zh-Hans/live?cate_id=1" {
		t.Errorf("CategoryHref = %q, want /zh-Hans/live?cate_id=1", got)
	}
	if got := (Page{}).CategoryHref(LiveCategory{ID: 3}); got != "/live?cate_id=3" {
		t.Errorf("CategoryHref default base = %q, want /live?cate_id=3", got)
	}
	if !p.IsActiveCate(LiveCategory{ID: 2}) {
		t.Errorf("IsActiveCate(2) should be true")
	}
	if p.IsActiveCate(LiveCategory{ID: 1}) {
		t.Errorf("IsActiveCate(1) should be false")
	}
}

// TestPageURLHelpers locks the pager link composition, including the cate_id
// filter preservation.
func TestPageURLHelpers(t *testing.T) {
	p := Page{LiveBase: "/zh-Hans/live", CateID: 7}
	if got := p.PageURL(3); got != "/zh-Hans/live?cate_id=7&page=3" {
		t.Errorf("PageURL with cate = %q, want /zh-Hans/live?cate_id=7&page=3", got)
	}
	if got := (Page{}).PageURL(2); got != "/live?page=2" {
		t.Errorf("PageURL no cate = %q, want /live?page=2", got)
	}
}

// TestDefaultLiveURL locks the factory-default url_rule.live address shape.
func TestDefaultLiveURL(t *testing.T) {
	if got := DefaultLiveURL(42); got != "/live/42.html" {
		t.Errorf("DefaultLiveURL = %q, want /live/42.html", got)
	}
}

// TestListSizeConstant locks the v11 Live::LIST_SIZE contract (48), matching
// the default live_index behaviour.
func TestListSizeConstant(t *testing.T) {
	if ListSize != 48 {
		t.Errorf("ListSize = %d, want 48 (v11 Live::LIST_SIZE)", ListSize)
	}
}

// TestTitleFallback locks the <title> composition: the page title (explicit
// Title or the "直播" fallback, v11 pt_live) is always joined with site.name
// (v11 _generic/list.twig `{{ _title }} - {{ site.name }}`), and the bare
// title is used when no site name is present.
func TestTitleFallback(t *testing.T) {
	t.Run("custom-title-composes-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "电视直播"})
		if !strings.Contains(got, "<title>电视直播 - 站</title>") {
			t.Errorf("custom title with site suffix missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">电视直播</h1>`) {
			t.Errorf("custom title missing from <h1>:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>直播 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, Page{})
		if !strings.Contains(got, "<title>直播</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderAlternates asserts the single default-language alternate link
// renders (live does not support multiple languages).
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		Title:      "直播",
		Canonical:  "/zh-Hans/live",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/live"}},
		Items:      []LiveItem{{ID: 1, Name: "CCTV-1"}},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/live">`) {
		t.Errorf("alternate link missing:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("index.html"), which is the exact value the internal page API
// must dispatch on once the shared renderer learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if pageTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", pageTmpl.Name(), "index.html")
	}
	if pageTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}
