package artindex

import (
	"encoding/json"
	"strconv"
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

// TestRenderNoJSFirstScreen asserts the kanju 文章频道首页 is a standalone HTML
// document whose page bar, h1, category chips, card grid and document meta are
// served server-side, escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		TypeItems: []TypeItem{
			{ID: 1, En: "novel", Name: "小说"},
			{ID: 2, En: "prose", Name: "散文"},
		},
		LatestItems: []Item{
			{ID: 11, Name: "第一篇", Pic: "/u/1.jpg", Remarks: "热门"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>文章 - 看剧站</title>") {
		t.Errorf("derived <title> missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--art">`) {
		t.Errorf("kanju art page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">文章</span>`) {
		t.Errorf("page bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">文章</h1>`) {
		t.Errorf("page h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="筛选" data-k-filter>`) {
		t.Errorf("category chips nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-grid" data-k-inf-target>`) {
		t.Errorf("card grid with data-k-inf-target missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/art/11.html">`) {
		t.Errorf("article card missing:\n%s", got)
	}
	// The book page never emits the vod infinite-scroll data attributes.
	if strings.Contains(got, "data-k-infinite") || strings.Contains(got, "data-k-endpoint") {
		t.Errorf("art page must not emit vod infinite-scroll attributes:\n%s", got)
	}
}

// TestRenderDocumentTitle asserts the v11 `{{ _title }} - {{ site.name }}`
// suffix is joined unconditionally, including the trailing " - " when the site
// name is empty (v11 does not guard the suffix).
func TestRenderDocumentTitle(t *testing.T) {
	if got := render(t, Page{SiteName: "看剧站"}); !strings.Contains(got, "<title>文章 - 看剧站</title>") {
		t.Errorf("title with site name missing:\n%s", got)
	}
	if got := render(t, Page{}); !strings.Contains(got, "<title>文章 - </title>") {
		t.Errorf("unconditional suffix missing when site name empty:\n%s", got)
	}
	if got := render(t, Page{SiteName: "S", Title: "精选"}); !strings.Contains(got, "<title>精选 - S</title>") {
		t.Errorf("custom title with site name missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty grid renders k-rail-empty and no grid
// or card (v11 `_items|length` else branch).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty state missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty state must not render grid or cards:\n%s", got)
	}
}

// TestRenderEmptyTextOverride asserts EmptyText replaces the empty-state copy.
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", EmptyText: "没有文章"})
	if !strings.Contains(got, `<div class="k-rail-empty">没有文章</div>`) {
		t.Errorf("empty text override missing:\n%s", got)
	}
}

// TestRenderDisplayItems asserts the grid source chain latest_items → hot_items
// → empty (v11 `items|default(latest_items|default(hot_items|default([])))`).
func TestRenderDisplayItems(t *testing.T) {
	latest := Item{ID: 1, Name: "最新"}
	hot := Item{ID: 2, Name: "热门"}

	if got := render(t, Page{LatestItems: []Item{latest}, HotItems: []Item{hot}}); !strings.Contains(got, `href="/art/1.html"`) {
		t.Errorf("latest_items must win over hot_items:\n%s", got)
	}
	if got := render(t, Page{HotItems: []Item{hot}}); !strings.Contains(got, `href="/art/2.html"`) {
		t.Errorf("hot_items must be the fallback when latest_items empty:\n%s", got)
	}
	if got := render(t, Page{}); strings.Contains(got, "k-lcard") {
		t.Errorf("empty source must render empty state, not cards:\n%s", got)
	}
}

// TestRenderTypeChips asserts the v11 chip processing order: truncate to 16
// first, then drop empty-en chips; and the url_type / Href fallback.
func TestRenderTypeChips(t *testing.T) {
	// 17 chips: chip 0 has empty en, chips 1..15 have en, chip 16 (the 17th)
	// has en. v11 `slice(0, 16)` drops chip 16 BEFORE the en filter, so it must
	// never render even though its en is non-empty.
	items := make([]TypeItem, 0, 17)
	items = append(items, TypeItem{ID: 0, En: "", Name: "空分类"})
	for i := 1; i <= 15; i++ {
		items = append(items, TypeItem{ID: int64(i), En: "t" + strconv.Itoa(i), Name: "分类" + strconv.Itoa(i)})
	}
	items = append(items, TypeItem{ID: 99, En: "dropped", Name: "被截断"})

	got := render(t, Page{SiteName: "看剧站", TypeItems: items})

	if !strings.Contains(got, `<a href="/type/t1.html">分类1</a>`) {
		t.Errorf("first chip missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/t15.html">分类15</a>`) {
		t.Errorf("last in-range chip missing:\n%s", got)
	}
	if strings.Contains(got, "空分类") || strings.Contains(got, "被截断") {
		t.Errorf("empty-en or beyond-16 chip must not render:\n%s", got)
	}
	if strings.Contains(got, "/type/dropped.html") {
		t.Errorf("chip beyond the 16 cap must be dropped before the en filter:\n%s", got)
	}

	// Href override wins over the url_type fallback.
	got = render(t, Page{SiteName: "看剧站", TypeItems: []TypeItem{{ID: 1, En: "novel", Name: "小说", Href: "/custom/novel"}}})
	if !strings.Contains(got, `<a href="/custom/novel">小说</a>`) {
		t.Errorf("chip Href override missing:\n%s", got)
	}
}

// TestRenderTypeNavRendersWhenAllEnEmpty asserts the v11 nav renders whenever
// type_items is non-empty, even if every chip's en is empty (the nav is then
// simply empty). This locks the slice-then-filter order.
func TestRenderTypeNavRendersWhenAllEnEmpty(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", TypeItems: []TypeItem{{ID: 1, En: "", Name: "空"}}})

	if !strings.Contains(got, `<nav class="k-chips k-chips--filters" aria-label="筛选" data-k-filter>`) {
		t.Errorf("nav must render for a non-empty type_items:\n%s", got)
	}
	if strings.Contains(got, `<a href="/type/`) {
		t.Errorf("empty-en chip must not render an <a>:\n%s", got)
	}
}

// TestRenderTypeNavAbsent asserts no nav renders when type_items is empty.
func TestRenderTypeNavAbsent(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})
	if strings.Contains(got, "k-chips") {
		t.Errorf("empty type_items must not render a chips nav:\n%s", got)
	}
}

// TestRenderCardHref asserts the card target chain: it.url → url_art(id) → "#".
func TestRenderCardHref(t *testing.T) {
	cases := []struct {
		name string
		item Item
		want string
	}{
		{"url", Item{ID: 1, Name: "A", Href: "/explicit"}, "/explicit"},
		{"url_art", Item{ID: 42, Name: "A"}, "/art/42.html"},
		{"hash", Item{Name: "A"}, "#"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := render(t, Page{LatestItems: []Item{c.item}})
			if !strings.Contains(got, `<a class="k-lcard" href="`+c.want+`">`) {
				t.Errorf("card href = want %q:\n%s", c.want, got)
			}
		})
	}
}

// TestRenderCardPoster asserts the poster chain: pic → pic_thumb → placeholder.
func TestRenderCardPoster(t *testing.T) {
	cases := []struct {
		name string
		item Item
		want string
	}{
		{"pic", Item{ID: 1, Name: "A", Pic: "/u/p.jpg"}, "/u/p.jpg"},
		{"pic_thumb", Item{ID: 1, Name: "A", PicThumb: "/u/t.jpg"}, "/u/t.jpg"},
		{"placeholder", Item{ID: 1, Name: "A"}, PlaceholderPoster},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := render(t, Page{LatestItems: []Item{c.item}})
			if !strings.Contains(got, `<img class="k-lcard__img" src="`+c.want+`"`) {
				t.Errorf("poster = want %q:\n%s", c.want, got)
			}
		})
	}
}

