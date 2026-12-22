package short_drama_index

import (
	"encoding/json"
	"fmt"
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

// TestRenderNoJSFirstScreen asserts the kanju short-drama page is a standalone
// HTML document whose shell, stylesheets and data-* hooks are served
// server-side with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1, VodID: 1, Title: "第一集"}}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>短剧 - 看剧站</title>") {
		t.Errorf("derived <title> missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/kanju/asset/css/short.css?v=1797500100">`) {
		t.Errorf("short.css stylesheet (with v11 version query) missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/kanju/asset/css/player.css?v=1796400016">`) {
		t.Errorf("player.css stylesheet (with v11 version query) missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-short" data-k-short data-index="0" data-total="1" style="--sd-dbl-w: 160px"`) {
		t.Errorf("k-short shell with fixed data-index=0 and default --sd-dbl-w missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-asset-base="/theme/kanju/asset/images/placeholder/"`) {
		t.Errorf("data-k-asset-base missing:\n%s", got)
	}
	if !strings.Contains(got, `data-feed-url="/api/plugins/kanjutheme/short-drama/feed"`) {
		t.Errorf("data-feed-url missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the empty feed renders the v11 empty placeholder
// and no k-short shell.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-page"><p class="k-rail-empty">暂无短剧内容，请先在后台采集影片。</p></div>`) {
		t.Errorf("empty state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-short") {
		t.Errorf("empty state must not render the k-short shell:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderSlides asserts each item renders as a slide, the first slide gets
// is-active, and the slide data attributes resolve faithfully.
func TestRenderSlides(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, VodID: 1, Title: "第一集", Ep: "第1集", Heat: 100, CommentCount: 3, Href: "/short-drama/1"},
			{ID: 2, VodID: 0, Title: "第二集", Ep: "第2集", Heat: 50, Href: ""},
		},
	})

	if !strings.Contains(got, `<section class="k-short__slide is-active"`) {
		t.Errorf("first slide is-active class missing:\n%s", got)
	}
	if strings.Count(got, "data-k-short-slide") != 2 {
		t.Errorf("expected 2 slides, got %d:\n%s", strings.Count(got, "data-k-short-slide"), got)
	}
	if !strings.Contains(got, `data-total="2"`) {
		t.Errorf("data-total must equal item count:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-short__count" data-k-short-count>1 / 2</span>`) {
		t.Errorf("switch count missing:\n%s", got)
	}
	// data-index is 0-based (loop.index0).
	if !strings.Contains(got, `data-index="0"`) || !strings.Contains(got, `data-index="1"`) {
		t.Errorf("slide data-index must be 0-based:\n%s", got)
	}
	// second slide (no explicit href, id=2) resolves data-href default id=0 branch.
	if !strings.Contains(got, `data-href="/short-drama/2"`) {
		t.Errorf("slide data-href fallback (id default 0) missing:\n%s", got)
	}
}

// TestRenderSlideDataAttributes locks the v11 attribute resolution: vod_id wins
// over id; explicit href wins over the default; heat/comment_count are numeric.
func TestRenderSlideDataAttributes(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{{
			ID:           7,
			VodID:        9,
			Title:        "有 vod_id",
			Ep:           "全42集",
			Heat:         12345,
			CommentCount: 6,
			Href:         "/custom?x=1",
		}},
	})

	if !strings.Contains(got, `data-vod-id="9"`) {
		t.Errorf("data-vod-id must prefer vod_id over id:\n%s", got)
	}
	if !strings.Contains(got, `data-title="有 vod_id"`) {
		t.Errorf("data-title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-ep="全42集"`) {
		t.Errorf("data-ep missing:\n%s", got)
	}
	if !strings.Contains(got, `data-heat="12345"`) {
		t.Errorf("data-heat missing:\n%s", got)
	}
	if !strings.Contains(got, `data-comment-count="6"`) {
		t.Errorf("data-comment-count missing:\n%s", got)
	}
	if !strings.Contains(got, `data-href="/custom?x=1"`) {
		t.Errorf("explicit href must win over the default slide href:\n%s", got)
	}
}

// TestRenderMoreHrefDefault locks the P1 distinction: slide data-href defaults
// id to 0, but the "查看更多" link defaults id to 1.
func TestRenderMoreHrefDefault(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items:    []Item{{ID: 0, VodID: 0, Title: "无 id"}},
	})

	if !strings.Contains(got, `data-href="/short-drama/0"`) {
		t.Errorf("slide data-href default (id=0) missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-short__btn k-short__btn--primary" href="/short-drama/1">查看更多</a>`) {
		t.Errorf("more-href default (id=1) missing:\n%s", got)
	}
}

// TestRenderNextList asserts the PC up-next cover list is items[1:8], the goto
// is 1-based, and the aside is hidden when there is no next item.
func TestRenderNextList(t *testing.T) {
	items := []Item{}
	for i := 1; i <= 10; i++ {
		items = append(items, Item{ID: int64(i), VodID: int64(i), Title: fmt.Sprintf("集%d", i)})
	}
	got := render(t, Page{SiteName: "看剧站", Items: items})

	// slice(1, 8) → items[1..8] = 8 next covers (excludes the first, capped at 8).
	if strings.Count(got, "k-sd__next-item") != 8 {
		t.Errorf("expected 8 next items, got %d:\n%s", strings.Count(got, "k-sd__next-item"), got)
	}
	if !strings.Contains(got, `<h2 class="k-sd__next-h">接下来</h2>`) {
		t.Errorf("up-next heading missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="接下来"`) {
		t.Errorf("up-next aside aria-label missing:\n%s", got)
	}
	// goto is 1-based (loop.index within _next).
	if !strings.Contains(got, `data-k-short-goto="1"`) || !strings.Contains(got, `data-k-short-goto="8"`) {
		t.Errorf("next goto must be 1-based (1..8):\n%s", got)
	}
	if strings.Contains(got, `data-k-short-goto="0"`) {
		t.Errorf("next goto must not be 0-based:\n%s", got)
	}
	// the first item (集1) must not appear in the next list; the 10th (集10) must not either.
	if strings.Contains(got, `<span>集1</span>`) {
		t.Errorf("first item must not appear in the up-next list:\n%s", got)
	}
	if strings.Contains(got, `<span>集10</span>`) {
		t.Errorf("slice(1,8) must cap at 8 items:\n%s", got)
	}
	// the aside must not carry `hidden` when there are next items.
	if strings.Contains(got, `data-k-sd-next aria-label="接下来" hidden`) {
		t.Errorf("up-next aside must not be hidden when next items exist:\n%s", got)
	}

	// single-item page → no next items → aside hidden.
	single := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1, Title: "只有一集"}}})
	if !strings.Contains(single, `data-k-sd-next aria-label="接下来" hidden`) {
		t.Errorf("up-next aside must be hidden with a single item:\n%s", single)
	}
}

