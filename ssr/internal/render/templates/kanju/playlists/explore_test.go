package playlists

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderExplore(t *testing.T, p ExplorePage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderExplore(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the kanju playlist explore page is a
// standalone HTML document whose toolbar, both sort panels and cards are
// served server-side, escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := renderExplore(t, ExplorePage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/playlists/explore",
		ItemsHot:  []PlaylistCard{{ID: "1", Title: "科幻片单", Sub: "热门", Num: 3}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>片单广场 - 看剧站</title>") {
		t.Errorf("document title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-plpage k-plpage--explore" data-k-pl-explore data-k-pl-sort-init="hot">`) {
		t.Errorf("explore page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/playlists/explore">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields are escaped and unsafe URL
// schemes are neutralized by html/template's contextual URL filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := renderExplore(t, ExplorePage{
		ItemsHot: []PlaylistCard{
			{ID: "1", Title: `危险 <b>片单</b> & "引号"`, Sub: "热门 & 精选", Num: 2, Pic: "https://cdn.test/a.jpg?x=1&y=2"},
			{ID: "2", Title: "第二片单", Num: 1, Pic: "javascript:alert(1)"},
		},
	})

	if strings.Contains(got, "<b>片单</b>") {
		t.Errorf("embedded title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "危险 &lt;b&gt;片单&lt;/b&gt; &amp; &#34;引号&#34;") {
		t.Errorf("escaped title text missing:\n%s", got)
	}
	if !strings.Contains(got, "热门 &amp; 精选 · 2 部影片") {
		t.Errorf("escaped sub meta missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://cdn.test/a.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in cover src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderSortPanels asserts the active sort (pl_sort) drives the toolbar
// aria-selected/is-active state, the data-k-pl-sort-init attribute and which
// panel is hidden.
func TestRenderSortPanels(t *testing.T) {
	// Default (empty sort) normalizes to "hot".
	hot := renderExplore(t, ExplorePage{ItemsHot: []PlaylistCard{{ID: "1"}}})
	if !strings.Contains(hot, `data-k-pl-sort-init="hot"`) {
		t.Errorf("default sort-init should be hot:\n%s", hot)
	}
	if !strings.Contains(hot, `<button type="button" role="tab" class="is-active" data-k-pl-sort="hot" aria-selected="true">热门</button>`) {
		t.Errorf("hot tab must be active:\n%s", hot)
	}
	if !strings.Contains(hot, `<div id="k-pl-sort-hot" class="k-plsort-panel" data-k-pl-sort-panel="hot" role="tabpanel" aria-label="热门片单">`) {
		t.Errorf("hot panel must be visible (no hidden):\n%s", hot)
	}
	if !strings.Contains(hot, `<div id="k-pl-sort-new" class="k-plsort-panel" data-k-pl-sort-panel="new" role="tabpanel" aria-label="最新片单" hidden>`) {
		t.Errorf("new panel must be hidden for hot sort:\n%s", hot)
	}

	// Explicit "new" sort.
	neww := renderExplore(t, ExplorePage{Sort: "new", ItemsNew: []PlaylistCard{{ID: "2"}}})
	if !strings.Contains(neww, `data-k-pl-sort-init="new"`) {
		t.Errorf("sort-init should be new:\n%s", neww)
	}
	if !strings.Contains(neww, `<button type="button" role="tab" class="is-active" data-k-pl-sort="new" aria-selected="true">最新</button>`) {
		t.Errorf("new tab must be active:\n%s", neww)
	}
	if !strings.Contains(neww, `<div id="k-pl-sort-hot" class="k-plsort-panel" data-k-pl-sort-panel="hot" role="tabpanel" aria-label="热门片单" hidden>`) {
		t.Errorf("hot panel must be hidden for new sort:\n%s", neww)
	}
	if !strings.Contains(neww, `<div id="k-pl-sort-new" class="k-plsort-panel" data-k-pl-sort-panel="new" role="tabpanel" aria-label="最新片单">`) {
		t.Errorf("new panel must be visible (no hidden):\n%s", neww)
	}
}

// TestRenderEmptyStates asserts an itemless page renders both server-side
// empty placeholders and no grids, still without JavaScript.
func TestRenderEmptyStates(t *testing.T) {
	got := renderExplore(t, ExplorePage{})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无热门片单，请先采集影片并建好分类。</div>`) {
		t.Errorf("hot empty placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-rail-empty">暂无最新片单。</div>`) {
		t.Errorf("new empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-plgrid") {
		t.Errorf("empty page must not render a grid:\n%s", got)
	}
	if strings.Contains(got, "k-plcard") {
		t.Errorf("empty page must not render cards:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderCards asserts the card badge (num>0), meta line, placeholder
// poster fallback and the fixed /playlists/{id} link render faithfully.
func TestRenderCards(t *testing.T) {
	got := renderExplore(t, ExplorePage{
		ItemsHot: []PlaylistCard{
			{ID: "12", Title: "科幻片单", Sub: "热门", Num: 3, Pic: "/c/12.jpg"},
			{ID: "13", Title: "空片单", Num: 0},
		},
		ItemsNew: []PlaylistCard{
			{ID: "14", Title: "新片单", Sub: "最新", Num: 1},
		},
	})

	if !strings.Contains(got, `href="/playlists/12"`) {
		t.Errorf("card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/c/12.jpg" alt="科幻片单" loading="lazy" decoding="async">`) {
		t.Errorf("card cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-plcard__badge">3 部影片</span>`) {
		t.Errorf("item-count badge missing:\n%s", got)
	}
	if !strings.Contains(got, "热门 · 3 部影片") {
		t.Errorf("hot meta line missing:\n%s", got)
	}
	// num == 0: no badge, but the meta line still renders the count.
	if strings.Contains(got, `<span class="k-plcard__badge">0 部影片</span>`) {
		t.Errorf("zero-count card must not render a badge:\n%s", got)
	}
	if !strings.Contains(got, "空片单") && !strings.Contains(got, "热门 · 0 部影片") {
		t.Errorf("zero-count meta line missing:\n%s", got)
	}
	// Empty pic renders the placeholder poster.
	if !strings.Contains(got, `<img src="/theme/kanju/asset/images/placeholder/poster-1.svg" alt="空片单" loading="lazy" decoding="async">`) {
		t.Errorf("placeholder poster fallback missing:\n%s", got)
	}
	// The new panel uses the new sub fallback when sub is empty.
	if !strings.Contains(got, "最新 · 1 部影片") {
		t.Errorf("new meta line missing:\n%s", got)
	}
}

// TestRenderToolbar asserts the toolbar sort tabs, share-code button and
// search form render server-side with correct labels and targets.
func TestRenderToolbar(t *testing.T) {
	got := renderExplore(t, ExplorePage{})

	if !strings.Contains(got, `<div class="k-tabs__group" role="tablist" aria-label="片单排序">`) {
		t.Errorf("toolbar sort tablist missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-pltoolbar__code" data-k-open="share-code">输入分享码</button>`) {
		t.Errorf("share-code button missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-plsearch" action="/search" method="get" role="search">`) {
		t.Errorf("playlist search form missing:\n%s", got)
	}
	if !strings.Contains(got, `<input class="k-plsearch__input" type="search" name="wd" placeholder="搜索片单标题或简介" aria-label="搜索片单标题或简介">`) {
		t.Errorf("playlist search input missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="submit" class="k-plsearch__submit">搜索</button>`) {
		t.Errorf("playlist search submit missing:\n%s", got)
	}
	if !strings.Contains(got, `<circle cx="11" cy="11" r="7"/><path d="m20 20-3.6-3.6"/>`) {
		t.Errorf("search icon missing:\n%s", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must
// produce for the kanju playlist explore page: exact field names and lossless
// round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := ExplorePage{
		SiteName:   "看剧站",
		Lang:       "zh-Hans",
		Canonical:  "/playlists/explore",
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/playlists/explore"}},
		Sort:       "hot",
		ItemsHot:   []PlaylistCard{{ID: "1", Title: "科幻片单", Sub: "热门", Num: 3, Pic: "/c/1.jpg"}},
		ItemsNew:   []PlaylistCard{{ID: "2", Title: "新片单", Sub: "最新", Num: 1}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"pl_sort"`, `"items_hot"`, `"items_new"`, `"alternates"`,
		`"id"`, `"title"`, `"sub"`, `"num"`, `"pic"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"ItemsHot"`, `"ItemsNew"`, `"Sort"`, `"Num"`, `"Sub"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back ExplorePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPlaylistCardHelpers locks the card field resolution helpers.
func TestPlaylistCardHelpers(t *testing.T) {
	if got := (PlaylistCard{ID: "7"}).CardHref(); got != "/playlists/7" {
		t.Errorf("CardHref = %q, want /playlists/7", got)
	}
	if !(PlaylistCard{Num: 3}).HasBadge() {
		t.Errorf("HasBadge should be true for num>0")
	}
	if (PlaylistCard{Num: 0}).HasBadge() {
		t.Errorf("HasBadge should be false for num=0")
	}
	if got := (PlaylistCard{Num: 3}).BadgeText(); got != "3 部影片" {
		t.Errorf("BadgeText = %q, want 3 部影片", got)
	}
	if got := (PlaylistCard{Sub: "热门", Num: 2}).Meta("热门"); got != "热门 · 2 部影片" {
		t.Errorf("Meta = %q, want 热门 · 2 部影片", got)
	}
	if got := (PlaylistCard{Num: 2}).Meta("最新"); got != "最新 · 2 部影片" {
		t.Errorf("Meta fallback = %q, want 最新 · 2 部影片", got)
	}
}

// TestRenderDefaults asserts the page-level defaults (lang, title, sort) are
// applied when fields are empty.
func TestRenderDefaults(t *testing.T) {
	got := renderExplore(t, ExplorePage{SiteName: "看剧站"})

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>片单广场 - 看剧站</title>") {
		t.Errorf("default title with site suffix missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-pl-sort-init="hot"`) {
		t.Errorf("default sort missing:\n%s", got)
	}
}