// TestRenderCardMeta asserts the sub-line chain: sub → blurb → "year · area" →
// year → area → empty, skipping a sub equal to the name (v11 _sub derivation).
func TestRenderCardMeta(t *testing.T) {
	cases := []struct {
		name string
		item Item
		want string
	}{
		{"sub", Item{ID: 1, Name: "A", Sub: "副标题"}, "副标题"},
		{"blurb", Item{ID: 1, Name: "A", Blurb: "简介"}, "简介"},
		{"year_area", Item{ID: 1, Name: "A", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{"year", Item{ID: 1, Name: "A", Year: 2024}, "2024"},
		{"area", Item{ID: 1, Name: "A", Area: "大陆"}, "大陆"},
		{"sub_equals_name_derives", Item{ID: 1, Name: "同名", Sub: "同名", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{"empty", Item{ID: 1, Name: "A"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := render(t, Page{LatestItems: []Item{c.item}})
			if c.want == "" {
				if strings.Contains(got, "k-lcard__meta") {
					t.Errorf("empty meta must not render the meta span:\n%s", got)
				}
				return
			}
			if !strings.Contains(got, `<span class="k-lcard__meta">`+c.want+`</span>`) {
				t.Errorf("meta = want %q:\n%s", c.want, got)
			}
		})
	}
}

// TestRenderCardLocks asserts the vip/coins lock badges, including the v11
// `_coin_price > 0` strictness (a negative price renders no lock).
func TestRenderCardLocks(t *testing.T) {
	vip := Item{ID: 1, Name: "A", VipExclusive: 1}
	if got := render(t, Page{LatestItems: []Item{vip}}); !strings.Contains(got, `k-lcard__lock--vip" title="会员专享">`) || !strings.Contains(got, ">VIP</span>") {
		t.Errorf("vip lock missing:\n%s", got)
	}

	coins := Item{ID: 1, Name: "A", Points: 5}
	if got := render(t, Page{LatestItems: []Item{coins}}); !strings.Contains(got, `k-lcard__lock--coins" title="需 5 金币">`) || !strings.Contains(got, "<span>5</span>") {
		t.Errorf("coins lock missing:\n%s", got)
	}

	// PointsPlay wins over Points.
	coins = Item{ID: 1, Name: "A", PointsPlay: 3, Points: 9}
	if got := render(t, Page{LatestItems: []Item{coins}}); !strings.Contains(got, `title="需 3 金币"`) {
		t.Errorf("points_play must win over points:\n%s", got)
	}

	// Zero points render no lock.
	if got := render(t, Page{LatestItems: []Item{{ID: 1, Name: "A"}}}); strings.Contains(got, "k-lcard__locks") {
		t.Errorf("zero points must not render a lock:\n%s", got)
	}

	// Negative points render no lock (v11 `_coin_price > 0`).
	if got := render(t, Page{LatestItems: []Item{{ID: 1, Name: "A", Points: -5}}}); strings.Contains(got, "k-lcard__locks") {
		t.Errorf("negative points must not render a lock (v11 _coin_price > 0):\n%s", got)
	}
}

// TestRenderCardBadge asserts the remarks badge renders when non-empty.
func TestRenderCardBadge(t *testing.T) {
	got := render(t, Page{LatestItems: []Item{{ID: 1, Name: "A", Remarks: "连载中"}}})
	if !strings.Contains(got, `<span class="k-lcard__badge">连载中</span>`) {
		t.Errorf("remarks badge missing:\n%s", got)
	}
	if got := render(t, Page{LatestItems: []Item{{ID: 1, Name: "A"}}}); strings.Contains(got, "k-lcard__badge") {
		t.Errorf("empty remarks must not render a badge:\n%s", got)
	}
}

// TestRenderEscapesXSS asserts html/template contextual escaping of the card
// name (title/alt), remarks badge and meta line.
func TestRenderEscapesXSS(t *testing.T) {
	got := render(t, Page{LatestItems: []Item{{
		ID:      1,
		Name:    `第一篇 <b>危险</b>`,
		Remarks: `<i>角标</i>`,
		Sub:     `<script>alert(1)</script>`,
	}}})
	for _, raw := range []string{"<b>危险</b>", "<i>角标</i>", "<script>alert(1)</script>"} {
		if strings.Contains(got, raw) {
			t.Errorf("unescaped XSS leaked %q:\n%s", raw, got)
		}
	}
	// The title span and the img alt are separate escaping contexts; assert
	// each independently so an alt hit cannot mask a title leak (the
	// fault-injection guard below targets the title span alone).
	if !strings.Contains(got, `<span class="k-lcard__title">第一篇 &lt;b&gt;危险&lt;/b&gt;</span>`) {
		t.Errorf("card title span not escaped:\n%s", got)
	}
	if !strings.Contains(got, `alt="第一篇 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("card img alt not escaped:\n%s", got)
	}
}

// TestRenderEscapesURL asserts unsafe URL schemes are neutralized in href/src.
func TestRenderEscapesURL(t *testing.T) {
	got := render(t, Page{LatestItems: []Item{{ID: 1, Name: "A", Href: "javascript:alert(1)"}}})
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL leaked:\n%s", got)
	}
	if !strings.Contains(got, "ZgotmplZ") {
		t.Errorf("unsafe URL must be neutralized:\n%s", got)
	}
}

// TestRenderEscapedTitleWithSiteSuffix asserts the document title and the
// apple-mobile-web-app-title content are escaped even when the site name
// carries markup (fault-injection guard: replacing DocumentTitle with a
// template.HTML must fail this assertion).
func TestRenderEscapedTitleWithSiteSuffix(t *testing.T) {
	got := render(t, Page{SiteName: `<script>站点</script>`, Title: `小说<b>频道</b>`})
	if !strings.Contains(got, "<title>小说&lt;b&gt;频道&lt;/b&gt; - &lt;script&gt;站点&lt;/script&gt;</title>") {
		t.Errorf("escaped title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="apple-mobile-web-app-title" content="&lt;script&gt;站点&lt;/script&gt;">`) {
		t.Errorf("escaped apple-mobile-web-app-title missing:\n%s", got)
	}
}

// TestRenderMetaText asserts the SEO meta normalization: whitespace collapse,
// trim, and UTF-8 rune truncation at 150 (description) and 200 (keywords), and
// the v11 keywords-before-description output order.
func TestRenderMetaText(t *testing.T) {
	desc := strings.Repeat("很长", 100) // 200 runes, must truncate to 150
	key := "  a\nb\tc  "
	got := render(t, Page{SiteName: "S", Description: desc, Keywords: key})

	descIdx := strings.Index(got, `name="description"`)
	keyIdx := strings.Index(got, `name="keywords"`)
	if keyIdx == -1 || descIdx == -1 || keyIdx > descIdx {
		t.Errorf("keywords must precede description (v11 seo_meta.twig order):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="a b c">`) {
		t.Errorf("keywords whitespace collapse missing:\n%s", got)
	}
	// The truncated description is 150 runes.
	wantDesc := strings.Repeat("很长", 75)
	if !strings.Contains(got, `<meta name="description" content="`+wantDesc+`">`) {
		t.Errorf("description must be truncated to 150 runes:\n%s", got)
	}
	// Empty description/keywords render no meta tag.
	got = render(t, Page{SiteName: "S"})
	if strings.Contains(got, "name=\"description\"") || strings.Contains(got, "name=\"keywords\"") {
		t.Errorf("empty SEO meta must be omitted:\n%s", got)
	}
}

// TestRenderFaviconAppleTouch asserts the theme-logo vs built-in branches for
// the favicon and apple-touch-icon (v11 base.twig `theme('logo')`), and the
// apple-mobile-web-app-title meta.
func TestRenderFaviconAppleTouch(t *testing.T) {
	// Built-in fallbacks when no theme logo is configured.
	got := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(got, `<link rel="icon" type="image/png" sizes="32x32" href="/theme/kanju/asset/images/brand/favicon-32.png">`) {
		t.Errorf("built-in favicon-32 missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" type="image/png" sizes="192x192" href="/theme/kanju/asset/images/brand/icon-192.png">`) {
		t.Errorf("built-in favicon-192 missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="apple-touch-icon" sizes="180x180" href="/theme/kanju/asset/images/brand/icon-180.png">`) {
		t.Errorf("built-in apple-touch-icon missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="apple-mobile-web-app-title" content="看剧站">`) {
		t.Errorf("apple-mobile-web-app-title missing:\n%s", got)
	}

	// Theme logo overrides.
	got = render(t, Page{SiteName: "看剧站", LogoIcon: "https://cdn.example/logo.png", LogoWebapp: "https://cdn.example/icon.png"})
	if !strings.Contains(got, `<link rel="icon" href="https://cdn.example/logo.png">`) {
		t.Errorf("theme logo favicon missing:\n%s", got)
	}
	if strings.Contains(got, "favicon-32.png") {
		t.Errorf("built-in favicon must not render when a theme logo is set:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="apple-touch-icon" sizes="180x180" href="https://cdn.example/icon.png">`) {
		t.Errorf("theme logo apple-touch-icon missing:\n%s", got)
	}
}

// TestRenderAlternates asserts hreflang alternates are emitted in order.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName:   "S",
		Canonical:  "/art",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/art"}, {Lang: "en", Href: "/en/art"}},
	})
	if !strings.Contains(got, `<link rel="canonical" href="/art">`) {
		t.Errorf("canonical missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderJSONRoundTrip asserts the page model survives a JSON round trip
// (the internal page API hands this model to Render as JSON).
func TestRenderJSONRoundTrip(t *testing.T) {
	in := Page{
		SiteName:    "看剧站",
		Title:       "文章",
		Lang:        "zh-Hans",
		Canonical:   "/art",
		Description: "站点文章频道",
		Keywords:    "文章,小说",
		LogoIcon:    "https://cdn.example/logo.png",
		LogoWebapp:  "https://cdn.example/icon.png",
		TypeItems:   []TypeItem{{ID: 1, En: "novel", Name: "小说"}},
		LatestItems: []Item{{ID: 11, Name: "第一篇", Pic: "/u/1.jpg", Remarks: "热门"}},
		HotItems:    []Item{{ID: 12, Name: "热文"}},
		EmptyText:   "暂无",
		Alternates:  []Alternate{{Lang: "en", Href: "/en/art"}},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var out Page
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	got := render(t, out)
	if !strings.Contains(got, `<a class="k-lcard" href="/art/11.html">`) {
		t.Errorf("round-tripped model failed to render the card:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/type/novel.html">小说</a>`) {
		t.Errorf("round-tripped model failed to render the chip:\n%s", got)
	}
	if it := out.LatestItems[0]; it.NameFallback || it.SubFallback || it.RemarksFallback || it.BlurbFallback {
		t.Errorf("unexpected fallback flags set on round trip: %+v", it)
	}
}

// TestHelpers pins the URL/fallback helpers against the v11 factory defaults.
func TestHelpers(t *testing.T) {
	if got := DefaultArtURL(42); got != "/art/42.html" {
		t.Errorf("DefaultArtURL(42) = %q, want /art/42.html", got)
	}
	if got := DefaultTypeURL("novel"); got != "/type/novel.html" {
		t.Errorf("DefaultTypeURL(novel) = %q, want /type/novel.html", got)
	}
	if got := (Page{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr empty = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr empty = %q, want %q", got, DefaultLang)
	}
	if got := (Page{}).EmptyTextOr(); got != DefaultEmptyText {
		t.Errorf("EmptyTextOr empty = %q, want %q", got, DefaultEmptyText)
	}
	if got := metaText("  a\nb\tc  ", 10); got != "a b c" {
		t.Errorf("metaText whitespace collapse = %q, want %q", got, "a b c")
	}
	if got := metaText("一二三四五", 3); got != "一二三" {
		t.Errorf("metaText rune truncation = %q, want %q", got, "一二三")
	}
	// Item helpers.
	it := Item{ID: 5, Name: "N", PicThumb: "/t.jpg", Points: 4, PointsPlay: 7}
	if got := it.Poster(); got != "/t.jpg" {
		t.Errorf("Poster pic_thumb = %q, want /t.jpg", got)
	}
	if got := it.CoinPrice(); got != 7 {
		t.Errorf("CoinPrice points_play = %d, want 7", got)
	}
	if !it.HasCoins() || !it.HasLock() {
		t.Errorf("positive coin price must report coins/lock")
	}
	if (Item{ID: 5, Name: "N", Points: -1}).HasLock() {
		t.Errorf("negative coin price must not report a lock")
	}
}
