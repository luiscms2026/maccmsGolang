package short_drama_show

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

// TestRenderShowNoJSFirstScreen asserts the kanju short-drama show page first
// screen is a standalone HTML document whose title, back link, shell
// attributes, slides, stylesheets and tool rail are served server-side,
// without any <script> dependency.
func TestRenderShowNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		ShortID:    "42",
		ShortIndex: 1,
		Canonical:  "https://example.test/short-drama/42",
		Items: []Item{
			{ID: 41, Title: "第一集", Ep: "正片", Heat: 100, CommentCount: 3, Pic: "https://example.test/p/41.jpg"},
			{ID: 42, Title: "第二集", Ep: "第2集", Heat: 200, CommentCount: 5, Pic: "https://example.test/p/42.jpg"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, "<title>短剧 - 看剧站</title>") {
		t.Errorf("document title missing or wrong (v11 title block 短剧 - site):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/short-drama/42"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}

	// The two kanju stylesheets (v11 page_css block).
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/kanju/asset/css/short.css?v=1797500100">`) {
		t.Errorf("short.css stylesheet (with v11 version query) missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/kanju/asset/css/player.css?v=1796400016">`) {
		t.Errorf("player.css stylesheet (with v11 version query) missing:\n%s", got)
	}

	// Back link to /short-drama (aria-label 返回短剧).
	if !strings.Contains(got, `<a class="k-sd__back" href="/short-drama" aria-label="返回短剧">`) {
		t.Errorf("back link missing or wrong aria-label:\n%s", got)
	}

	// data-short-id / data-index / data-k-asset-base.
	if !strings.Contains(got, `data-short-id="42"`) {
		t.Errorf("data-short-id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-index="1"`) {
		t.Errorf("data-index missing (short_index):\n%s", got)
	}
	if !strings.Contains(got, `data-k-asset-base="/theme/kanju/asset/images/placeholder/"`) {
		t.Errorf("data-k-asset-base missing:\n%s", got)
	}

	// Tool rail labels.
	for _, label := range []string{"片单", "评论", "选集", "换源", "1.0X"} {
		if !strings.Contains(got, label) {
			t.Errorf("tool-rail label %q missing:\n%s", label, got)
		}
	}
}

// TestRenderShowEscapesContent asserts slide fields are escaped contextually
// and unsafe URL schemes are neutralized by html/template.
func TestRenderShowEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, Title: `危险 <b>标题</b> & "引号"`, Ep: `正片 & 高清`, Heat: 10, CommentCount: 2, Pic: "https://example.test/p/1.jpg?x=1&y=2"},
			{ID: 2, Title: "协议", Ep: "正片", Pic: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>标题</b>") {
		t.Errorf("embedded slide markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "危险 &lt;b&gt;标题&lt;/b&gt; &amp; &#34;引号&#34;") {
		t.Errorf("escaped slide title missing:\n%s", got)
	}
	if !strings.Contains(got, "正片 &amp; 高清") {
		t.Errorf("ampersand in ep not escaped:\n%s", got)
	}
	if !strings.Contains(got, `data-title="危险 &lt;b&gt;标题&lt;/b&gt; &amp; &#34;引号&#34;"`) {
		t.Errorf("data-title attribute not escaped:\n%s", got)
	}
	if !strings.Contains(got, `data-ep="正片 &amp; 高清"`) {
		t.Errorf("data-ep attribute not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/p/1.jpg?x=1&amp;y=2"`) {
		t.Errorf("poster src missing or ampersand unescaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// data-k-vod-title is an attribute ending in -title (not URL-filtered), but
	// must still be HTML-escaped.
	if !strings.Contains(got, `data-k-vod-title="危险 &lt;b&gt;标题&lt;/b&gt; &amp; &#34;引号&#34;"`) {
		t.Errorf("data-k-vod-title not escaped:\n%s", got)
	}
}

// TestRenderShowEmptyState asserts an itemless page renders the server-side
// placeholder with the back link, without JavaScript.
func TestRenderShowEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-sd"><p class="k-rail-empty">暂无内容</p><a class="k-sd__back" href="/short-drama">返回</a></div>`) {
		t.Errorf("empty-state placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-short__pager") {
		t.Errorf("empty page must not render the slide pager:\n%s", got)
	}
	if strings.Contains(got, "k-sd__tools") {
		t.Errorf("empty page must not render the tool rail:\n%s", got)
	}
	if strings.Contains(got, "k-sd__next") {
		t.Errorf("empty page must not render the up-next list:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderShowSlides locks the slide structure: one section per item with the
// v11 data attributes, the is-active marker on the active index, the poster
// <img>/<video> and the meta line.
func TestRenderShowSlides(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		ShortIndex: 1,
		Items: []Item{
			{ID: 41, Title: "第一集", Ep: "正片", Heat: 100, CommentCount: 3, Pic: "https://example.test/p/41.jpg"},
			{ID: 42, Title: "第二集", Ep: "第2集", Heat: 200, CommentCount: 5, Pic: "https://example.test/p/42.jpg"},
		},
	})

	if n := strings.Count(got, `data-k-short-slide`); n != 2 {
		t.Errorf("want 2 slides, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `data-vod-id="41"`) {
		t.Errorf("first slide data-vod-id missing:\n%s", got)
	}
	if !strings.Contains(got, `data-heat="100"`) {
		t.Errorf("first slide data-heat missing:\n%s", got)
	}
	if !strings.Contains(got, `data-comment-count="3"`) {
		t.Errorf("first slide data-comment-count missing:\n%s", got)
	}

	// Active marker: second slide (index 1) is-active.
	if !strings.Contains(got, `<section class="k-short__slide k-sd__slide is-active"`) {
		t.Errorf("active slide marker missing for short_index=1:\n%s", got)
	}
	if !strings.Contains(got, `<section class="k-short__slide k-sd__slide"`) {
		t.Errorf("non-active slide must not carry is-active:\n%s", got)
	}

	// Poster <img> and <video> render per slide.
	if n := strings.Count(got, "<video"); n != 2 {
		t.Errorf("want 2 <video> elements, got %d:\n%s", n, got)
	}
	if n := strings.Count(got, `<img class="k-sd__media k-short__media"`); n != 2 {
		t.Errorf("want 2 poster <img> elements, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, `<h1 class="k-sd__title">第一集</h1>`) {
		t.Errorf("slide title h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-sd__heat">热度 <span>100</span></span>`) {
		t.Errorf("slide heat missing:\n%s", got)
	}

	// kanju progress class (no k-short__progress suffix, unlike lulu).
	if !strings.Contains(got, `<div class="k-sd__progress" role="progressbar" aria-label="播放进度" aria-valuenow="0">`) {
		t.Errorf("kanju progress shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-sd__progress-fill"></span>`) {
		t.Errorf("kanju progress fill missing:\n%s", got)
	}
	if strings.Contains(got, "k-short__progress") {
		t.Errorf("kanju show must not carry the lulu k-short__progress class:\n%s", got)
	}
}

// TestRenderShowPosterPlaceholder asserts a slide with an empty pic renders the
// v11 placeholder poster on both the bg style, the <img> and the <video>
// poster (v11 `_pic != "" ? _pic : _ph`).
func TestRenderShowPosterPlaceholder(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, Title: "有图", Pic: "https://example.test/p/1.jpg"},
			{ID: 2, Title: "无图"},
		},
	})

	if !strings.Contains(got, `url('/theme/kanju/asset/images/placeholder/poster-1.svg')`) {
		t.Errorf("placeholder bg for posterless slide missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/kanju/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster src missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/p/1.jpg"`) {
		t.Errorf("real poster src missing:\n%s", got)
	}
	if !strings.Contains(got, `url('https://example.test/p/1.jpg')`) {
		t.Errorf("real poster bg missing:\n%s", got)
	}
}

// TestRenderShowCounter locks the "{idx+1} / {len}" switch counter.
func TestRenderShowCounter(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		ShortIndex: 0,
		Items: []Item{
			{ID: 1, Title: "一"},
			{ID: 2, Title: "二"},
			{ID: 3, Title: "三"},
		},
	})

	if !strings.Contains(got, `<span class="k-sd__count" data-k-short-count>1 / 3</span>`) {
		t.Errorf("counter mismatch (idx+1 / len):\n%s", got)
	}

	got2 := render(t, Page{
		SiteName:   "看剧站",
		ShortIndex: 2,
		Items: []Item{
			{ID: 1, Title: "一"},
			{ID: 2, Title: "二"},
			{ID: 3, Title: "三"},
		},
	})
	if !strings.Contains(got2, `data-k-short-count>3 / 3</span>`) {
		t.Errorf("counter mismatch at last slide:\n%s", got2)
	}
}

// TestRenderShowCommentBadge locks the tool-rail comment count and the v11
// `_cc <= 0` hidden badge.
func TestRenderShowCommentBadge(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		ShortIndex: 1,
		Items: []Item{
			{ID: 1, Title: "一", CommentCount: 2},
			{ID: 2, Title: "二", CommentCount: 9},
		},
	})

	// Active item is index 1 → comment count 9.
	if !strings.Contains(got, `aria-label="评论 · 9 条"`) {
		t.Errorf("comment aria-label count mismatch (active item):\n%s", got)
	}
	if !strings.Contains(got, `data-k-sd-comment-count="9"`) {
		t.Errorf("comment data count mismatch:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-sd__badge" data-k-sd-badge aria-hidden="true">9</span>`) {
		t.Errorf("comment badge with count missing:\n%s", got)
	}
	if strings.Contains(got, `data-k-sd-badge aria-hidden="true" hidden`) {
		t.Errorf("badge must not be hidden when count > 0:\n%s", got)
	}

	// Zero comments → hidden badge.
	zero := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, Title: "一", CommentCount: 0},
		},
	})
	if !strings.Contains(zero, `aria-label="评论 · 0 条"`) {
		t.Errorf("zero-comment aria-label missing:\n%s", zero)
	}
	if !strings.Contains(zero, `<span class="k-sd__badge" data-k-sd-badge aria-hidden="true" hidden>0</span>`) {
		t.Errorf("zero-comment badge must be hidden:\n%s", zero)
	}
}

