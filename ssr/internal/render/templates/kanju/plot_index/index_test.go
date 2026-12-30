package plot_index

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

// TestRenderNoJSFirstScreen asserts the kanju /plot page is a standalone HTML
// document whose header bar, h1 and cards are served server-side, escaped, and
// with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		PageTitle:   `合成 <剧情> "标题" & 详情`,
		Description: "合成描述",
		Keywords:    "剧情,分集",
		Canonical:   "https://example.test/plot",
		Items:       []Item{{ID: 1, Name: "周年精选"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;剧情&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<剧情>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju plot page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/plot">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="剧情,分集">`) {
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

// TestRenderDefaults asserts the page-level defaults (title, lang, SEO plot
// config, empty placeholder) are applied when fields are empty, matching the
// v11 pt_plot/zh-Hans factory configuration.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>剧情 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">剧情</h1>`) {
		t.Errorf("default h1 title missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-page__back" href="/" aria-label="返回">`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
	// plot/index.twig sets seo_module='plot', so the SEO meta must resolve the
	// maccms.seo.plot.key/des factory values, not the site keywords/description.
	if !strings.Contains(got, `<meta name="keywords" content="剧情连载,剧情更新,剧情前瞻,剧情完结">`) {
		t.Errorf("default plot keywords missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="提供最新的剧情信息">`) {
		t.Errorf("default plot description missing:\n%s", got)
	}
}

// TestTitleFallback locks the <title> composition: the page title (explicit
// PageTitle or the "剧情" fallback, v11 pt_plot) is always joined with
// site.name (v11 _generic/list.twig `{{ _title }} - {{ site.name }}`), and the
// bare title is used when no site name is present.
func TestTitleFallback(t *testing.T) {
	t.Run("custom-title-composes-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", PageTitle: "精选剧情"})
		if !strings.Contains(got, "<title>精选剧情 - 站</title>") {
			t.Errorf("custom title with site suffix missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">精选剧情</h1>`) {
			t.Errorf("custom title missing from <h1>:\n%s", got)
		}
	})
	t.Run("explicit-doc-title-overrides", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "完全自定义标题", PageTitle: "剧情"})
		if !strings.Contains(got, "<title>完全自定义标题</title>") {
			t.Errorf("explicit document title not honored:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">剧情</h1>`) {
			t.Errorf("h1 must still use PageTitle, not the document title:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>剧情 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, Page{})
		if !strings.Contains(got, "<title>剧情</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
			{ID: 1, Name: "周年 <b>精选</b>", Remarks: "更新 & 热", Sub: "简介 & 更多", Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: 2, Name: "第二部", URL: "javascript:alert(1)"},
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
// url_play(id,1,1) fallback (v11 content_card.twig for a vod card), the
// API-resolved URL override and the "#" fallback for an id-less card.
func TestRenderCardLinks(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
			{ID: 123, Name: "周年精选"},
			{ID: 456, Name: "会员特辑", URL: "/play/custom.html"},
			{Name: "无id"},
		},
	})

	if !strings.Contains(got, `href="/play/123/1/1.html"`) {
		t.Errorf("card url_play default link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/custom.html"`) {
		t.Errorf("card resolved URL override missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card fallback link for id-less item missing:\n%s", got)
	}
}

// TestRenderCardPosterFallback asserts a plot item without a poster renders the
// built-in placeholder, and one with a poster or pic_thumb renders it escaped.
func TestRenderCardPosterFallback(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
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
	if !strings.Contains(got, `src="/theme/kanju/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing:\n%s", got)
	}
	// The placeholder must be scoped to the single poster-less card.
	if n := strings.Count(got, "placeholder/poster-1.svg"); n != 1 {
		t.Errorf("placeholder poster count = %d, want 1:\n%s", n, got)
	}
}

// TestRenderRemarksBadge asserts the remarks badge renders for items that carry
// it and is absent otherwise.
func TestRenderRemarksBadge(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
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

// TestRenderMetaLine asserts the card meta line follows content_card.twig:
// sub > blurb > "{year} · {area}" > "{year}" > "{area}" > "" (with sub==name
// falling through to the year·area derivation).
func TestRenderMetaLine(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
			{ID: 1, Name: "A", Sub: "副题"},
			{ID: 2, Name: "B", Blurb: "简介"},
			{ID: 3, Name: "C", Sub: "C"}, // sub == name → derive
			{ID: 4, Name: "D", Year: 2024, Area: "大陆"},
			{ID: 5, Name: "E", Year: 2023},
			{ID: 6, Name: "F", Area: "香港"},
			{ID: 7, Name: "G"},
		},
	})

	checks := []string{
		`<span class="k-lcard__meta">副题</span>`,
		`<span class="k-lcard__meta">简介</span>`,
		`<span class="k-lcard__meta">2024 · 大陆</span>`,
		`<span class="k-lcard__meta">2023</span>`,
		`<span class="k-lcard__meta">香港</span>`,
	}
	for _, c := range checks {
		if !strings.Contains(got, c) {
			t.Errorf("meta line %q missing:\n%s", c, got)
		}
	}
	// Item 3 (sub == name, no year/area) and item 7 must render no meta line.
	if n := strings.Count(got, "k-lcard__meta"); n != len(checks) {
		t.Errorf("meta line count = %d, want %d:\n%s", n, len(checks), got)
	}
}