// TestRenderSwitch asserts the prev/next switch buttons and count render.
func TestRenderSwitch(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", Items: []Item{{ID: 1}, {ID: 2}}})

	if !strings.Contains(got, `<div class="k-short__switch" aria-hidden="true">`) {
		t.Errorf("switch shell missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-short-prev aria-label="上一条"`) {
		t.Errorf("prev button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-short-next aria-label="下一条"`) {
		t.Errorf("next button missing:\n%s", got)
	}
}

// TestRenderPosterFallback asserts poster_url > pic > placeholder resolution and
// the video/img both use the resolved src.
func TestRenderPosterFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, PosterURL: "/p/1.jpg", Pic: "/p/ignored.jpg", Title: "poster_url 优先"},
			{ID: 2, Pic: "/p/2.jpg", Title: "pic 回退"},
			{ID: 3, Title: "占位回退"},
		},
	})

	if !strings.Contains(got, `<img class="k-short__media" src="/p/1.jpg"`) {
		t.Errorf("poster_url must win over pic:\n%s", got)
	}
	if !strings.Contains(got, `<img class="k-short__media" src="/p/2.jpg"`) {
		t.Errorf("pic fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="k-short__media" src="/theme/kanju/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster fallback missing:\n%s", got)
	}
	// the video poster uses the same resolved src.
	if !strings.Contains(got, `<video class="k-short__video short-drama-video"`) {
		t.Errorf("video element missing:\n%s", got)
	}
	if !strings.Contains(got, `playsinline webkit-playsinline`) {
		t.Errorf("video boolean attributes missing:\n%s", got)
	}
}