// TestRenderShowNextList locks the kanju-specific up-next cover list
// (items|slice(idx + 1, 8)) and its goto = idx + loop.index (1-based within the
// next list), plus the hidden marker when empty.
func TestRenderShowNextList(t *testing.T) {
	items := make([]Item, 12)
	for i := range items {
		items[i] = Item{ID: int64(i), Title: fmt.Sprintf("集%d", i)}
	}
	// short_index=2 → next = items[3:3+8] = indexes 3..10 (8 items).
	got := render(t, Page{SiteName: "看剧站", ShortIndex: 2, Items: items})

	if strings.Count(got, "k-sd__next-item") != 8 {
		t.Errorf("expected 8 next items, got %d:\n%s", strings.Count(got, "k-sd__next-item"), got)
	}
	if !strings.Contains(got, `<h2 class="k-sd__next-h">接下来</h2>`) {
		t.Errorf("up-next heading missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="接下来"`) {
		t.Errorf("up-next aside aria-label missing:\n%s", got)
	}
	// goto = idx + loop.index (loop.index 1-based): 2+1=3 … 2+8=10.
	if !strings.Contains(got, `data-k-short-goto="3"`) || !strings.Contains(got, `data-k-short-goto="10"`) {
		t.Errorf("next goto must be idx+loop.index (3..10):\n%s", got)
	}
	if strings.Contains(got, `data-k-short-goto="2"`) {
		t.Errorf("next goto must not include the active index (idx+1 onwards):\n%s", got)
	}
	if strings.Contains(got, `data-k-short-goto="11"`) {
		t.Errorf("slice(idx+1,8) must cap at 8 items:\n%s", got)
	}
	// The active slide (index 2, 集2) must not appear in the next list.
	if strings.Contains(got, `<span>集2</span>`) {
		t.Errorf("active slide must not appear in the up-next list:\n%s", got)
	}
	// the aside must not carry `hidden` when there are next items.
	if strings.Contains(got, `data-k-sd-next aria-label="接下来" hidden`) {
		t.Errorf("up-next aside must not be hidden when next items exist:\n%s", got)
	}

	// Last slide → no next items → aside hidden.
	single := render(t, Page{SiteName: "看剧站", ShortIndex: 2, Items: []Item{{ID: 1}, {ID: 2}, {ID: 3}}})
	if !strings.Contains(single, `data-k-sd-next aria-label="接下来" hidden`) {
		t.Errorf("up-next aside must be hidden when the active slide is last:\n%s", single)
	}
}

// TestRenderShowPlaylistButton locks the kanju-specific playlist tool button
// carrying data-k-vod-id/data-k-vod-title from the active item.
func TestRenderShowPlaylistButton(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		ShortIndex: 1,
		Items: []Item{
			{ID: 41, Title: "第一集"},
			{ID: 42, Title: "第二集"},
		},
	})

	if !strings.Contains(got, `data-k-toggle="playlist" data-k-open="playlist-picker" data-k-vod-id="42" data-k-vod-title="第二集"`) {
		t.Errorf("playlist tool button vod-id/vod-title from active item missing:\n%s", got)
	}
}

