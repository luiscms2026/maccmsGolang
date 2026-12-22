package manga_show

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju /manga/show page is a standalone
// HTML document whose title/heading are server-rendered (with the v11
// " - {site.name}" suffix), escaped, uses the book shell (module=art) instead
// of the movie browse shell, and whose first screen has no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: `合成 <站> "名" & 详情`,
		Title:    `全部 <文章> "标题" & 详情`,
		Lang:     "zh-Hans",
		Items:    []Item{{ID: 1, Name: "第一篇", Year: 2026, Area: "大陆"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const title = `全部 &lt;文章&gt; &#34;标题&#34; &amp; 详情`
	const site = `合成 &lt;站&gt; &#34;名&#34; &amp; 详情`
	if !strings.Contains(got, "<title>"+title+" - "+site+"</title>") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+title+"</h1>") {
		t.Errorf("escaped heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-page__bar-title\">"+title+"</span>") {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<文章>") || strings.Contains(got, "<站>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-page--book k-page--art">`) {
		t.Errorf("kanju book page shell (module=art) missing:\n%s", got)
	}
	if strings.Contains(got, "data-k-infinite") || strings.Contains(got, "data-k-browse") {
		t.Errorf("art module list must not render the movie browse/infinite shell:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/"`) {
		t.Errorf("back link to / missing:\n%s", got)
	}
}

// TestRenderTitleFallback locks the <title> fallback: an explicit Title is
// used, an empty title falls back to "全部漫画" (v11 show_manga), and the site
// name is always appended with v11's fixed " - " separator.
func TestRenderTitleFallback(t *testing.T) {
	got := render(t, ShowPage{SiteName: "站"})
	if !strings.Contains(got, "<title>全部漫画 - 站</title>") {
		t.Errorf("empty title must fall back to 全部漫画 in <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">全部漫画</h1>`) {
		t.Errorf("empty title must fall back to 全部漫画 in <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">全部漫画</span>`) {
		t.Errorf("empty title must fall back to 全部漫画 in header bar:\n%s", got)
	}
}

// TestRenderGridInfTarget locks the P1 fix: the v11 generic list always emits
// `data-k-inf-target` on the card grid (even for the art module, which has no
// infinite scroll).
func TestRenderGridInfTarget(t *testing.T) {
	got := render(t, ShowPage{SiteName: "站", Items: []Item{{ID: 1, Name: "文章"}}})
	if !strings.Contains(got, `<div class="k-grid" data-k-inf-target>`) {
		t.Errorf("grid must carry the unconditional data-k-inf-target attribute:\n%s", got)
	}
	if strings.Contains(got, "data-k-infinite") || strings.Contains(got, "data-k-endpoint") {
		t.Errorf("art module list must not carry infinite-scroll markers:\n%s", got)
	}
}

// TestRenderNoFilterChips locks the negative case: manga/show must not render the
// vod-only type/year filter chips (v11 `_is_vod and children|length`), nor any
// infinite-scroll hint.
func TestRenderNoFilterChips(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:   "站",
		Items:      []Item{{ID: 1, Name: "文章"}},
		Pagination: Pagination{Page: 1, TotalPages: 5},
	})
	if strings.Contains(got, "k-chips") {
		t.Errorf("manga/show must not render filter chips:\n%s", got)
	}
	if strings.Contains(got, "?year=") || strings.Contains(got, "?tid=") {
		t.Errorf("manga/show must not render year/type filter links:\n%s", got)
	}
	if strings.Contains(got, "data-k-infinite") || strings.Contains(got, "data-k-inf-hint") {
		t.Errorf("manga/show must not render infinite-scroll markers:\n%s", got)
	}
}

// TestRenderPlaceholderPoster locks the P1 fix: the no-poster placeholder is
// the v11 asset('images/placeholder/poster-1.svg') resolved path
// (/theme/kanju/asset/images/placeholder/poster-1.svg), not the non-existent
// /theme/kanju/images/... path.
func TestRenderPlaceholderPoster(t *testing.T) {
	got := render(t, ShowPage{SiteName: "站", Items: []Item{{ID: 1, Name: "无封面"}}})
	if !strings.Contains(got, `src="/theme/kanju/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("correct v11 placeholder poster path missing:\n%s", got)
	}
	if strings.Contains(got, "/theme/kanju/images/placeholder/") {
		t.Errorf("wrong (non-existent) placeholder path must not be emitted:\n%s", got)
	}

	// pic wins over pic_thumb, which wins over the placeholder.
	got = render(t, ShowPage{SiteName: "站", Items: []Item{{ID: 1, Name: "有封面", Pic: "/p/1.jpg", PicThumb: "/p/1.t.jpg"}}})
	if !strings.Contains(got, `src="/p/1.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	got = render(t, ShowPage{SiteName: "站", Items: []Item{{ID: 1, Name: "缩略图", PicThumb: "/p/1.t.jpg"}}})
	if !strings.Contains(got, `src="/p/1.t.jpg"`) {
		t.Errorf("card pic_thumb fallback missing:\n%s", got)
	}
}

// TestRenderCardHrefFallback locks the v11 art content_card fallback: explicit
// Href → url_manga(id) → "#", never an empty href.
func TestRenderCardHrefFallback(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "站",
		Items: []Item{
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
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("card '#' fallback missing:\n%s", got)
	}
	if strings.Contains(got, `href=""`) {
		t.Errorf("empty href must not be emitted:\n%s", got)
	}
}

// TestRenderCardFields asserts the card title/meta/poster/badge are
// server-rendered and escaped, with the book 2/3 poster ratio applied to every
// art card.
func TestRenderCardFields(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items: []Item{
			{
				ID:      1,
				Name:    `危险 <b>标题</b>`,
				Pic:     "/img/1.jpg",
				Remarks: "更新中 & 热",
				Sub:     "简介 & 更多",
				Year:    2024,
				Area:    "大陆",
			},
		},
	})

	if strings.Contains(got, "<b>标题</b>") {
		t.Errorf("card title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "危险 &lt;b&gt;标题&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, `>更新中 &amp; 热<`) {
		t.Errorf("ampersand in remarks badge not escaped:\n%s", got)
	}
	if !strings.Contains(got, `>简介 &amp; 更多<`) {
		t.Errorf("ampersand in sub meta not escaped:\n%s", got)
	}
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("art card 2/3 poster ratio style missing:\n%s", got)
	}
}

// TestRenderSubDerivation asserts the "year · area" / year / area derivation
// used when sub is empty or equals the name.
func TestRenderSubDerivation(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, Name: "某篇", Year: 2024, Area: "大陆"},
			{ID: 2, Name: "某文", Year: 2023},
			{ID: 3, Name: "某章", Area: "美国"},
		},
	})
	if !strings.Contains(got, "2024 · 大陆") {
		t.Errorf("year · area derivation missing:\n%s", got)
	}
	if !strings.Contains(got, ">2023<") {
		t.Errorf("year-only derivation missing:\n%s", got)
	}
	if !strings.Contains(got, ">美国<") {
		t.Errorf("area-only derivation missing:\n%s", got)
	}
}

// TestRenderCardLocks asserts the vip/coins lock badges render with the v11
// crown/coins SVG icons, and that a non-positive coin price never renders the
// coins badge (v11 `_coin_price > 0`).
func TestRenderCardLocks(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "站",
		Items: []Item{
			{ID: 1, Name: "VIP篇", VipExclusive: 1, PointsPlay: 50},
			{ID: 2, Name: "积分篇", Points: 30},
		},
	})

	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--vip" title="会员专享">`) {
		t.Errorf("vip lock missing:\n%s", got)
	}
	if !strings.Contains(got, `M11.5 2.5 8 7l-4.5-2L5 17h14l1.5-12L16 7l-3.5-4.5a1 1 0 0 0-1 0Z`) {
		t.Errorf("vip crown icon path missing:\n%s", got)
	}
	if !strings.Contains(got, `>VIP<`) {
		t.Errorf("member badge text missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 50 金币">`) {
		t.Errorf("coins lock (points_play) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__lock k-lcard__lock--coins" title="需 30 金币">`) {
		t.Errorf("coins lock (points fallback) missing:\n%s", got)
	}
	if !strings.Contains(got, `cx="8" cy="8" r="6"`) {
		t.Errorf("coins icon path missing:\n%s", got)
	}
	if strings.Count(got, "k-lcard__locks") != 2 {
		t.Errorf("expected exactly two k-lcard__locks containers, got %d:\n%s", strings.Count(got, "k-lcard__locks"), got)
	}
}

// TestRenderCoinPricePositiveGate locks the P2 fix: a negative coin price must
// not render the coins badge (v11 `_coin_price > 0`), including when VIP is
// also set.
func TestRenderCoinPricePositiveGate(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "站",
		Items: []Item{
			{ID: 1, Name: "负价", Points: -5},
			{ID: 2, Name: "VIP负价", VipExclusive: 1, Points: -5},
		},
	})
	if strings.Contains(got, "k-lcard__lock--coins") {
		t.Errorf("negative coin price must not render the coins badge:\n%s", got)
	}
	if strings.Contains(got, "-5") {
		t.Errorf("negative coin price leaked into output:\n%s", got)
	}
	if !strings.Contains(got, "k-lcard__lock--vip") {
		t.Errorf("VIP lock must still render when coin price is negative:\n%s", got)
	}
}

// TestRenderPager locks the v11 page-based pager: prev/next buttons with
// data-k-page and the "上一页"/"下一页" labels, and the "{page} / {total_pages}"
// counter.
func TestRenderPager(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:   "站",
		Items:      []Item{{ID: 1, Name: "文章"}},
		Pagination: Pagination{Page: 2, TotalPages: 5},
	})

	if !strings.Contains(got, `<nav class="k-pager" aria-label="下一页">`) {
		t.Errorf("pager nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-pager__btn" href="?page=1" data-k-page="1">上一页</a>`) {
		t.Errorf("prev page button missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-pager__btn" href="?page=3" data-k-page="3">下一页</a>`) {
		t.Errorf("next page button missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-pager__now">2 / 5</span>`) {
		t.Errorf("pager counter missing:\n%s", got)
	}
}

// TestRenderPagerEdges asserts the prev button is omitted on the first page and
// the next button on the last page, and that no pager renders when total_pages
// <= 1.
func TestRenderPagerEdges(t *testing.T) {
	first := render(t, ShowPage{
		SiteName:   "站",
		Items:      []Item{{ID: 1, Name: "文章"}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
	})
	if strings.Contains(first, ">上一页</a>") {
		t.Errorf("prev button must be omitted on the first page:\n%s", first)
	}
	if !strings.Contains(first, ">下一页</a>") {
		t.Errorf("next button must render on the first page:\n%s", first)
	}

	last := render(t, ShowPage{
		SiteName:   "站",
		Items:      []Item{{ID: 1, Name: "文章"}},
		Pagination: Pagination{Page: 3, TotalPages: 3},
	})
	if !strings.Contains(last, ">上一页</a>") {
		t.Errorf("prev button must render on the last page:\n%s", last)
	}
	if strings.Contains(last, ">下一页</a>") {
		t.Errorf("next button must be omitted on the last page:\n%s", last)
	}

	one := render(t, ShowPage{
		SiteName:   "站",
		Items:      []Item{{ID: 1, Name: "文章"}},
		Pagination: Pagination{Page: 1, TotalPages: 1},
	})
	if strings.Contains(one, "k-pager") {
		t.Errorf("pager must not render when total_pages <= 1:\n%s", one)
	}
}

// TestRenderEmptyState asserts an itemless page renders the server-side
// placeholder and no grid, still without JavaScript, and that a custom
// empty_text overrides the default.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无内容</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-grid") || strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a grid or cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, ShowPage{SiteName: "看剧站", EmptyText: "暂无文章"})
	if !strings.Contains(custom, `<div class="k-rail-empty">暂无文章</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderSEO asserts canonical/alternates render server-side without
// JavaScript, and that referrer/theme-color (v11 base.twig) are present.
func TestRenderSEO(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/manga/show",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/manga/show"},
			{Lang: "en", Href: "/en/manga/show"},
		},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/manga/show">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/manga/show">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga/show">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/manga/show?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "en", Href: "/en/manga/show?a=1&b=2"},
		},
		Items: []Item{
			{ID: 1, Name: "带参数", Href: "/manga/1.html?x=1&y=2"},
			{ID: 2, Name: "危险协议", Href: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/manga/show?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga/show?a=1&amp;b=2">`) {
		t.Errorf("ampersand in alternate href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderLangDefault locks the default html lang attribute.
func TestRenderLangDefault(t *testing.T) {
	got := render(t, ShowPage{SiteName: "看剧站"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the kanju /manga/show page: field names and the resolved fallbacks,
// and that a legal response round-trips through the model unchanged.
func TestShowPageJSONContract(t *testing.T) {
	const wire = `{
	  "site_name":"看剧站",
	  "title":"全部漫画",
	  "lang":"zh-Hans",
	  "canonical":"/manga/show",
	  "alternates":[{"lang":"zh-Hans","href":"/manga/show"},{"lang":"en","href":"/en/manga/show"}],
	  "items":[{"id":1,"name":"第一篇","pic":"/p/1.jpg","year":2024,"area":"大陆"}],
	  "pagination":{"page":1,"per_page":20,"total":100,"total_pages":5},
	  "empty_text":"暂无内容"
	}`

	var p ShowPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "看剧站" || p.Title != "全部漫画" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if len(p.Items) != 1 || p.Items[0].ID != 1 || p.Items[0].Area != "大陆" {
		t.Errorf("items not decoded: %+v", p.Items)
	}
	if p.Pagination.Page != 1 || p.Pagination.PerPage != 20 || p.Pagination.TotalPages != 5 {
		t.Errorf("pagination not decoded: %+v", p.Pagination)
	}
	if len(p.Alternates) != 2 || p.Alternates[1].Lang != "en" {
		t.Errorf("alternates not decoded: %+v", p.Alternates)
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal round-trip: %v", err)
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
	if got := (Item{Pic: "/a.jpg", PicThumb: "/t.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Item{PicThumb: "/t.jpg"}).Poster(); got != "/t.jpg" {
		t.Errorf("Poster fallback = %q, want /t.jpg", got)
	}
	if got := (Item{ID: 7}).CardHref(); got != "/manga/7.html" {
		t.Errorf("CardHref default = %q, want /manga/7.html", got)
	}
	if got := (Item{ID: 7, Href: "/custom"}).CardHref(); got != "/custom" {
		t.Errorf("CardHref override = %q, want /custom", got)
	}
	if got := (Item{}).CardHref(); got != "#" {
		t.Errorf("CardHref empty = %q, want #", got)
	}

	if got := (Item{PointsPlay: 50, Points: 30}).CoinPrice(); got != 50 {
		t.Errorf("CoinPrice = %d, want 50", got)
	}
	if got := (Item{Points: 30}).CoinPrice(); got != 30 {
		t.Errorf("CoinPrice fallback = %d, want 30", got)
	}
	if !(Item{Points: 1}).HasCoins() {
		t.Errorf("HasCoins should be true for positive price")
	}
	if (Item{Points: -1}).HasCoins() || (Item{Points: 0}).HasCoins() {
		t.Errorf("HasCoins should be false for non-positive price (v11 _coin_price > 0)")
	}
	if !(Item{VipExclusive: 1}).HasLock() || !(Item{Points: 1}).HasLock() {
		t.Errorf("HasLock should be true for vip or coins")
	}
	if (Item{Points: -1}).HasLock() {
		t.Errorf("HasLock should be false for a negative-only coin price")
	}
}

// TestPaginationHelpers locks the page-based pager helpers.
func TestPaginationHelpers(t *testing.T) {
	pg := Pagination{Page: 2, TotalPages: 5}
	if !pg.HasMore() {
		t.Errorf("HasMore should be true for total_pages > 1")
	}
	if !pg.HasPrev() || !pg.HasNext() {
		t.Errorf("middle page should have both prev and next")
	}
	if pg.PrevPage() != 1 || pg.NextPage() != 3 {
		t.Errorf("Prev/NextPage = %d/%d, want 1/3", pg.PrevPage(), pg.NextPage())
	}
	if (Pagination{Page: 1, TotalPages: 1}).HasMore() {
		t.Errorf("HasMore should be false for total_pages <= 1")
	}
	if (Pagination{Page: 0, TotalPages: 3}).PageValue() != 1 {
		t.Errorf("PageValue should default to 1 (v11 |default(1))")
	}
	if (Pagination{PerPage: 0}).PerPageValue() != 20 {
		t.Errorf("PerPageValue should default to 20 (v11 |default(20))")
	}
}

// TestURLHelpers locks the factory-default url_rule.art shape.
func TestURLHelpers(t *testing.T) {
	if got := DefaultMangaURL(7); got != "/manga/7.html" {
		t.Errorf("DefaultMangaURL = %q, want /manga/7.html", got)
	}
}

// failingWriter fails every Write so Render's error propagation (the slice's
// error state path) can be exercised directly.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestRenderErrorPropagation asserts the slice's error state: Render surfaces an
// I/O failure from the writer instead of silently swallowing it.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failingWriter{}, ShowPage{SiteName: "看剧站", Items: []Item{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate a writer failure")
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("show.html"), which is the exact value the internal page API
// must return in page.Model.Template once the render embed glob includes
// templates/kanju/manga_show/*.html.
func TestRenderTemplateName(t *testing.T) {
	if showTmpl.Name() != "show.html" {
		t.Errorf("template base name = %q, want %q", showTmpl.Name(), "show.html")
	}
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(%q) is nil", "show.html")
	}
	if showTmpl.Lookup("card") == nil {
		t.Errorf("card sub-template missing")
	}
}
