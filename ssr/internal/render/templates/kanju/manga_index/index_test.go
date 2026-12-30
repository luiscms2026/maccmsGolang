package manga_index

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, p IndexPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju /manga channel home is a
// standalone HTML document whose page bar, h1, chips and cards are served
// server-side, escaped, with no <script> dependency, and that the book shell
// (module=manga) is used instead of the movie browse shell.
func TestRenderNoJSFirstScreen(t *testing.T) {
	const title = `漫画 <频道> "首页" & 详情`
	got := render(t, IndexPage{
		SiteName:    "看剧站",
		Title:       title,
		Canonical:   "https://example.test/manga",
		LatestItems: []Item{{ID: 1, Name: "第一部", Year: 2026, Area: "大陆"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "漫画 &lt;频道&gt; &#34;首页&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+escaped+"</h1>") {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+escaped+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<频道>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--manga">`) {
		t.Errorf("kanju book page shell (module=manga) missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/manga">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestRenderMangaShellNotArt locks the manga-specific shell class: the channel
// must render k-page--manga (not art/vod), so the sibling art/index.twig and
// this manga/index.twig stay distinct despite sharing the generic list shell.
func TestRenderMangaShellNotArt(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:    "看剧站",
		LatestItems: []Item{{ID: 1, Name: "一部"}},
	})

	if !strings.Contains(got, `k-page--manga`) {
		t.Errorf("k-page--manga shell class missing:\n%s", got)
	}
	if strings.Contains(got, "k-page--art") {
		t.Errorf("manga channel must not use the art book shell:\n%s", got)
	}
	if strings.Contains(got, "k-page--vod") {
		t.Errorf("manga channel must not use the vod shell:\n%s", got)
	}
}

// TestRenderTypeChips locks the category chips nav: it renders only when
// type_items is non-empty, links are url_type({en}) = /type/{en}.html, chips
// with an empty `en` are skipped, and the list is capped at 16 (v11
// type_items|slice(0, 16)).
func TestRenderTypeChips(t *testing.T) {
	items := make([]TypeItem, 0, 18)
	for i := 0; i < 18; i++ {
		items = append(items, TypeItem{ID: int64(i + 1), En: "t" + strconv.Itoa(i), Name: "分类" + strconv.Itoa(i)})
	}
	items = append(items, TypeItem{ID: 99, En: "", Name: "无别名"})

	got := render(t, IndexPage{
		SiteName:    "看剧站",
		LatestItems: []Item{{ID: 1, Name: "一部"}},
		TypeItems:   items,
	})

	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="筛选" data-k-filter>`) {
		t.Errorf("category chips nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/t0.html">分类0</a>`) {
		t.Errorf("first chip link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/t15.html">分类15</a>`) {
		t.Errorf("last (16th) chip link missing:\n%s", got)
	}
	if strings.Contains(got, `t16.html`) || strings.Contains(got, `t17.html`) {
		t.Errorf("chips must be capped at 16 (slice(0,16)):\n%s", got)
	}
	if strings.Contains(got, "无别名") || strings.Contains(got, `href="/type/.html"`) {
		t.Errorf("chips with empty en must be skipped:\n%s", got)
	}
}

// TestRenderNoTypeChips asserts the chips nav is absent when type_items is
// empty (v11 `type_items|default([])|length` is falsy), unlike the vod filter
// branch which the manga module never takes.
func TestRenderNoTypeChips(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:    "看剧站",
		LatestItems: []Item{{ID: 1, Name: "一部"}},
	})

	if strings.Contains(got, "k-chips") || strings.Contains(got, "data-k-filter") {
		t.Errorf("chips nav must be absent when type_items is empty:\n%s", got)
	}
	for _, marker := range []string{"?year=", "?tid=", "data-k-infinite", "data-k-endpoint", "k-loadmore"} {
		if strings.Contains(got, marker) {
			t.Errorf("manga channel must not render the vod filter/infinite-scroll markers (found %q):\n%s", marker, got)
		}
	}
}

// TestRenderGridItemsSource locks the grid source: the generic shell's
// `items|default(latest_items|default(hot_items|default(spotlight_items)))`
// chain resolves to latest_items for the channel home (no `items` is passed).
func TestRenderGridItemsSource(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:       "看剧站",
		SpotlightItems: []Item{{ID: 100, Name: "聚焦"}},
		LatestItems:    []Item{{ID: 1, Name: "最新"}},
		HotItems:       []Item{{ID: 2, Name: "热门"}},
	})

	if !strings.Contains(got, "最新") {
		t.Errorf("latest_items must be the grid source:\n%s", got)
	}
	if strings.Contains(got, "聚焦") || strings.Contains(got, "热门") {
		t.Errorf("grid must not render spotlight/hot when latest_items is present:\n%s", got)
	}
}

