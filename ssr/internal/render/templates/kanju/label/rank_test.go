package label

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

func sampleItem() RankItem {
	return RankItem{
		ID:       1,
		URL:      "/play/1/1/1.html",
		Name:     "第一集",
		Poster:   "/pic/1.jpg",
		Remarks:  "更新至10集",
		Year:     "2025",
		Area:     "大陆",
		HitsWeek: 12345,
		Hits:     9000,
	}
}

// TestRenderRankNoJSFirstScreen locks the kanju rank first screen: a standalone
// document whose title, header bar, h1 and subtitle are server-rendered and
// escaped, with no <script>.
func TestRenderRankNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Title:     `热播 <榜> "测试" & 更多`,
		Canonical: "https://example.test/label/rank",
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "热播 &lt;榜&gt; &#34;测试&#34; &amp; 更多"
	if !strings.Contains(got, "<title>"+escapedTitle+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-trend__title">`+escapedTitle+`</h1>`) {
		t.Errorf("escaped title missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escapedTitle+`</span>`) {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-trend__sub">按热度和片库信号整理的冷启动片单。</p>`) {
		t.Errorf("default subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/label/rank"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if strings.Contains(got, "<榜>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	// No fixed keywords/description defaults: kanju derives them from site
	// config, so an empty page must not emit those meta tags.
	if strings.Contains(got, `name="description"`) || strings.Contains(got, `name="keywords"`) {
		t.Errorf("config-driven meta must not render when empty:\n%s", got)
	}
}

// TestRenderRankMetadata locks the optional SEO metadata: description and
// keywords render only when supplied (v11 seo_meta.twig), canonical and
// alternates render escaped.
func TestRenderRankMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
		Title:       "大家都在看",
		Description: "合成描述 & 更多",
		Keywords:    "排行榜,热播",
		Robots:      "index,follow",
		Canonical:   "https://example.test/label/rank",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/label/rank"},
			{Lang: "en", Href: "/en/label/rank"},
		},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述 &amp; 更多">`) {
		t.Errorf("description meta missing or unescaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="排行榜,热播">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/label/rank">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/label/rank">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderRankTabs locks the three tab buttons (周榜/月榜/总榜), the first
// tab active/selected, and the three panels with the first visible and the
// others carrying the native hidden attribute (no-JS first screen).
func TestRenderRankTabs(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	for _, label := range []string{"周榜", "月榜", "总榜"} {
		if !strings.Contains(got, ">"+label+"<") {
			t.Errorf("tab label %q missing:\n%s", label, got)
		}
	}
	if !strings.Contains(got, `data-k-trend-tab="week"`) ||
		!strings.Contains(got, `data-k-trend-tab="month"`) ||
		!strings.Contains(got, `data-k-trend-tab="all"`) {
		t.Errorf("tab data hooks missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-trend__tab is-active" role="tab" data-k-trend-tab="week" aria-selected="true"`) {
		t.Errorf("first tab must be active and selected:\n%s", got)
	}
	if !strings.Contains(got, `data-k-trend-tab="month" aria-selected="false"`) {
		t.Errorf("month tab must not be selected:\n%s", got)
	}
	// First panel visible, month/all hidden.
	if !strings.Contains(got, `<div class="k-trend__panel" data-k-trend-panel="week" role="tabpanel">`) {
		t.Errorf("week panel must not be hidden:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-trend__panel" data-k-trend-panel="month" role="tabpanel" hidden>`) {
		t.Errorf("month panel must be hidden:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-trend__panel" data-k-trend-panel="all" role="tabpanel" hidden>`) {
		t.Errorf("all panel must be hidden:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("tab switching must not depend on an inline script:\n%s", got)
	}
}

// TestRenderRankCardGrid locks the server-rendered trend cards: poster, badge,
// heat (热度 X), name, meta line (year · type) and area tag, all escaped and
// with real links, no JavaScript.
func TestRenderRankCardGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Week: []RankRow{
			{
				Type: TypeInfo{ID: 7, Name: "电影", En: "dianying"},
				Items: []RankItem{
					sampleItem(),
					{ID: 2, Name: `第二集 <b>危险</b> & 续`, Year: "", Area: "美国", HitsWeek: 123},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// Card link: explicit URL wins.
	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("explicit card link missing:\n%s", got)
	}
	// Second card has no URL → url_play(id,1,1) fallback.
	if !strings.Contains(got, `href="/play/2/1/1.html"`) {
		t.Errorf("card url_play fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" alt="第一集" loading="lazy" decoding="async">`) {
		t.Errorf("server-rendered poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-trend__badge">更新至10集</span>`) {
		t.Errorf("badge missing:\n%s", got)
	}
	// 12345 → 1.2万 heat; 123 → 123 heat.
	if !strings.Contains(got, `<span class="k-trend__heat">热度 1.2万</span>`) {
		t.Errorf("万-formatted heat missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-trend__heat">热度 123</span>`) {
		t.Errorf("integer heat missing:\n%s", got)
	}
	// Meta line: 2025 · 电影 (year + injected type label), area tag 大陆.
	if !strings.Contains(got, `<em class="k-trend__meta">2025 · 电影</em>`) {
		t.Errorf("year · type meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-trend__tag">大陆</span>`) {
		t.Errorf("area tag missing:\n%s", got)
	}
	// Second card: no year → meta is the injected type label 电影, and the area
	// 美国 differs from the type so the tag renders.
	if !strings.Contains(got, `<em class="k-trend__meta">电影</em>`) {
		t.Errorf("type-only meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-trend__tag">美国</span>`) {
		t.Errorf("area tag missing when area differs from type:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &lt;b&gt;危险&lt;/b&gt; &amp; 续") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
}

// TestRenderRankXSSEscaping is the negative case: hostile input in the title,
// section type name and item fields must be escaped, never emitted as live
// markup or a script.
func TestRenderRankXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: `站<script>alert(1)</script>`,
		Title:    `排行<img src=x onerror=alert(1)>`,
		All: []RankRow{
			{
				Type: TypeInfo{ID: 3, Name: `综艺"><script>alert(2)</script>`},
				Items: []RankItem{
					{ID: 9, Name: `剧名<img src=x onerror=alert(3)>`, Area: `美国"><script>`, Remarks: `<b>备注</b>`, Hits: 1},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile input produced a live <img> tag:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("hostile img markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>备注</b>") {
		t.Errorf("hostile remarks markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(2)&lt;/script&gt;") {
		t.Errorf("type name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "onerror=alert(3)") {
		t.Errorf("item name must keep (escaped) markup as text, not drop it:\n%s", got)
	}
}

// TestRenderRankAreaFallbackTag locks the v11 meta/tag derivation when a rank
// section has an empty type name: the meta line falls back to the item area
// and the area tag is then suppressed (v11 `_type = type_label|area` and
// `_tag = area`, shown only when it differs from `_type`).
func TestRenderRankAreaFallbackTag(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		All: []RankRow{
			{Type: TypeInfo{ID: 0, Name: ""}, Items: []RankItem{{ID: 3, Name: "第三部", Area: "美国", Hits: 5}}},
		},
	})

	if !strings.Contains(got, `<em class="k-trend__meta">美国</em>`) {
		t.Errorf("area-fallback meta line missing:\n%s", got)
	}
	if strings.Contains(got, `<span class="k-trend__tag">美国</span>`) {
		t.Errorf("area tag must be suppressed when area equals the meta type:\n%s", got)
	}
}

// TestRenderRankEmptyState is the negative case: a rank page with no rows (and
// a row with no items) must render the server-side empty placeholder and no
// cards, without JavaScript.
func TestRenderRankEmptyState(t *testing.T) {
	for _, tc := range []struct {
		name string
		page Page
	}{
		{"no-rows", Page{SiteName: "看剧站"}},
		{"empty-items", Page{SiteName: "看剧站", Week: []RankRow{{Type: TypeInfo{ID: 1, Name: "电影"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := render(t, tc.page)
			if !strings.Contains(got, `<div class="k-rail-empty">暂无排行内容</div>`) {
				t.Errorf("empty placeholder missing:\n%s", got)
			}
			if strings.Contains(got, "k-trend__card") {
				t.Errorf("no items must render no cards:\n%s", got)
			}
			if strings.Contains(strings.ToLower(got), "<script") {
				t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
			}
		})
	}
}

// TestRenderRankErrorState locks the server-rendered error state: when Error is
// set the page renders a friendly alert instead of the tab lists, escapes the
// message and stays JavaScript-free.
func TestRenderRankErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Error:    `排行榜数据加载失败 <retry> & 请稍后再试`,
	})

	if !strings.Contains(got, `class="k-errbox" role="alert"`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `排行榜数据加载失败 &lt;retry&gt; &amp; 请稍后再试`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "k-trend__tabs") || strings.Contains(got, "k-trend__card") {
		t.Errorf("error state must not render the tab/rank lists:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRankLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderRankLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/label/rank?a=1&b=2",
		Week: []RankRow{{
			Type: TypeInfo{ID: 1, Name: "电影"},
			Items: []RankItem{
				{ID: 1, Name: "带参数", URL: "/p/1?x=1&y=2"},
				{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
			},
		}},
	})

	if !strings.Contains(got, `href="https://example.test/label/rank?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/p/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderRankTemplateName locks the lookup name: ParseFS names the template
// by its base name ("rank.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/kanju/label/*.
func TestRenderRankTemplateName(t *testing.T) {
	if rankTmpl.Name() != "rank.html" {
		t.Errorf("template base name = %q, want %q", rankTmpl.Name(), "rank.html")
	}
	if rankTmpl.Lookup("rank.html") == nil {
		t.Errorf("Lookup(%q) is nil", "rank.html")
	}
}

// TestTrendCardHref locks the card-link fallback: explicit URL wins, then the
// default play URL /play/{id}/1/1.html, then the search URL, then /vod.
func TestTrendCardHref(t *testing.T) {
	cases := []struct {
		name string
		in   TrendCard
		want string
	}{
		{"explicit", TrendCard{ID: 1, URL: "/vod/1.html"}, "/vod/1.html"},
		{"id-fallback", TrendCard{ID: 1}, "/play/1/1/1.html"},
		{"name-fallback", TrendCard{Name: "你好 世界"}, "/search?wd=%E4%BD%A0%E5%A5%BD+%E4%B8%96%E7%95%8C"},
		{"none", TrendCard{}, "/vod"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Href(); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFormatHeat locks the v11 heat derivation: >= 10000 → "%.1f万", > 0 →
// integer, 0 → empty.
func TestFormatHeat(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{10000, "1.0万"},
		{12345, "1.2万"},
		{19999, "2.0万"},
		{123, "123"},
		{1, "1"},
		{0, ""},
		{-1, ""},
	}
	for _, tc := range cases {
		if got := formatHeat(tc.in); got != tc.want {
			t.Errorf("formatHeat(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestTrendCardMeta locks the meta line and area-tag resolution.
func TestTrendCardMeta(t *testing.T) {
	cases := []struct {
		name   string
		c      TrendCard
		meta   string
		hasTag bool
	}{
		{"year-and-type", TrendCard{Year: "2025", TypeName: "电影", Area: "大陆"}, "2025 · 电影", true},
		{"year-only", TrendCard{Year: "2025"}, "2025", false},
		{"type-only", TrendCard{TypeName: "电影", Area: "大陆"}, "电影", true},
		{"area-fallback", TrendCard{Area: "美国"}, "美国", false},
		{"zero-year", TrendCard{Year: "0", TypeName: "电影"}, "电影", false},
		{"empty", TrendCard{}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Meta(); got != tc.meta {
				t.Errorf("Meta() = %q, want %q", got, tc.meta)
			}
			if got := tc.c.HasTag(); got != tc.hasTag {
				t.Errorf("HasTag() = %v, want %v", got, tc.hasTag)
			}
		})
	}
}

// TestTabCardsDedupAndCap locks the v11 flattening: dedup by id (id 0 items
// always pass), type label injected from the row type name, and cap at 24.
func TestTabCardsDedupAndCap(t *testing.T) {
	row := RankRow{Type: TypeInfo{ID: 7, Name: "电影"}}
	for i := 0; i < 30; i++ {
		row.Items = append(row.Items, RankItem{ID: int64(i%2 + 1), Name: "剧"})
	}
	// Two distinct ids (1 and 2) deduped from 30 items.
	tab := Tab{Key: "week", Label: "周榜", Rows: []RankRow{row}}
	cards := tab.Cards()
	if len(cards) != 2 {
		t.Fatalf("deduped cards = %d, want 2", len(cards))
	}
	if cards[0].ID != 1 || cards[1].ID != 2 {
		t.Errorf("dedup order wrong: %+v", cards)
	}
	if cards[0].TypeName != "电影" {
		t.Errorf("type label not injected: %+v", cards[0])
	}

	// 30 distinct ids → capped at 24.
	distinct := RankRow{Type: TypeInfo{ID: 7, Name: "电影"}}
	for i := 1; i <= 30; i++ {
		distinct.Items = append(distinct.Items, RankItem{ID: int64(i), Name: "剧"})
	}
	capped := (Tab{Key: "all", Rows: []RankRow{distinct}}).Cards()
	if len(capped) != MaxCards {
		t.Errorf("capped cards = %d, want %d", len(capped), MaxCards)
	}
}

// TestPageHelpers locks the page-level helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{}).TitleOr(); got != DefaultTitle {
		t.Errorf("TitleOr default = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q, want 自定义", got)
	}
	if got := (Page{}).SubOr(); got != DefaultSub {
		t.Errorf("SubOr default = %q, want %q", got, DefaultSub)
	}
	if got := (Page{SiteName: "站"}).DocumentTitle(); got != DefaultTitle+" - 站" {
		t.Errorf("DocumentTitle = %q, want %q", got, DefaultTitle+" - 站")
	}
	if got := (Page{}).DocumentTitle(); got != DefaultTitle {
		t.Errorf("DocumentTitle bare = %q, want %q", got, DefaultTitle)
	}
	if got := (Page{}).LangAttr(); got != DefaultLang {
		t.Errorf("LangAttr default = %q, want %q", got, DefaultLang)
	}
	if got := (Page{Error: "x"}).HasError(); !got {
		t.Errorf("HasError should be true when Error set")
	}
	if got := (Page{}).HasError(); got {
		t.Errorf("HasError should be false when Error empty")
	}

	tabs := (Page{}).Tabs()
	if len(tabs) != 3 || tabs[0].Key != "week" || tabs[1].Key != "month" || tabs[2].Key != "all" {
		t.Errorf("Tabs order wrong: %+v", tabs)
	}
	if tabs[0].Label != "周榜" || tabs[1].Label != "月榜" || tabs[2].Label != "总榜" {
		t.Errorf("tab labels wrong: %+v", tabs)
	}
}

// TestTabHeatOf locks the per-tab heat selection with the hits fallback.
func TestTabHeatOf(t *testing.T) {
	it := RankItem{HitsWeek: 111, HitsMonth: 222, Hits: 333}
	if got := (Tab{Key: "week"}).heatOf(it); got != 111 {
		t.Errorf("week heat = %d, want 111", got)
	}
	if got := (Tab{Key: "month"}).heatOf(it); got != 222 {
		t.Errorf("month heat = %d, want 222", got)
	}
	if got := (Tab{Key: "all"}).heatOf(it); got != 333 {
		t.Errorf("all heat = %d, want 333", got)
	}
	// Zero/absent tab value falls back to hits.
	fallback := RankItem{Hits: 333}
	if got := (Tab{Key: "week"}).heatOf(fallback); got != 333 {
		t.Errorf("week fallback heat = %d, want 333", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the rank page must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Title:       "大家都在看",
		Sub:         "按热度和片库信号整理的冷启动片单。",
		Description: "站点描述",
		Keywords:    "排行榜,热播",
		Canonical:   "https://example.test/label/rank",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/label/rank"}},
		Week: []RankRow{{
			Type:  TypeInfo{ID: 7, Name: "电影", En: "dianying"},
			Items: []RankItem{{ID: 1, Name: "第一集", Poster: "/p/1.jpg", Remarks: "热", Year: "2025", Area: "大陆", HitsWeek: 100, HitsMonth: 200, Hits: 300}},
		}},
		Month: []RankRow{{Type: TypeInfo{ID: 0, Name: "全站", En: ""}}},
		Error: "",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"sub"`, `"description"`, `"keywords"`, `"alternates"`,
		`"week"`, `"month"`, `"hits_week"`, `"hits_month"`, `"hits"`, `"type"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	// Go field names must not leak.
	for _, leak := range []string{`"SiteName"`, `"TitleOr"`, `"HitsWeek"`, `"RankRow"`, `"TrendCard"`} {
		if strings.Contains(string(b), leak) {
			t.Errorf("Go field name leaked into JSON: %s\n%s", leak, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageOmitEmpty locks the omitempty wire behavior for optional fields.
func TestPageOmitEmpty(t *testing.T) {
	p := Page{
		Title: "大家都在看",
		Week:  []RankRow{{Type: TypeInfo{ID: 1, Name: "电影"}}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, absent := range []string{`"site_name"`, `"sub"`, `"description"`, `"keywords"`, `"canonical"`, `"error"`} {
		if strings.Contains(s, absent) {
			t.Errorf("omitempty optional field %s not honored:\n%s", absent, s)
		}
	}
	if !strings.Contains(s, `"week":[{"type":{"id":1,"name":"电影"}}]`) {
		t.Errorf("minimal week shape wrong:\n%s", s)
	}
}
