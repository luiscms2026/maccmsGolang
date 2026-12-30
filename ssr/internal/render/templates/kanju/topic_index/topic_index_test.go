package topic_index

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

// TestRenderNoJSFirstScreen asserts the kanju /topic page is a standalone HTML
// document whose header bar, h1 and cards are served server-side, escaped,
// with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <专题> "标题" & 详情`
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       title,
		Description: "合成描述",
		Keywords:    "专题,合集",
		Canonical:   "https://example.test/topic",
		Items:       []Topic{{ID: 1, Name: "周年精选"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;专题&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<专题>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju topic page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/topic">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="专题,合集">`) {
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
// when fields are empty, matching the v11 pt_topic/zh-Hans factory
// configuration.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>专题 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">专题</h1>`) {
		t.Errorf("default h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestTitleFallback locks the <title> composition: the page title (explicit
// Title or the "专题" fallback, v11 pt_topic) is always joined with site.name
// (v11 _generic/list.twig `{{ _title }} - {{ site.name }}`), and the bare
// title is used when no site name is present.
func TestTitleFallback(t *testing.T) {
	t.Run("custom-title-composes-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "精选合集"})
		if !strings.Contains(got, "<title>精选合集 - 站</title>") {
			t.Errorf("custom title with site suffix missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">精选合集</h1>`) {
			t.Errorf("custom title missing from <h1>:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>专题 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, Page{})
		if !strings.Contains(got, "<title>专题</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		Title: "专题",
		Items: []Topic{
			{ID: 1, Name: "周年 <b>精选</b>", Remarks: "更新 & 热", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "第二部", Href: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>精选</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "周年 &lt;b&gt;精选&lt;/b&gt;") {
		t.Errorf("escaped item name missing:\n%s", got)
	}
	if !strings.Contains(got, "更新 &amp; 热") {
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
}

// TestRenderCardLinks asserts card links render server-side with the
// url_topic fallback and the API-resolved Href override.
func TestRenderCardLinks(t *testing.T) {
	got := render(t, Page{
		Title: "专题",
		Items: []Topic{
			{ID: 123, Name: "周年精选"},
			{ID: 456, Name: "会员特辑", Href: "/topic/huiyuan.html"},
		},
	})

	if !strings.Contains(got, `href="/topic/123.html"`) {
		t.Errorf("card url_topic default link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/topic/huiyuan.html"`) {
		t.Errorf("card resolved Href override missing:\n%s", got)
	}
}

// TestRenderCardPosterFallback asserts a topic without a poster renders the
// built-in placeholder, and one with a poster or pic_thumb renders it escaped.
func TestRenderCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		Title: "专题",
		Items: []Topic{
			{ID: 1, Name: "有封面", Pic: "/p/1.jpg"},
			{ID: 2, Name: "有缩略图", PicThumb: "/thumb/2.jpg"},
			{ID: 3, Name: "无封面"},
		},
	})

	if !strings.Contains(got, `src="/p/1.jpg"`) {
		t.Errorf("poster src missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/thumb/2.jpg"`) {
		t.Errorf("pic_thumb fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	// The placeholder must be scoped to the single poster-less card.
	if n := strings.Count(got, "placeholder/poster-1.svg"); n != 1 {
		t.Errorf("placeholder poster count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderRemarksBadge asserts the remarks badge renders for topics that
// carry it and is absent otherwise.
func TestRenderRemarksBadge(t *testing.T) {
	got := render(t, Page{
		Title: "专题",
		Items: []Topic{
			{ID: 1, Name: "有标记", Remarks: "推荐"},
			{ID: 2, Name: "无标记"},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__badge">推荐</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if n := strings.Count(got, "k-lcard__badge"); n != 1 {
		t.Errorf("expected exactly one remarks badge, got %d:\n%s", n, got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{Title: "专题"})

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
	got = render(t, Page{Title: "专题", EmptyText: "暂无专题"})
	if !strings.Contains(got, `>暂无专题<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts prev/next render server-side for a multi-page list
// with page numbers clamped correctly, the v11 `?page=N` link shape, the
// data-k-page hook, and the pager absent on a single page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		Title:      "专题",
		Items:      []Topic{{ID: 1, Name: "周年精选"}},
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
		Title:      "专题",
		Items:      []Topic{{ID: 1, Name: "周年精选"}},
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
		Title:      "专题",
		Items:      []Topic{{ID: 1, Name: "周年精选"}},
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
		Title:     "专题",
		Canonical: "/topic?page=2&order=hits",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic?page=2&order=hits"},
		},
		Items: []Topic{
			{ID: 1, Name: "带参数", Pic: "/p/1.jpg?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="/topic?page=2&amp;order=hits">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/topic?page=2&amp;order=hits">`) {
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
// (topic supports multiple languages).
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		Title:     "专题",
		Canonical: "/topic",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic"},
			{Lang: "en", Href: "/en/topic"},
		},
		Items: []Topic{{ID: 1, Name: "周年精选"}},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/topic">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/topic">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /topic page: exact field names and lossless round-trip,
// including the topic list-item shape.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "专题",
		Description: "示例描述",
		Keywords:    "专题,合集",
		Lang:        "zh-Hans",
		Canonical:   "/topic",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/topic"},
			{Lang: "en", Href: "/en/topic"},
		},
		Items: []Topic{{
			ID: 1, Name: "周年精选", En: "anniversary", Sub: "副题", Letter: "z",
			Color: "red", Blurb: "简介", Remarks: "推荐", Pic: "/p/1.jpg",
			PicThumb: "/p/1.t.jpg", Score: 8.5, Hits: 100, HitsDay: 10,
			HitsWeek: 50, HitsMonth: 80, UpdatedAt: "2026-12-17 10:00:00",
			Href: "/topic/1.html",
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 100, TotalPages: 5},
		EmptyText:  "暂无专题",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"alternates"`,
		`"pic_thumb"`, `"score":8.5`, `"hits_day"`, `"hits_week"`,
		`"hits_month"`, `"updated_at"`, `"total_pages"`, `"empty_text"`, `"href"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"TotalPages"`, `"PicThumb"`, `"HitsDay"`, `"UpdatedAt"`, `"DisplayName"`} {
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
		Title: "专题",
		Items: []Topic{{ID: 1, Name: "周年精选"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, `"site_name"`) || strings.Contains(s, `"description"`) || strings.Contains(s, `"keywords"`) || strings.Contains(s, `"href"`) {
		t.Errorf("omitempty optional fields not honored:\n%s", s)
	}
	if !strings.Contains(s, `"items":[{"id":1,"name":"周年精选"}]`) {
		t.Errorf("minimal item shape wrong:\n%s", s)
	}
}

// TestTopicCardHelpers locks the card field resolution helpers.
func TestTopicCardHelpers(t *testing.T) {
	if got := (Topic{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Topic{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (Topic{Pic: "/a.jpg", PicThumb: "/t.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Topic{PicThumb: "/t.jpg"}).Poster(); got != "/t.jpg" {
		t.Errorf("Poster fallback = %q, want /t.jpg", got)
	}
	if got := (Topic{}).Poster(); got != "" {
		t.Errorf("Poster empty = %q, want empty", got)
	}

	if got := (Topic{ID: 7}).CardHref(); got != "/topic/7.html" {
		t.Errorf("CardHref default = %q, want /topic/7.html", got)
	}
	if got := (Topic{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Topic{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// Meta resolution: sub > blurb > empty; sub == name falls through to the
	// year·area derivation, which for topic items (no year/area) is empty.
	cases := []struct {
		t    Topic
		want string
	}{
		{Topic{Sub: "副题", Blurb: "简介"}, "副题"},
		{Topic{Sub: "正名", Name: "正名", Blurb: "简介"}, ""},
		{Topic{Name: "正名", Blurb: "简介"}, "简介"},
		{Topic{Name: "正名", Blurb: "正名"}, ""},
		{Topic{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.t.Meta(); got != c.want {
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

// TestDefaultTopicURL locks the factory-default url_rule.topic address shape.
func TestDefaultTopicURL(t *testing.T) {
	if got := DefaultTopicURL(42); got != "/topic/42.html" {
		t.Errorf("DefaultTopicURL = %q, want /topic/42.html", got)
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