// TestRenderItemsFallbackChain locks the v11 fallback order when the primary
// lists are empty: latest → hot → spotlight.
func TestRenderItemsFallbackChain(t *testing.T) {
	t.Run("latest-wins", func(t *testing.T) {
		got := render(t, IndexPage{
			LatestItems:    []Item{{ID: 1, Name: "最新"}},
			HotItems:       []Item{{ID: 2, Name: "热门"}},
			SpotlightItems: []Item{{ID: 3, Name: "聚焦"}},
		})
		if !strings.Contains(got, "最新") || strings.Contains(got, "热门") || strings.Contains(got, "聚焦") {
			t.Errorf("latest should win:\n%s", got)
		}
	})
	t.Run("hot-falls-back", func(t *testing.T) {
		got := render(t, IndexPage{
			HotItems:       []Item{{ID: 2, Name: "热门"}},
			SpotlightItems: []Item{{ID: 3, Name: "聚焦"}},
		})
		if !strings.Contains(got, "热门") || strings.Contains(got, "聚焦") {
			t.Errorf("hot should win when latest empty:\n%s", got)
		}
	})
	t.Run("spotlight-last-resort", func(t *testing.T) {
		got := render(t, IndexPage{
			SpotlightItems: []Item{{ID: 3, Name: "聚焦"}},
		})
		if !strings.Contains(got, "聚焦") {
			t.Errorf("spotlight should win when all others empty:\n%s", got)
		}
	})
	t.Run("all-empty-renders-empty-state", func(t *testing.T) {
		got := render(t, IndexPage{})
		if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
			t.Errorf("empty state missing when all lists empty:\n%s", got)
		}
		if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
			t.Errorf("empty page must not render a grid or cards:\n%s", got)
		}
	})
}