// TestActiveItemFallback locks the v11 `items[idx]|default(items[0]|default({}))`
// resolution: in-range index wins; out-of-range falls back to the first item;
// empty items yields the zero Item.
func TestActiveItemFallback(t *testing.T) {
	items := []Item{
		{ID: 1, Title: "一", CommentCount: 2},
		{ID: 2, Title: "二", CommentCount: 9},
	}

	if got := (Page{Items: items, ShortIndex: 1}).ActiveItem(); got.ID != 2 || got.CommentCount != 9 {
		t.Errorf("in-range index must win, got %+v", got)
	}
	if got := (Page{Items: items, ShortIndex: 5}).ActiveItem(); got.ID != 1 {
		t.Errorf("out-of-range index must fall back to items[0], got %+v", got)
	}
	if got := (Page{Items: items, ShortIndex: -1}).ActiveItem(); got.ID != 1 {
		t.Errorf("negative index must fall back to items[0], got %+v", got)
	}
	if got := (Page{}).ActiveItem(); got.ID != 0 || got.CommentCount != 0 {
		t.Errorf("empty items must yield the zero Item, got %+v", got)
	}
}

// TestDocTitle locks the v11 show.twig title block "短剧 - {site}", which is
// always prefixed even when the site name is empty.
func TestDocTitle(t *testing.T) {
	if got := (Page{SiteName: "看剧站"}).DocTitle(); got != "短剧 - 看剧站" {
		t.Errorf("DocTitle() = %q, want %q", got, "短剧 - 看剧站")
	}
	if got := (Page{}).DocTitle(); got != "短剧 - " {
		t.Errorf("DocTitle() with no site = %q, want %q", got, "短剧 - ")
	}
}

