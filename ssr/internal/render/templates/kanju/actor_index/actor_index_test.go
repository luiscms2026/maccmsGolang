package actor_index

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

// TestRenderNoJSFirstScreen asserts the kanju /actor page is a standalone HTML
// document whose header bar, h1, SEO metadata and cards are served
// server-side, escaped, with no <script> dependency at all, and that the plain
// list shell (no book/module suffix, no movie browse/infinite shell) is used.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <演员> "标题" & 详情`
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       title,
		Description: "合成描述",
		Keywords:    "演员,明星",
		Canonical:   "https://example.test/actor",
		Robots:      "index,follow",
		Items:       []Card{{ID: 1, Name: "张三", URL: "/play/1/1/1.html"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;演员&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<演员>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page">`) {
		t.Errorf("kanju plain list page shell (k-page) missing:\n%s", got)
	}
	if strings.Contains(got, "data-k-browse") || strings.Contains(got, "data-k-infinite") || strings.Contains(got, "k-page--book") {
		t.Errorf("actor list must not render the movie browse/infinite/book shell:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="演员,明星">`) {
		t.Errorf("keywords meta missing:\n%s", got)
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
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-grid" data-k-inf-target>`) {
		t.Errorf("grid data-k-inf-target hook missing (v11 generic list shell):\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title is
// used with the site name appended (v11 `{{ _title }} - {{ site.name }}`); an
// empty title falls back to "演员" (v11 pt_actor); and a missing site name
// yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, Page{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-actors", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, "<title>演员 - 站</title>") {
			t.Errorf("empty title must fall back to 演员 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">演员</h1>`) {
			t.Errorf("empty title must fall back to 演员 in <h1>:\n%s", got)
		}
		if !strings.Contains(got, `<span class="k-page__bar-title">演员</span>`) {
			t.Errorf("empty title must fall back to 演员 in the page bar:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, Page{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderItemsEscaped asserts the actor grid renders each card server-side
// and escaped, with unsafe markup neutralized, the portrait and badge rendered,
// and no JavaScript.
func TestRenderItemsEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Card{
			{ID: 1, Name: "张三 <b>危险</b>", Pic: "/pic/1.jpg", Remarks: "内地 & 热", Blurb: "简介 & 更多"},
			{ID: 2, Name: "李四 & 王五"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "张三 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "李四 &amp; 王五") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, "内地 &amp; 热") {
		t.Errorf("ampersand in remarks not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &amp; 更多") {
		t.Errorf("ampersand in blurb meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<img class="k-lcard__img" src="/pic/1.jpg" alt="张三 &lt;b&gt;危险&lt;/b&gt;" loading="lazy" decoding="async">`) {
		t.Errorf("actor portrait img (escaped alt) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">内地 &amp; 热</span>`) {
		t.Errorf("actor remarks badge missing:\n%s", got)
	}
	// Second card has no portrait: the placeholder poster must render.
	if !strings.Contains(got, `src="/theme/kanju/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster for a card without portrait missing:\n%s", got)
	}
}

// TestRenderCardHrefFallback asserts the v11 content_card fallback for the
// actor card (card_module is empty): the API-resolved URL wins, else the
// url_play(id,1,1) factory-default shape (/play/{id}/1/1.html) when id > 0,
// otherwise "#", and never an empty href. It must NOT fall back to url_actor
// (/actor/{id}.html) — v11 content_card.twig never calls url_actor.
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "站",
		Items: []Card{
			{ID: 1, Name: "有链接", URL: "/play/1/1/1.html"},
			{ID: 7, Name: "空链接有id"},
			{Name: "空链接无id"},
		},
	})

	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("resolved card link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/7/1/1.html"`) {
		t.Errorf("card url_play fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href="/actor/7.html"`) {
		t.Errorf("card link must not fall back to url_actor (/actor/7.html); v11 uses url_play:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card '#' fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderCardMeta asserts the actor card sub-line resolution: blurb when
// non-empty and different from the name, else area, else nothing (the v11
// `_sub` chain with a zero year for actor items).
func TestRenderCardMeta(t *testing.T) {
	got := render(t, Page{
		SiteName: "站",
		Items: []Card{
			{ID: 1, Name: "张三", Blurb: "老戏骨", Area: "内地"},
			{ID: 2, Name: "李四", Blurb: "李四", Area: "香港"},
			{ID: 3, Name: "王五", Area: "台湾"},
			{ID: 4, Name: "赵六"},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__meta">老戏骨</span>`) {
		t.Errorf("blurb meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">香港</span>`) {
		t.Errorf("area fallback (blurb == name) meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">台湾</span>`) {
		t.Errorf("area-only meta missing:\n%s", got)
	}
	if n := strings.Count(got, "k-lcard__meta"); n != 3 {
		t.Errorf("expected exactly 3 meta lines (老戏骨/香港/台湾), got %d:\n%s", n, got)
	}
	if strings.Contains(got, `<span class="k-lcard__meta">赵六</span>`) {
		t.Errorf("actor with no blurb/area must not render a meta line:\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid/pager, still without JavaScript, and that a custom
// empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") || strings.Contains(got, "k-pager") {
		t.Errorf("empty page must not render a grid, cards or pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, Page{SiteName: "看剧站", EmptyText: "暂无演员"})
	if !strings.Contains(custom, `<div class="k-rail-empty">暂无演员</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderPager asserts prev/next render server-side for a multi-page list,
// with page numbers clamped, the v11 pager aria-label ("下一页"), the
// data-k-page progressive-enhancement hook, and no pager when only one page.
func TestRenderPager(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items:    []Card{{ID: 1, Name: "张三", URL: "/play/1/1/1.html"}},
		Pagination: Pagination{
			Page:       2,
			PerPage:    20,
			Total:      50,
			TotalPages: 3,
		},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager (with v11 aria-label) missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=1" data-k-page="1">上一页`) {
		t.Errorf("prev link with data-k-page hook missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 3</span>`) {
		t.Errorf("pager position missing:\n%s", got)
	}
	if !strings.Contains(got, `href="?page=3" data-k-page="3">下一页`) {
		t.Errorf("next link with data-k-page hook missing:\n%s", got)
	}

	single := render(t, Page{
		SiteName: "看剧站",
		Items:    []Card{{ID: 1, Name: "张三", URL: "/play/1/1/1.html"}},
		Pagination: Pagination{
			Page: 1, TotalPages: 1,
		},
	})
	if strings.Contains(single, "k-pager__btn") {
		t.Errorf("single-page list must not render pager buttons:\n%s", single)
	}
}

// TestRenderPaginationDefaults asserts a zero Page resolves to 1 (v11
// `_pg.page|default(1)`) in the pager position.
func TestRenderPaginationDefaults(t *testing.T) {
	got := render(t, Page{
		SiteName: "站",
		Items:    []Card{{ID: 1, Name: "张三", URL: "/play/1/1/1.html"}},
		Pagination: Pagination{
			Page: 0, TotalPages: 2,
		},
	})

	if !strings.Contains(got, `<span class="k-pager__now">1 / 2</span>`) {
		t.Errorf("zero page must default to 1 in the pager:\n%s", got)
	}
}

// TestRenderAlternates asserts the hreflang alternates render for every enabled
// language with the ampersand escaped.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "/actor?letter=A",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/actor?letter=A"},
			{Lang: "en", Href: "/en/actor?letter=A"},
		},
		Items: []Card{{ID: 1, Name: "张三", URL: "/play/1/1/1.html"}},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/actor?letter=A">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/actor?letter=A">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/actor?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "en", Href: "/en/actor?a=1&b=2"},
		},
		Items: []Card{
			{ID: 1, Name: "带参数", URL: "/play/1/1/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/actor?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/actor?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item URL not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the kanju /actor page: the reused field names (items, pagination,
// alternates), the card link field named `url` (v11 it.url, not `href`), and
// the omitempty behavior.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "看剧站",
		Title:     "演员",
		Lang:      "zh-Hans",
		Canonical: "/actor",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/actor"},
			{Lang: "en", Href: "/en/actor"},
		},
		Items: []Card{{
			ID: 5, Name: "张三", URL: "/play/5/1/1.html", Pic: "/p/1.jpg", Remarks: "内地", Blurb: "老戏骨", Area: "内地",
		}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 30, TotalPages: 2},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name":"看剧站"`,
		`"title":"演员"`,
		`"canonical":"/actor"`,
		`"alternates":[{"lang":"zh-Hans","href":"/actor"},{"lang":"en","href":"/en/actor"}]`,
		`"items":[{"id":5,"name":"张三","url":"/play/5/1/1.html","pic":"/p/1.jpg","remarks":"内地","blurb":"老戏骨","area":"内地"}]`,
		`"pagination":{"page":1,"per_page":20,"total":30,"total_pages":2}`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	// The card link field must be `url` (v11 it.url), not a card-level `href`;
	// the alternates carry `href` legitimately (v11 page.alternates), so only
	// the items array is asserted here (locked above by the `url` key).
	if strings.Contains(string(b), `"href":"/play`) {
		t.Errorf("card link field must be `url`, not `href`:\n%s", b)
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"Title"`, `"Items"`, `"Pagination"`, `"Blurb"`, `"Remarks"`, `"URL"`} {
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

// TestCardHelpers locks the actor card field resolution helpers.
func TestCardHelpers(t *testing.T) {
	if got := (Card{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Card{}).DisplayName(); got != "" {
		t.Errorf("DisplayName empty = %q, want empty", got)
	}
	if got := (Card{Pic: "/a.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}

	// The actor card fallback is url_play(id,1,1) = /play/{id}/1/1.html, not
	// url_actor.
	if got := (Card{ID: 7}).CardHref(); got != "/play/7/1/1.html" {
		t.Errorf("CardHref default = %q, want /play/7/1/1.html", got)
	}
	if got := (Card{ID: 7, URL: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Card{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	// Meta resolution: blurb (when != name) > area > empty (actor has no year).
	cases := []struct {
		it   Card
		want string
	}{
		{Card{Blurb: "老戏骨", Name: "正名", Area: "内地"}, "老戏骨"},
		{Card{Blurb: "正名", Name: "正名", Area: "内地"}, "内地"},
		{Card{Name: "正名", Area: "内地"}, "内地"},
		{Card{Name: "正名"}, ""},
	}
	for i, c := range cases {
		if got := c.it.Meta(); got != c.want {
			t.Errorf("case %d Meta = %q, want %q", i, got, c.want)
		}
	}
}

// TestPlayURLHelper locks the factory-default url_rule.play shape used by the
// card fallback: /play/{id}/1/1.html.
func TestPlayURLHelper(t *testing.T) {
	if got := DefaultPlayURL(7); got != "/play/7/1/1.html" {
		t.Errorf("DefaultPlayURL = %q, want /play/7/1/1.html", got)
	}
}

// TestPaginationHelpers locks the pager helpers.
func TestPaginationHelpers(t *testing.T) {
	if (Pagination{TotalPages: 1}).HasPages() {
		t.Errorf("HasPages should be false for one page")
	}
	if !(Pagination{TotalPages: 3}).HasPages() {
		t.Errorf("HasPages should be true for multiple pages")
	}
	if got := (Pagination{Page: 0, TotalPages: 3}).PageValue(); got != 1 {
		t.Errorf("PageValue zero = %d, want 1", got)
	}
	if got := (Pagination{Page: 1, TotalPages: 3}).NextPage(); got != 2 {
		t.Errorf("NextPage = %d, want 2", got)
	}
	if got := (Pagination{Page: 3, TotalPages: 3}).NextPage(); got != 3 {
		t.Errorf("NextPage clamped = %d, want 3", got)
	}
	if got := (Pagination{Page: 2, TotalPages: 3}).PrevPage(); got != 1 {
		t.Errorf("PrevPage = %d, want 1", got)
	}
	if got := (Pagination{Page: 1, TotalPages: 3}).PrevPage(); got != 1 {
		t.Errorf("PrevPage clamped = %d, want 1", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title) are applied
// when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>演员 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("index.html"). The shared renderer must dispatch on this name
// once it learns theme dispatch.
func TestRenderTemplateName(t *testing.T) {
	if tmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", tmpl.Name(), "index.html")
	}
	if tmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}