// TestRenderEscaping asserts item fields are escaped contextually and unsafe URL
// schemes are neutralized by html/template in href/src/style-url contexts.
func TestRenderEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, Title: "第一集 <b>危险</b>", Ep: "更新中 & 热", Href: "javascript:alert(1)", PosterURL: "javascript:alert(2)"},
		},
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-title="第一集 &lt;b&gt;危险&lt;/b&gt;"`) {
		t.Errorf("escaped data-title attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "更新中 &amp; 热") {
		t.Errorf("ampersand in ep not escaped:\n%s", got)
	}
	// unsafe href neutralized in <a href>.
	if !strings.Contains(got, `<a class="k-short__btn k-short__btn--primary" href="#ZgotmplZ">`) {
		t.Errorf("unsafe more-href not neutralized:\n%s", got)
	}
	// unsafe img src neutralized.
	if !strings.Contains(got, `<img class="k-short__media" src="#ZgotmplZ"`) {
		t.Errorf("unsafe img src not neutralized:\n%s", got)
	}
	// unsafe URL inside background-image style neutralized (no javascript: emitted).
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	// data-href ends in "-href": Go html/template URL-filters it (stricter than
	// v11's `e('html_attr')`), so the javascript: value is neutralized too.
	if !strings.Contains(got, `data-href="#ZgotmplZ"`) {
		t.Errorf("unsafe data-href not neutralized:\n%s", got)
	}
}

// TestItemHelpers locks the item field resolution helpers in isolation.
func TestItemHelpers(t *testing.T) {
	if got := (Item{VodID: 9, ID: 7}).VodIDOr(); got != 9 {
		t.Errorf("VodIDOr vod_id wins: got %d, want 9", got)
	}
	if got := (Item{ID: 7}).VodIDOr(); got != 7 {
		t.Errorf("VodIDOr id fallback: got %d, want 7", got)
	}
	if got := (Item{}).VodIDOr(); got != 0 {
		t.Errorf("VodIDOr empty: got %d, want 0", got)
	}

	if got := (Item{PosterURL: "/a", Pic: "/b"}).Poster(); got != "/a" {
		t.Errorf("Poster poster_url wins: got %q", got)
	}
	if got := (Item{Pic: "/b"}).Poster(); got != "/b" {
		t.Errorf("Poster pic fallback: got %q", got)
	}
	if got := (Item{}).Poster(); got != "" {
		t.Errorf("Poster empty: got %q", got)
	}

	if got := (Item{}).Src(); got != placeholderPoster {
		t.Errorf("Src fallback: got %q, want %q", got, placeholderPoster)
	}
	if got := (Item{Pic: "/b"}).Src(); got != "/b" {
		t.Errorf("Src: got %q, want /b", got)
	}

	if got := (Item{Href: "/x", ID: 7}).SlideHref(); got != "/x" {
		t.Errorf("SlideHref href wins: got %q", got)
	}
	if got := (Item{ID: 7}).SlideHref(); got != "/short-drama/7" {
		t.Errorf("SlideHref default id: got %q", got)
	}
	if got := (Item{}).SlideHref(); got != "/short-drama/0" {
		t.Errorf("SlideHref default id=0: got %q", got)
	}

	if got := (Item{Href: "/x", ID: 7}).MoreHref(); got != "/x" {
		t.Errorf("MoreHref href wins: got %q", got)
	}
	if got := (Item{ID: 7}).MoreHref(); got != "/short-drama/7" {
		t.Errorf("MoreHref default id: got %q", got)
	}
	if got := (Item{}).MoreHref(); got != "/short-drama/1" {
		t.Errorf("MoreHref default id=1: got %q", got)
	}
}

// TestPageHelpers locks the page-level defaulting helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{SiteName: "看剧站"}).TitleOr(); got != "短剧 - 看剧站" {
		t.Errorf("TitleOr = %q", got)
	}
	if got := (Page{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q", got)
	}
	if got := (Page{}).TitleOr(); got != "短剧" {
		t.Errorf("TitleOr bare = %q", got)
	}
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr override = %q", got)
	}
	if got := (Page{}).HasItems(); got != false {
		t.Errorf("HasItems empty = %v", got)
	}
	if got := (Page{Items: []Item{{}}}).HasItems(); got != true {
		t.Errorf("HasItems non-empty = %v", got)
	}
	if got := (Page{Items: []Item{{}, {}}}).ItemCount(); got != 2 {
		t.Errorf("ItemCount = %d, want 2", got)
	}
	if got := (Page{}).DoubleAdWidthOr(); got != "160px" {
		t.Errorf("DoubleAdWidthOr default = %q", got)
	}
	if got := (Page{DoubleAdWidth: "200px"}).DoubleAdWidthOr(); got != "200px" {
		t.Errorf("DoubleAdWidthOr override = %q", got)
	}
}

// TestPageNext locks the v11 `items|slice(1, 8)` semantics.
func TestPageNext(t *testing.T) {
	ten := make([]Item, 10)
	for i := range ten {
		ten[i] = Item{ID: int64(i)}
	}
	if got := (Page{Items: ten}).Next(); len(got) != 8 {
		t.Errorf("Next len = %d, want 8", len(got))
	} else if got[0].ID != 1 || got[7].ID != 8 {
		t.Errorf("Next range = %d..%d, want 1..8", got[0].ID, got[7].ID)
	}
	if got := (Page{Items: ten}).HasNext(); got != true {
		t.Errorf("HasNext = %v, want true", got)
	}
	if got := (Page{Items: []Item{{}}}).Next(); len(got) != 0 {
		t.Errorf("Next single-item = %d, want 0", len(got))
	}
	if got := (Page{Items: []Item{{}}}).HasNext(); got != false {
		t.Errorf("HasNext single-item = %v, want false", got)
	}
	if got := (Page{}).Next(); len(got) != 0 {
		t.Errorf("Next empty = %d, want 0", len(got))
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju short-drama page: exact field names and lossless round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:  "看剧站",
		Lang:      "zh-Hans",
		Canonical: "/short-drama",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/short-drama"},
		},
		Items: []Item{{
			ID: 1, VodID: 1, Title: "短剧一", PosterURL: "/p/1.jpg", Pic: "/p/1.jpg",
			Ep: "第1集", Heat: 100, CommentCount: 3, Href: "/short-drama/1",
		}},
		NextCursor:    "eyJwb29sIjowfQ",
		DoubleAdWidth: "160px",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"alternates"`, `"items"`, `"next_cursor"`,
		`"double_ad_width"`, `"id"`, `"vod_id"`, `"title"`, `"poster_url"`,
		`"pic"`, `"ep"`, `"heat"`, `"comment_count"`, `"href"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"VodIDOr"`, `"SlideHref"`, `"MoreHref"`, `"Poster"`, `"Src"`, `"DoubleAdWidthOr"`} {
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

// TestRenderAlternates asserts canonical/alternate links render with ampersand
// escaping.
func TestRenderAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "/short-drama?a=1&b=2",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/short-drama?a=1&b=2"},
		},
		Items: []Item{{ID: 1}},
	})

	if !strings.Contains(got, `<link rel="canonical" href="/short-drama?a=1&amp;b=2">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/short-drama?a=1&amp;b=2">`) {
		t.Errorf("alternate link missing or unescaped:\n%s", got)
	}
}

// TestRenderNextCursor asserts the feed cursor is emitted as a data attribute
// (HTML-escaped).
func TestRenderNextCursor(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		NextCursor: "abc&def",
		Items:      []Item{{ID: 1}},
	})

	if !strings.Contains(got, `data-feed-cursor="abc&amp;def"`) {
		t.Errorf("data-feed-cursor missing or unescaped:\n%s", got)
	}
}