// TestShortIDOr locks the v11 `short_id|default('1')` fallback.
func TestShortIDOr(t *testing.T) {
	if got := (Page{ShortID: "42"}).ShortIDOr(); got != "42" {
		t.Errorf("ShortIDOr() = %q, want 42", got)
	}
	if got := (Page{}).ShortIDOr(); got != "1" {
		t.Errorf("ShortIDOr() default = %q, want 1", got)
	}
}

// TestPoster locks the v11 `_pic != "" ? _pic : _ph` fallback.
func TestPoster(t *testing.T) {
	if got := (Item{Pic: "https://example.test/p/1.jpg"}).Poster(); got != "https://example.test/p/1.jpg" {
		t.Errorf("Poster() = %q, want the pic", got)
	}
	if got := (Item{}).Poster(); got != placeholderPoster {
		t.Errorf("Poster() empty = %q, want %q", got, placeholderPoster)
	}
}

// TestCounters locks the counter/helper methods.
func TestCounters(t *testing.T) {
	p := Page{ShortIndex: 3, Items: []Item{{}, {}, {}, {}}}
	if got := p.ItemCount(); got != 4 {
		t.Errorf("ItemCount() = %d, want 4", got)
	}
	if got := p.CountCurrent(); got != 4 {
		t.Errorf("CountCurrent() = %d, want 4", got)
	}
	if got := (Page{}).CountCurrent(); got != 1 {
		t.Errorf("CountCurrent() zero = %d, want 1", got)
	}
	if got := (Page{Items: []Item{{CommentCount: 5}}, ShortIndex: 0}).HasComments(); !got {
		t.Errorf("HasComments() = false, want true")
	}
	if got := (Page{Items: []Item{{CommentCount: 0}}, ShortIndex: 0}).HasComments(); got {
		t.Errorf("HasComments() = true for zero count, want false")
	}
}

// TestNext locks the kanju `items|slice(idx + 1, 8)` semantics.
func TestNext(t *testing.T) {
	items := make([]Item, 12)
	for i := range items {
		items[i] = Item{ID: int64(i)}
	}
	// short_index=2 → items[3..11), 8 items (id 3..10).
	if got := (Page{Items: items, ShortIndex: 2}).Next(); len(got) != 8 {
		t.Errorf("Next len = %d, want 8", len(got))
	} else if got[0].ID != 3 || got[7].ID != 10 {
		t.Errorf("Next range = %d..%d, want 3..10", got[0].ID, got[7].ID)
	}
	if got := (Page{Items: items, ShortIndex: 2}).HasNext(); got != true {
		t.Errorf("HasNext = %v, want true", got)
	}
	// last slide → empty next.
	if got := (Page{Items: items, ShortIndex: 11}).Next(); len(got) != 0 {
		t.Errorf("Next last-slide = %d, want 0", len(got))
	}
	if got := (Page{Items: items, ShortIndex: 11}).HasNext(); got != false {
		t.Errorf("HasNext last-slide = %v, want false", got)
	}
	if got := (Page{}).Next(); len(got) != 0 {
		t.Errorf("Next empty = %d, want 0", len(got))
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce for the kanju short-drama show page: exact field names, declaration
// order and the nested item/alternate shapes.
func TestShowPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:   "看剧站",
		Lang:       "zh-Hans",
		Canonical:  "https://example.test/short-drama/42",
		Alternates: []Alternate{{Lang: "en", Href: "https://example.test/en/short-drama/42"}},
		ShortID:    "42",
		ShortIndex: 1,
		Items: []Item{{
			ID:           42,
			Title:        "第二集",
			Ep:           "第2集",
			Heat:         200,
			CommentCount: 5,
			Pic:          "https://example.test/p/42.jpg",
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","lang":"zh-Hans","canonical":"https://example.test/short-drama/42","alternates":[{"lang":"en","href":"https://example.test/en/short-drama/42"}],"short_id":"42","short_index":1,"items":[{"id":42,"title":"第二集","ep":"第2集","heat":200,"comment_count":5,"pic":"https://example.test/p/42.jpg"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
