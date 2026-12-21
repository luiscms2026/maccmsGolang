package art_index

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ArtIndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju /art page is a standalone HTML
// document whose header bar, h1, chips and cards are served server-side,
// escaped, with no <script> dependency at all, and that the book shell
// (module=art) is used instead of the movie browse shell.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `合成 <文章> "标题" & 详情`
	got := render(t, ArtIndexPage{
		SiteName:    "看剧站",
		Title:       title,
		Canonical:   "https://example.test/art",
		TypeItems:   []TypeItem{{ID: 2, En: "news", Name: "资讯"}},
		LatestItems: []Item{{ID: 1, Name: "第一篇", Year: 2026, Area: "大陆"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;文章&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<文章>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--art">`) {
		t.Errorf("kanju book page shell (module=art) missing:\n%s", got)
	}
	if strings.Contains(got, "data-k-browse") || strings.Contains(got, "data-k-infinite") {
		t.Errorf("art channel home must not render the movie browse/infinite shell:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestRenderSEOHead asserts the channel-home head metas the v11 base layout
// emits for seo_module=art: referrer, theme-color, keywords, description and
// robots are all present and escaped, alongside the canonical/alternates.
func TestRenderSEOHead(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName:    "看剧站",
		Keywords:    "小说,资讯 & 文章",
		Description: "看剧站文章频道",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/art"}},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="小说,资讯 &amp; 文章">`) {
		t.Errorf("keywords meta missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="看剧站文章频道">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art">`) {
		t.Errorf("alternate missing:\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title is
// used as the page title (_title) with the site name always appended (v11
// `{{ _title }} - {{ site.name }}`); an empty title falls back to "文章" (v11
// pt_art); and a missing site name yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, ArtIndexPage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-articles", func(t *testing.T) {
		got := render(t, ArtIndexPage{SiteName: "站"})
		if !strings.Contains(got, "<title>文章 - 站</title>") {
			t.Errorf("empty title must fall back to 文章 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
			t.Errorf("empty title must fall back to 文章 in <h1>:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, ArtIndexPage{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderTypeChips asserts the category chips nav renders only entries with
// a non-empty en, each linking via the factory url_type or the API-supplied
// Href, with no leading "全部" chip (the generic list type_items branch has
// none) and no empty href.
func TestRenderTypeChips(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName: "看剧站",
		TypeItems: []TypeItem{
			{ID: 1, En: "news", Name: "资讯"},
			{ID: 2, En: "review", Name: "评测", Href: "/custom/review.html"},
			{ID: 3, Name: "无en分类"},
			{ID: 4, En: "", Name: "空en分类"},
		},
	})

	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="筛选" data-k-filter>`) {
		t.Errorf("type chips nav (k-chips + data-k-filter) missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/news.html">资讯</a>`) {
		t.Errorf("type chip factory url_type link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/custom/review.html">评测</a>`) {
		t.Errorf("type chip API-resolved href missing:\n%s", got)
	}
	if strings.Contains(got, "无en分类") || strings.Contains(got, "空en分类") {
		t.Errorf("chips with empty en must not render (v11 `_cen != ''` gate):\n%s", got)
	}
	if strings.Contains(got, "全部") {
		t.Errorf("the generic list type_items branch renders no 全部 chip:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderTypeChipsCapsAt16 asserts at most 16 category chips render
// (v11 `type_items|slice(0, 16)`).
func TestRenderTypeChipsCapsAt16(t *testing.T) {
	chips := make([]TypeItem, 20)
	for i := range chips {
		chips[i] = TypeItem{ID: int64(i + 1), En: "cat", Name: "分类"}
	}
	got := render(t, ArtIndexPage{SiteName: "站", TypeItems: chips})

	if n := strings.Count(got, `<a href="/type/cat.html">分类</a>`); n != 16 {
		t.Errorf("type chip count = %d, want 16 (v11 `type_items|slice(0, 16)`):\n%s", n, got)
	}
}

// TestRenderItemsEscaped asserts the article grid renders each card
// server-side and escaped, with unsafe markup neutralized and no JavaScript.
func TestRenderItemsEscaped(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName: "看剧站",
		LatestItems: []Item{
			{ID: 1, Name: "第一篇 <b>危险</b>", Remarks: "更新中 & 热", Sub: "简介 & 更多"},
			{ID: 2, Name: "第二篇 & 续篇"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一篇 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "更新中 &amp; 热") {
		t.Errorf("ampersand in remarks not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &amp; 更多") {
		t.Errorf("ampersand in sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二篇 &amp; 续篇") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	// Book poster aspect ratio is applied to every art card (v11 card_module=art).
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("art card 2/3 poster ratio style missing:\n%s", got)
	}
}

// TestRenderCardHrefFallback asserts the v11 art content_card fallback: an
// empty card URL falls back to url_art(id) when id > 0, otherwise "#", and
// never emits an empty href.
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName: "站",
		LatestItems: []Item{
			{ID: 1, Name: "有链接", Href: "/art/1.html"},
			{ID: 7, Name: "空链接有id"},
			{Name: "空链接无id"},
		},
	})

	if !strings.Contains(got, `href="/art/1.html"`) {
		t.Errorf("resolved card link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/7.html"`) {
		t.Errorf("card url_art fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card '#' fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderCardLocksAndMeta asserts vip/coin locks and the year·area meta line
// render faithfully, and are absent when not set.
func TestRenderCardLocksAndMeta(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName: "站",
		LatestItems: []Item{
			{ID: 1, Name: "VIP篇", VipExclusive: 1, PointsPlay: 50},
			{ID: 2, Name: "积分篇", Points: 30, Year: 2025, Area: "美国"},
			{ID: 3, Name: "普通篇", Year: 2024},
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
	if strings.Count(got, "k-lcard__locks") != 2 {
		t.Errorf("expected exactly two k-lcard__locks containers, got %d:\n%s", strings.Count(got, "k-lcard__locks"), got)
	}
}

// TestRenderEmptyState asserts an itemless page (both lists empty) renders the
// server-side placeholder and no grid, still without JavaScript, and that a
// custom empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ArtIndexPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, ArtIndexPage{SiteName: "看剧站", EmptyText: "暂无文章"})
	if !strings.Contains(custom, `<div class="k-rail-empty">暂无文章</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderHotFallback asserts the v11 generic-list fallback chain: when
// latest_items is empty, a non-empty hot_items list is shown instead, and only
// then is the empty state rendered.
func TestRenderHotFallback(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName:    "看剧站",
		HotItems:    []Item{{ID: 9, Name: "热文一篇"}},
		LatestItems: []Item{},
	})

	if !strings.Contains(got, "热文一篇") {
		t.Errorf("hot_items must be shown when latest_items is empty:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/9.html"`) {
		t.Errorf("hot item card link missing:\n%s", got)
	}
	if strings.Contains(got, "k-rail-empty") {
		t.Errorf("empty state must not render while hot_items is non-empty:\n%s", got)
	}

	// latest_items wins when non-empty.
	latest := render(t, ArtIndexPage{
		SiteName:    "看剧站",
		LatestItems: []Item{{ID: 1, Name: "最新一篇"}},
		HotItems:    []Item{{ID: 9, Name: "热文一篇"}},
	})
	if !strings.Contains(latest, "最新一篇") {
		t.Errorf("latest_items must be the primary grid source:\n%s", latest)
	}
	if strings.Contains(latest, "热文一篇") {
		t.Errorf("hot_items must not render while latest_items is non-empty:\n%s", latest)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, ArtIndexPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/art?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art?a=1&b=2"},
			{Lang: "en", Href: "/en/art?a=1&b=2"},
		},
		TypeItems: []TypeItem{{ID: 2, En: "news", Name: "资讯", Href: "/type/news.html?x=1&y=2"}},
		LatestItems: []Item{
			{ID: 1, Name: "带参数", Href: "/art/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/art?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art?a=1&amp;b=2">`) {
		t.Errorf("ampersand in en alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/news.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in type chip href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestArtIndexPageJSONContract locks the wire shape the internal page API must
// produce for the kanju /art page: the reused field names (hot_items,
// latest_items, type_items, alternates), the item id fields used for the v11
// url_art fallback, and the omitempty behavior.
func TestArtIndexPageJSONContract(t *testing.T) {
	p := ArtIndexPage{
		SiteName:    "看剧站",
		Title:       "文章",
		Description: "看剧站文章频道，提供小说与资讯",
		Keywords:    "小说,资讯,文章",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Canonical:   "/art",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art"},
			{Lang: "en", Href: "/en/art"},
		},
		TypeItems: []TypeItem{{ID: 3, En: "news", Name: "资讯"}},
		LatestItems: []Item{{
			ID: 5, Name: "第一篇", Pic: "/p/1.jpg", PicThumb: "/p/1.t.jpg",
			Remarks: "更新中", Year: 2026, Area: "大陆", VipExclusive: 1, PointsPlay: 50,
		}},
		HotItems: []Item{{ID: 9, Name: "热文"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"description"`, `"keywords"`, `"robots"`,
		`"type_items":[{"id":3,"en":"news","name":"资讯"}]`,
		`"latest_items":[`,
		`"hot_items":[{"id":9,"name":"热文"}]`,
		`"alternates":[{"lang":"zh-Hans","href":"/art"},{"lang":"en","href":"/en/art"}]`,
		`"type_is_vip_exclusive":1`,
		`"vod_points_play":50`,
		`"pic_thumb":"/p/1.t.jpg"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"TypeItems"`, `"LatestItems"`, `"HotItems"`, `"VipExclusive"`, `"PointsPlay"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back ArtIndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestItemCardHelpers locks the art card field resolution helpers.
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

	// The art card fallback is url_art(id) = /art/{id}.html, not url_play.
	if got := (Item{ID: 7}).CardHref(); got != "/art/7.html" {
		t.Errorf("CardHref default = %q, want /art/7.html", got)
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
		{Item{Sub: "正名", Name: "正名", Year: 2026, Area: "大陆"}, "2026 · 大陆"},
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

// TestURLHelpers locks the factory-default url_rule shapes.
func TestURLHelpers(t *testing.T) {
	if got := DefaultArtURL(7); got != "/art/7.html" {
		t.Errorf("DefaultArtURL = %q, want /art/7.html", got)
	}
	if got := DefaultTypeURL("news"); got != "/type/news.html" {
		t.Errorf("DefaultTypeURL = %q, want /type/news.html", got)
	}
	if got := (TypeItem{En: "news"}).HrefOr(); got != "/type/news.html" {
		t.Errorf("TypeItem.HrefOr en = %q, want /type/news.html", got)
	}
	if got := (TypeItem{En: "news", Href: "/custom"}).HrefOr(); got != "/custom" {
		t.Errorf("TypeItem.HrefOr override = %q, want /custom", got)
	}
}

// TestDisplayItems locks the generic-list fallback chain.
func TestDisplayItems(t *testing.T) {
	if got := (ArtIndexPage{}).DisplayItems(); got != nil {
		t.Errorf("empty page DisplayItems = %v, want nil", got)
	}
	if got := (ArtIndexPage{HotItems: []Item{{ID: 1}}}).DisplayItems(); len(got) != 1 || got[0].ID != 1 {
		t.Errorf("hot fallback DisplayItems = %v, want [1]", got)
	}
	if got := (ArtIndexPage{
		LatestItems: []Item{{ID: 2}},
		HotItems:    []Item{{ID: 1}},
	}).DisplayItems(); len(got) != 1 || got[0].ID != 2 {
		t.Errorf("latest priority DisplayItems = %v, want [2]", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title) are applied
// when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, ArtIndexPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>文章 - 看剧站</title>") {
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
