package website_index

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

// TestRenderNoJSFirstScreen asserts the kanju /website page is a standalone
// HTML document whose header bar, h1 and cards are served server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <网址> "标题" & 详情`
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       title,
		Description: "合成描述",
		Keywords:    "网址,导航",
		Canonical:   "https://example.test/website",
		Items:       []Website{{ID: 1, Name: "示例站"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;网址&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<网址>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju website page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/website">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="网址,导航">`) {
		t.Errorf("keywords meta missing:\n%s", got)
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

// TestRenderDefaults asserts the page-level defaults (title, lang) are applied
// when fields are empty, matching the v11 pt_website/zh-Hans factory
// configuration.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>网址 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">网址</h1>`) {
		t.Errorf("default h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestTitleFallback locks the <title> composition: the page title (explicit
// Title or the "网址" fallback, v11 pt_website) is always joined with
// site.name (v11 _generic/list.twig `{{ _title }} - {{ site.name }}`), and the
// bare title is used when no site name is present.
func TestTitleFallback(t *testing.T) {
	t.Run("custom-title-composes-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "网址导航"})
		if !strings.Contains(got, "<title>网址导航 - 站</title>") {
			t.Errorf("custom title with site suffix missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">网址导航</h1>`) {
			t.Errorf("custom title missing from <h1>:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>网址 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, Page{})
		if !strings.Contains(got, "<title>网址</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Title: "网址",
		Items: []Website{
			{ID: 1, Name: "外文 <b>导航</b>", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "第二个", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>导航</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "外文 &lt;b&gt;导航&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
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
}

// TestRenderCardLinks asserts card links render server-side with the
// url_website fallback and the API-resolved Href override.
func TestRenderCardLinks(t *testing.T) {
	got := render(t, Page{
		Title: "网址",
		Items: []Website{
			{ID: 123, Name: "示例站"},
			{ID: 456, Name: "会员站", Href: "/website/huiyuan.html"},
		},
	})

	if !strings.Contains(got, `href="/website/123.html"`) {
		t.Errorf("card url_website default link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/website/huiyuan.html"`) {
		t.Errorf("card resolved Href override missing:\n%s", got)
	}
}

// TestRenderCardPosterFallback asserts a website without a poster renders the
// built-in placeholder, and one with a poster renders it escaped.
func TestRenderCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		Title: "网址",
		Items: []Website{
			{ID: 1, Name: "有封面", Pic: "/p/1.jpg"},
			{ID: 2, Name: "无封面"},
		},
	})

	if !strings.Contains(got, `src="/p/1.jpg"`) {
		t.Errorf("poster src missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	// The placeholder must be scoped to the single poster-less card.
	if n := strings.Count(got, "placeholder/poster-1.svg"); n != 1 {
		t.Errorf("placeholder poster count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderMetaLine locks the card sub-line: the website subtitle `sub`, or
// the region `area` when sub is empty or equal to the name (v11 content_card
// `_sub` derivation, where a website has no year so only the area branch can
// fire).
func TestRenderMetaLine(t *testing.T) {
	got := render(t, Page{
		Title: "网址",
		Items: []Website{
			{ID: 1, Name: "有副题", Sub: "影视导航"},
			{ID: 2, Name: "有地区", Area: "中国大陆"},
			{ID: 3, Name: "同名副题", Sub: "同名副题"},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__meta">影视导航</span>`) {
		t.Errorf("sub meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">中国大陆</span>`) {
		t.Errorf("area fallback meta missing:\n%s", got)
	}
	// sub == name falls through to the area derivation, which is empty here.
	if n := strings.Count(got, "k-lcard__meta"); n != 2 {
		t.Errorf("expected exactly two meta lines, got %d:\n%s", n, got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{Title: "网址"})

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
	got = render(t, Page{Title: "网址", EmptyText: "暂无网址"})
	if !strings.Contains(got, `>暂无网址<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts prev/next render server-side for a multi-page list
// with page numbers clamped correctly, the v11 `?page=N` link shape, the
// data-k-page hook, and the pager absent on a single page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		Title:      "网址",
		Items:      []Website{{ID: 1, Name: "示例站"}},
		Pagination: Pagination{Page: 2, PerPage: 20, Total: 100, TotalPages: 3},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=1" data-k-page="1">上一页`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=3" data-k-page="3">下一页`) {
		t.Errorf("next link missing:\n%s", got)
	}

	single := render(t, Page{
		Title:      "网址",
		Items:      []Website{{ID: 1, Name: "示例站"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(single, "k-pager__btn") {
		t.Errorf("single-page list must not render pager buttons:\n%s", single)
	}
}

// TestRenderPageDefaultsToOne asserts a zero Page resolves to 1 in the pager
// position and the prev link is clamped away.
func TestRenderPageDefaultsToOne(t *testing.T) {
	got := render(t, Page{
		Title:      "网址",
		Items:      []Website{{ID: 1, Name: "示例站"}},
		Pagination: Pagination{Page: 0, TotalPages: 2},
	})

	if !strings.Contains(got, `<span class="k-pager__now">1 / 2</span>`) {
		t.Errorf("zero page must default to 1 in the pager:\n%s", got)
	}
	if strings.Contains(got, ">上一页") {
		t.Errorf("first page must not render a prev link:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		Title:     "网址",
		Canonical: "/website?page=2&order=hits",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website?page=2&order=hits"},
		},
		Items: []Website{
			{ID: 1, Name: "带参数", Pic: "/p/1.jpg?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="/website?page=2&amp;order=hits">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/website?page=2&amp;order=hits">`) {
		t.Errorf("alternate ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster ampersand not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderAlternates asserts every hreflang alternate renders server-side
// (website supports multiple languages).
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		Title:     "网址",
		Canonical: "/website",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website"},
			{Lang: "en", Href: "/en/website"},
		},
		Items: []Website{{ID: 1, Name: "示例站"}},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/website">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/website">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /website page: exact field names and lossless round-trip,
// including the website list-item shape.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "网址",
		Description: "示例描述",
		Keywords:    "网址,导航",
		Lang:        "zh-Hans",
		Canonical:   "/website",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/website"},
			{Lang: "en", Href: "/en/website"},
		},
		Items: []Website{{
			ID: 1, TypeID: 3, TypeID1: 4, Name: "示例站", Sub: "影视导航",
			En: "example", Letter: "s", Color: "red", Pic: "/p/1.jpg",
			Area: "中国大陆", Lang: "中文", Score: 8.5, Hits: 100, HitsDay: 10,
			HitsWeek: 50, HitsMonth: 80, UpdatedAt: "2026-12-17 10:00:00",
			Href: "/website/1.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 100, TotalPages: 5},
		EmptyText:  "暂无网址",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"alternates"`,
		`"type_id"`, `"type_id_1"`, `"sub"`, `"en"`, `"letter"`, `"color"`,
		`"pic"`, `"area"`, `"lang"`, `"score":8.5`, `"hits"`, `"hits_day"`,
		`"hits_week"`, `"hits_month"`, `"updated_at"`, `"total_pages"`,
		`"empty_text"`, `"href"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"TotalPages"`, `"HitsDay"`, `"UpdatedAt"`, `"DisplayName"`} {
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
		Title: "网址",
		Items: []Website{{ID: 1, Name: "示例站"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, `"site_name"`) || strings.Contains(s, `"description"`) || strings.Contains(s, `"keywords"`) || strings.Contains(s, `"href"`) || strings.Contains(s, `"type_id"`) || strings.Contains(s, `"area"`) {
		t.Errorf("omitempty optional fields not honored:\n%s", s)
	}
	if !strings.Contains(s, `"items":[{"id":1,"name":"示例站"}]`) {
		t.Errorf("minimal item shape wrong:\n%s", s)
	}
}

// TestWebsiteCardHelpers locks the card field resolution helpers.
func TestWebsiteCardHelpers(t *testing.T) {
	if got := (Website{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Website{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (Website{Pic: "/a.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Website{}).Poster(); got != "" {
		t.Errorf("Poster empty = %q, want empty", got)
	}

	if got := (Website{ID: 7}).CardHref(); got != "/website/7.html" {
		t.Errorf("CardHref default = %q, want /website/7.html", got)
	}
	if got := (Website{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Website{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// Meta resolution: sub wins; sub empty or == name falls through to area
	// (a website has no year, so the year branch never fires).
	cases := []struct {
		w    Website
		want string
	}{
		{Website{Sub: "影视导航", Area: "中国大陆"}, "影视导航"},
		{Website{Sub: "正名", Name: "正名", Area: "中国大陆"}, "中国大陆"},
		{Website{Name: "正名", Area: "中国大陆"}, "中国大陆"},
		{Website{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.w.Meta(); got != c.want {
			t.Errorf("case %d Meta = %q, want %q", i, got, c.want)
		}
	}
}

// TestPageHelpers locks the page-level pagination helpers.
func TestPageHelpers(t *testing.T) {
	p := Page{Pagination: Pagination{Page: 2, TotalPages: 3}}
	if !p.HasPager() {
		t.Errorf("HasPager should be true when total_pages > 1")
	}
	if (Page{}).HasPager() {
		t.Errorf("HasPager should be false when total_pages <= 1")
	}
	if got := p.PageValue(); got != 2 {
		t.Errorf("PageValue = %d, want 2", got)
	}
	if got := (Page{}).PageValue(); got != 1 {
		t.Errorf("PageValue default = %d, want 1", got)
	}
	if got := p.PrevPage(); got != 1 {
		t.Errorf("PrevPage = %d, want 1", got)
	}
	if got := (Page{}).PrevPage(); got != 1 {
		t.Errorf("PrevPage clamped = %d, want 1", got)
	}
	if got := p.NextPage(); got != 3 {
		t.Errorf("NextPage = %d, want 3", got)
	}
	if got := (Page{Pagination: Pagination{Page: 3, TotalPages: 3}}).NextPage(); got != 3 {
		t.Errorf("NextPage clamped = %d, want 3", got)
	}
	if got := (Pagination{PerPage: 0}).PerPageOr(); got != 20 {
		t.Errorf("PerPageOr default = %d, want 20", got)
	}
	if got := (Pagination{PerPage: 30}).PerPageOr(); got != 30 {
		t.Errorf("PerPageOr = %d, want 30", got)
	}
}

// TestDefaultWebsiteURL locks the factory-default url_rule.website address
// shape.
func TestDefaultWebsiteURL(t *testing.T) {
	if got := DefaultWebsiteURL(42); got != "/website/42.html" {
		t.Errorf("DefaultWebsiteURL = %q, want /website/42.html", got)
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