// TestRenderLocks asserts the vip/coins lock group renders for items that carry
// the (currently absent-from-the-shape) lock fields, and is omitted otherwise.
func TestRenderLocks(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Items: []Item{
			{ID: 1, Name: "VIP专享", TypeIsVipExclusive: true},
			{ID: 2, Name: "金币", VodPointsPlay: 5},
			{ID: 3, Name: "金币回落", VodPoints: 3},
			{ID: 4, Name: "普通"},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--vip" title="会员专享">`) {
		t.Errorf("vip lock missing:\n%s", got)
	}
	if !strings.Contains(got, ">VIP</span>") {
		t.Errorf("vip lock badge text missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 5 金币">`) {
		t.Errorf("coin lock (vod_points_play) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 3 金币">`) {
		t.Errorf("coin lock (vod_points fallback) missing:\n%s", got)
	}
	if n := strings.Count(got, "k-lcard__locks"); n != 3 {
		t.Errorf("lock group count = %d, want 3:\n%s", n, got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid or pager, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{PageTitle: "剧情"})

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

	got = render(t, Page{PageTitle: "剧情", EmptyText: "暂无剧情"})
	if !strings.Contains(got, `>暂无剧情<`) {
		t.Errorf("custom empty text not honored:\n%s", got)
	}
}

// TestRenderPager asserts prev/now/next render server-side for a multi-page list
// with page numbers clamped correctly, the v11 `?page=N` link shape, the
// data-k-page hook, and the pager absent on a single page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		PageTitle:  "剧情",
		Items:      []Item{{ID: 1, Name: "周年精选"}},
		Pagination: Pagination{Page: 2, PerPage: 30, Total: 100, TotalPages: 3},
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
		PageTitle:  "剧情",
		Items:      []Item{{ID: 1, Name: "周年精选"}},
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
		PageTitle:  "剧情",
		Items:      []Item{{ID: 1, Name: "周年精选"}},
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
		PageTitle: "剧情",
		Canonical: "/plot?page=2&order=hits",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/plot?page=2&order=hits"},
		},
		Items: []Item{
			{ID: 1, Name: "带参数", Pic: "/p/1.jpg?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="/plot?page=2&amp;order=hits">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot?page=2&amp;order=hits">`) {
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

// TestRenderAlternates asserts every hreflang alternate renders server-side.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		PageTitle: "剧情",
		Canonical: "/plot",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/plot"},
			{Lang: "en", Href: "/en/plot"},
		},
		Items: []Item{{ID: 1, Name: "周年精选"}},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/plot">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/plot">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju /plot page: exact field names and lossless round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "剧情",
		Description: "示例描述",
		Keywords:    "剧情,分集",
		Lang:        "zh-Hans",
		Canonical:   "/plot",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/plot"}},
		PageTitle:   "剧情",
		EmptyText:   "暂无剧情",
		Items: []Item{{
			ID: 1, URL: "/play/1/1/1.html", Name: "周年精选", NameFallback: "fallback",
			Pic: "/p/1.jpg", PicThumb: "/p/1.t.jpg", Sub: "副题", Blurb: "简介",
			Year: 2024, Area: "大陆", Remarks: "推荐",
			TypeIsVipExclusive: true, VodPointsPlay: 5, VodPoints: 3,
		}},
		Pagination: Pagination{Page: 1, PerPage: 30, Total: 100, TotalPages: 4},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"alternates"`,
		`"page_title"`, `"empty_text"`, `"name_fallback"`, `"pic_thumb"`,
		`"blurb"`, `"year":2024`, `"area"`, `"remarks"`,
		`"type_is_vip_exclusive":true`, `"vod_points_play":5`, `"vod_points":3`,
		`"page":1`, `"per_page":30`, `"total":100`, `"total_pages":4`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %q missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"TotalPages"`, `"PicThumb"`, `"VodPointsPlay"`, `"NameFallback"`, `"PageTitle"`} {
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
// fields and the optional lock/URL fields.
func TestPageOmitEmpty(t *testing.T) {
	p := Page{
		PageTitle: "剧情",
		Items:     []Item{{ID: 1, Name: "周年精选"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, key := range []string{`"site_name"`, `"description"`, `"keywords"`, `"url"`, `"name_fallback"`, `"type_is_vip_exclusive"`, `"vod_points_play"`, `"vod_points"`} {
		if strings.Contains(s, key) {
			t.Errorf("omitempty optional field %q not honored:\n%s", key, s)
		}
	}
	if !strings.Contains(s, `"items":[{"id":1,"name":"周年精选"}]`) {
		t.Errorf("minimal item shape wrong:\n%s", s)
	}
}

// TestItemHelpers locks the card field resolution helpers.
func TestItemHelpers(t *testing.T) {
	if got := (Item{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Item{NameFallback: "回落"}).DisplayName(); got != "回落" {
		t.Errorf("DisplayName fallback = %q, want 回落", got)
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
	if got := (Item{}).Poster(); got != "" {
		t.Errorf("Poster empty = %q, want empty", got)
	}
	if got := (Item{}).CoverSrc(); got != placeholderPoster {
		t.Errorf("CoverSrc empty = %q, want %q", got, placeholderPoster)
	}

	if got := (Item{ID: 7}).CardHref(); got != "/play/7/1/1.html" {
		t.Errorf("CardHref default = %q, want /play/7/1/1.html", got)
	}
	if got := (Item{ID: 7, URL: "/custom"}).CardHref(); got != "/custom" {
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
		{Item{Sub: "副题", Blurb: "简介"}, "副题"},
		{Item{Name: "正名", Blurb: "简介"}, "简介"},
		{Item{Name: "正名", Sub: "正名", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{Item{Name: "正名", Sub: "正名", Year: 2024}, "2024"},
		{Item{Name: "正名", Sub: "正名", Area: "香港"}, "香港"},
		{Item{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.it.Meta(); got != c.want {
			t.Errorf("case %d Meta = %q, want %q", i, got, c.want)
		}
	}

	// Locks: coin price = vod_points_play > vod_points, vip flag.
	if got := (Item{VodPointsPlay: 5, VodPoints: 3}).CoinPrice(); got != 5 {
		t.Errorf("CoinPrice = %d, want 5", got)
	}
	if got := (Item{VodPoints: 3}).CoinPrice(); got != 3 {
		t.Errorf("CoinPrice fallback = %d, want 3", got)
	}
	if got := (Item{}).CoinPrice(); got != 0 {
		t.Errorf("CoinPrice empty = %d, want 0", got)
	}
	if !(Item{TypeIsVipExclusive: true}).HasLocks() {
		t.Errorf("HasLocks should be true for vip")
	}
	if !(Item{VodPointsPlay: 5}).HasLocks() {
		t.Errorf("HasLocks should be true for coin price")
	}
	if (Item{}).HasLocks() {
		t.Errorf("HasLocks should be false for a plain item")
	}
	if got := (Item{VodPoints: 5}).CoinTitle(); got != "需 5 金币" {
		t.Errorf("CoinTitle = %q, want 需 5 金币", got)
	}
}

// TestPageHelpers locks the page-level pagination/title helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{SiteName: "站"}).DocumentTitle(); got != "剧情 - 站" {
		t.Errorf("DocumentTitle = %q, want 剧情 - 站", got)
	}
	if got := (Page{}).DocumentTitle(); got != "剧情" {
		t.Errorf("DocumentTitle bare = %q, want 剧情", got)
	}
	if got := (Page{Title: "自定义"}).DocumentTitle(); got != "自定义" {
		t.Errorf("DocumentTitle override = %q, want 自定义", got)
	}
	if got := (Page{}).KeywordsOr(); got != defaultKeywords {
		t.Errorf("KeywordsOr = %q, want %q", got, defaultKeywords)
	}
	if got := (Page{}).DescriptionOr(); got != defaultDescription {
		t.Errorf("DescriptionOr = %q, want %q", got, defaultDescription)
	}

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
	if got := (Pagination{PerPage: 0}).PerPageOr(); got != 30 {
		t.Errorf("PerPageOr default = %d, want 30", got)
	}
	if got := (Pagination{PerPage: 40}).PerPageOr(); got != 40 {
		t.Errorf("PerPageOr = %d, want 40", got)
	}
}

// TestDefaultPlayURL locks the factory-default url_rule.play address shape.
func TestDefaultPlayURL(t *testing.T) {
	if got := DefaultPlayURL(42); got != "/play/42/1/1.html" {
		t.Errorf("DefaultPlayURL = %q, want /play/42/1/1.html", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("index.html"), which is the exact value the internal page API
// must dispatch on once the shared renderer learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}