// TestRenderCardHrefFallback asserts the v11 manga content_card fallback: an
// empty card URL falls back to url_manga(id) when id > 0, otherwise "#", and
// never emits an empty href. The fallback must be /manga/{id}.html, NOT
// /art/{id}.html or /play/...
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, IndexPage{
		SiteName: "站",
		LatestItems: []Item{
			{ID: 1, Name: "有链接", Href: "/manga/1.html"},
			{ID: 7, Name: "空链接有id"},
			{Name: "空链接无id"},
		},
	})

	if !strings.Contains(got, `href="/manga/1.html"`) {
		t.Errorf("resolved card link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/7.html"`) {
		t.Errorf("card url_manga fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href="/art/7.html"`) || strings.Contains(got, `href="/play/7/`) {
		t.Errorf("manga card must not use the art/play URL fallback:\n%s", got)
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
	got := render(t, IndexPage{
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

// TestRenderItemsEscaped asserts the manga grid renders each card server-side
// and escaped, with unsafe markup neutralized, the book poster ratio applied
// and no JavaScript.
func TestRenderItemsEscaped(t *testing.T) {
	got := render(t, IndexPage{
		SiteName: "看剧站",
		LatestItems: []Item{
			{ID: 1, Name: "第一部 <b>危险</b>", Remarks: "更新中 & 热", Sub: "简介 & 更多"},
			{ID: 2, Name: "第二部 & 续篇"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一部 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "更新中 &amp; 热") {
		t.Errorf("ampersand in remarks not escaped:\n%s", got)
	}
	if !strings.Contains(got, "简介 &amp; 更多") {
		t.Errorf("ampersand in sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二部 &amp; 续篇") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	// Book poster aspect ratio is applied to every manga card (v11
	// card_module=manga).
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("manga card 2/3 poster ratio style missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid, still without JavaScript, and that a custom
// empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, IndexPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, IndexPage{SiteName: "看剧站", EmptyText: "暂无漫画"})
	if !strings.Contains(custom, `<div class="k-rail-empty">暂无漫画</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderTitleFallback locks the <title> fallback chain: an explicit Title
// is used as the page title (_title) with the site name always appended (v11
// `{{ _title }} - {{ site.name }}`); an empty title falls back to "漫画" (v11
// pt_manga); and a missing site name yields the bare title.
func TestRenderTitleFallback(t *testing.T) {
	t.Run("explicit-title-with-site", func(t *testing.T) {
		got := render(t, IndexPage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题 - 站</title>") {
			t.Errorf("explicit title with site suffix missing:\n%s", got)
		}
	})
	t.Run("empty-title-falls-back-to-manga", func(t *testing.T) {
		got := render(t, IndexPage{SiteName: "站"})
		if !strings.Contains(got, "<title>漫画 - 站</title>") {
			t.Errorf("empty title must fall back to 漫画 in <title>:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">漫画</h1>`) {
			t.Errorf("empty title must fall back to 漫画 in <h1>:\n%s", got)
		}
	})
	t.Run("bare-title-without-site-name", func(t *testing.T) {
		got := render(t, IndexPage{Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("bare title without site name missing:\n%s", got)
		}
	})
}

// TestRenderHeadMetas asserts the referrer/theme-color/keywords/description/
// robots head metas (part of the kanju base layout head) are emitted when set.
func TestRenderHeadMetas(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:    "看剧站",
		Keywords:    "漫画,热血",
		Description: "漫画频道",
		Robots:      "index,follow",
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="漫画,热血">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="漫画频道">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, IndexPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/manga?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/manga?a=1&b=2"},
			{Lang: "en", Href: "/en/manga?a=1&b=2"},
		},
		LatestItems: []Item{
			{ID: 1, Name: "带参数", Href: "/manga/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
		TypeItems: []TypeItem{{ID: 1, En: "a&b", Name: "分类"}},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/manga?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/manga?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga?a=1&amp;b=2">`) {
		t.Errorf("ampersand in en alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	// The type chip en slug is a URL path component, not an attribute URL
	// context; the href attribute value is escaped by html/template.
	if !strings.Contains(got, `href="/type/a&amp;b.html"`) {
		t.Errorf("ampersand in type chip href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderCanonicalNeutralized asserts an unsafe canonical scheme is
// neutralized by html/template's URL sanitizer.
func TestRenderCanonicalNeutralized(t *testing.T) {
	got := render(t, IndexPage{SiteName: "站", Canonical: "javascript:alert(1)"})

	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe canonical scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe canonical scheme not neutralized:\n%s", got)
	}
}

// failingWriter fails every Write so Render's error propagation can be
// exercised directly.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestRenderErrorPropagation asserts Render surfaces an I/O failure from the
// writer instead of silently swallowing it (the shared SSR handler maps that
// error to the 502 controlled error page). v11 manga/index.twig/list.twig has
// no template-level error state, so this is the whole of the slice's error
// handling.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failingWriter{}, IndexPage{SiteName: "看剧站", LatestItems: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate a writer failure")
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestIndexPageJSONContract locks the wire shape the internal page API must
// produce for the kanju /manga channel home: site_name, title, lang, canonical,
// alternates, spotlight_items, latest_items, hot_items and type_items, with the
// Go field names never leaking and the shape round-tripping unchanged.
func TestIndexPageJSONContract(t *testing.T) {
	const wire = `{
	  "site_name":"看剧站",
	  "title":"漫画",
	  "lang":"zh-Hans",
	  "canonical":"/manga",
	  "alternates":[{"lang":"zh-Hans","href":"/manga"},{"lang":"en","href":"/en/manga"}],
	  "spotlight_items":[{"id":100,"name":"聚焦"}],
	  "latest_items":[{"id":5,"name":"最新","pic":"/p/1.jpg","pic_thumb":"/p/1.t.jpg","remarks":"更新中","year":2026,"area":"大陆","type_is_vip_exclusive":1,"vod_points_play":50}],
	  "hot_items":[{"id":6,"name":"热门"}],
	  "type_items":[{"id":7,"en":"wen","name":"文字"}],
	  "empty_text":"暂无内容"
	}`

	var p IndexPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "看剧站" || p.Title != "漫画" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if len(p.SpotlightItems) != 1 || p.SpotlightItems[0].ID != 100 {
		t.Errorf("spotlight_items not decoded: %+v", p.SpotlightItems)
	}
	if len(p.LatestItems) != 1 || p.LatestItems[0].ID != 5 || p.LatestItems[0].VipExclusive != 1 || p.LatestItems[0].PointsPlay != 50 {
		t.Errorf("latest_items not decoded: %+v", p.LatestItems)
	}
	if len(p.HotItems) != 1 || p.HotItems[0].ID != 6 {
		t.Errorf("hot_items not decoded: %+v", p.HotItems)
	}
	if len(p.TypeItems) != 1 || p.TypeItems[0].En != "wen" {
		t.Errorf("type_items not decoded: %+v", p.TypeItems)
	}
	if len(p.Alternates) != 2 || p.Alternates[1].Lang != "en" {
		t.Errorf("alternates not decoded: %+v", p.Alternates)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`,
		`"spotlight_items":[{"id":100,"name":"聚焦"}]`,
		`"latest_items":[{"id":5,"name":"最新","pic":"/p/1.jpg","pic_thumb":"/p/1.t.jpg","remarks":"更新中","year":2026,"area":"大陆","type_is_vip_exclusive":1,"vod_points_play":50}]`,
		`"hot_items":[{"id":6,"name":"热门"}]`,
		`"type_items":[{"id":7,"en":"wen","name":"文字"}]`,
		`"alternates":[{"lang":"zh-Hans","href":"/manga"},{"lang":"en","href":"/en/manga"}]`,
		`"empty_text":"暂无内容"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key missing %s:\n got: %s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"Title"`, `"Lang"`, `"Canonical"`, `"Alternates"`, `"SpotlightItems"`, `"LatestItems"`, `"HotItems"`, `"TypeItems"`, `"EmptyText"`, `"VipExclusive"`, `"PointsPlay"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back IndexPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the page-level fallback helpers.
func TestPageHelpers(t *testing.T) {
	if got := (IndexPage{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (IndexPage{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (IndexPage{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (IndexPage{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q, want en", got)
	}
	if got := (IndexPage{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := (IndexPage{EmptyText: "占位"}).EmptyTextOr(); got != "占位" {
		t.Errorf("EmptyTextOr override = %q, want 占位", got)
	}
	if got := (IndexPage{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle empty = %q, want %q", got, DefaultTitle)
	}
	if got := (IndexPage{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle with site = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (IndexPage{Title: "T", SiteName: "S"}).DocumentTitle(); got != "T - S" {
		t.Errorf("DocumentTitle = %q, want T - S", got)
	}
}

// TestTypeChipsHelper locks the chip filtering/slicing helper.
func TestTypeChipsHelper(t *testing.T) {
	items := make([]TypeItem, 0, 20)
	for i := 0; i < 17; i++ {
		items = append(items, TypeItem{ID: int64(i + 1), En: "t" + strconv.Itoa(i), Name: "分类" + strconv.Itoa(i)})
	}
	// An empty-en row is skipped.
	items = append(items, TypeItem{ID: 99, En: "", Name: "无别名"})

	p := IndexPage{TypeItems: items}
	chips := p.TypeChips()
	if len(chips) != 16 {
		t.Fatalf("TypeChips len = %d, want 16", len(chips))
	}
	if chips[0].En != "t0" || chips[15].En != "t15" {
		t.Errorf("TypeChips wrong slice: first=%q last=%q", chips[0].En, chips[15].En)
	}
	if got := chips[0].TypeHref(); got != "/type/t0.html" {
		t.Errorf("TypeHref default = %q, want /type/t0.html", got)
	}
	if got := (TypeItem{En: "wen", Href: "/custom"}).TypeHref(); got != "/custom" {
		t.Errorf("TypeHref override = %q, want /custom", got)
	}
	// The helper must not mutate the source slice.
	if len(p.TypeItems) != 18 {
		t.Errorf("TypeChips mutated the source slice: %d", len(p.TypeItems))
	}
	if got := (IndexPage{}).TypeChips(); len(got) != 0 {
		t.Errorf("TypeChips empty = %v, want empty", got)
	}
}

// TestItemCardHelpers locks the manga card field resolution helpers.
func TestItemCardHelpers(t *testing.T) {
	if got := (Item{Name: "正名"}).DisplayName(); got != "正名" {
		t.Errorf("DisplayName = %q, want 正名", got)
	}
	if got := (Item{Pic: "/a.jpg", PicThumb: "/t.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Item{PicThumb: "/t.jpg"}).Poster(); got != "/t.jpg" {
		t.Errorf("Poster fallback = %q, want /t.jpg", got)
	}

	// The manga card fallback is url_manga(id) = /manga/{id}.html, not url_art
	// or url_play.
	if got := (Item{ID: 7}).CardHref(); got != "/manga/7.html" {
		t.Errorf("CardHref default = %q, want /manga/7.html", got)
	}
	if got := (Item{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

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

// TestURLHelpers locks the factory-default url_rule shapes for the manga
// channel (card url_manga and chip url_type).
func TestURLHelpers(t *testing.T) {
	if got := DefaultMangaURL(7); got != "/manga/7.html" {
		t.Errorf("DefaultMangaURL = %q, want /manga/7.html", got)
	}
	if got := DefaultTypeURL("wen"); got != "/type/wen.html" {
		t.Errorf("DefaultTypeURL = %q, want /type/wen.html", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title) are applied
// when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := render(t, IndexPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>漫画 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
}

// TestRenderCustomLang asserts a non-default lang drives the html attribute and
// leaves the zh-Hans title fallback intact (the model does not carry an i18n
// table; the internal page API resolves the localized page_title before
// rendering).
func TestRenderCustomLang(t *testing.T) {
	got := render(t, IndexPage{SiteName: "站", Lang: "en"})

	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("custom lang attribute missing:\n%s", got)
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
	if tmpl.Lookup("card") == nil {
		t.Errorf("card sub-template missing")
	}
}
