package labelrank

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
		ID:      1,
		URL:     "/play/1/1/1.html",
		Name:    "第一集",
		Poster:  "/pic/1.jpg",
		Score:   "8.5",
		Year:    "2025",
		Area:    "大陆",
		Remarks: "更新至10集",
		IsEnd:   false,
	}
}

// TestRenderRankNoJSFirstScreen locks the default theme rank page first screen:
// a standalone document whose title, keywords, description and canonical are
// server-rendered and escaped, with no <script>, and the v11 body id="rankpage".
func TestRenderRankNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		RankTitle: `热播 <榜> "测试" & 更多`,
		Canonical: "https://example.test/label/rank",
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<body id="rankpage">`) {
		t.Errorf("v11 body id=\"rankpage\" missing:\n%s", got)
	}

	const escapedTitle = "热播 &lt;榜&gt; &#34;测试&#34; &amp; 更多 - 默认站"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="电影排行榜,电视剧排行榜,综艺排行榜,动漫排行榜,热播影视排行榜"`) {
		t.Errorf("default keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="本站提供最新最全热播影视排行榜数据"`) {
		t.Errorf("default description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/label/rank"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if strings.Contains(got, "<榜>") {
		t.Errorf("raw rank title markup was not escaped:\n%s", got)
	}
}

// TestRenderRankAlternates locks the hreflang alternate links (v11
// page.alternates).
func TestRenderRankAlternates(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/label/rank"},
			{Lang: "en", Href: "/en/label/rank"},
		},
	})

	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/label/rank">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/label/rank">`) {
		t.Errorf("non-default-language alternate missing:\n%s", got)
	}
}

// TestRenderRankItemListEscaped locks the server-rendered item list: numbered
// rows with poster, cover data attributes, serial badge, score, year/area/type
// meta and status, all escaped and with real links, no JavaScript.
func TestRenderRankItemListEscaped(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Week: []RankRow{
			{
				Type: TypeInfo{ID: 7, Name: "电影", En: "dianying"},
				Items: []RankItem{
					sampleItem(),
					{ID: 2, Name: `第二集 <b>危险</b> & 续`, Score: "", Year: "", Area: "美国", IsEnd: true},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// Section heading: factory title + type name → "电影排行榜".
	if !strings.Contains(got, `<h3 class="title">电影排行榜</h3>`) {
		t.Errorf("section heading missing:\n%s", got)
	}
	// Rank numbers are 1-based (v11 loop.index).
	if !strings.Contains(got, `<span class="part_nums part_num1">1</span>`) ||
		!strings.Contains(got, `<span class="part_nums part_num2">2</span>`) {
		t.Errorf("1-based rank numbers missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="text_muted pull_right">8.5分</span>`) {
		t.Errorf("score text missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="vodlist_sub">2025&nbsp;/&nbsp;大陆&nbsp;/&nbsp;电影</p>`) {
		t.Errorf("year/area/type meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `更新至10集`) {
		t.Errorf("remarks status missing:\n%s", got)
	}
	// v11 cover-fit data attributes and the serial badge must be preserved.
	if !strings.Contains(got, `data-cover-auto="fit"`) {
		t.Errorf("cover-fit data attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/pic/1.jpg" data-cover alt="" loading="lazy" decoding="async">`) {
		t.Errorf("server-rendered poster with data-cover missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mac_badge_serial mac_badge_ongoing"><span>连载中</span></span>`) {
		t.Errorf("ongoing serial badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mac_badge_serial mac_badge_end"><span>已完结</span></span>`) {
		t.Errorf("ended serial badge missing:\n%s", got)
	}
	// Empty score must not render "分"; empty year must render "暂无"; IsEnd
	// with no remarks must fall back to "已完结".
	if !strings.Contains(got, `<p class="vodlist_sub">暂无&nbsp;/&nbsp;美国&nbsp;/&nbsp;电影</p>`) {
		t.Errorf("empty year must fall back to 暂无:\n%s", got)
	}
	if !strings.Contains(got, `<span class="vodlist_sub">已完结</span>`) {
		t.Errorf("IsEnd status fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html"`) {
		t.Errorf("item link missing:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第二集 &lt;b&gt;危险&lt;/b&gt; &amp; 续") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
}

// TestRenderRankXSSEscaping is the negative case: hostile input in the rank
// title, section type name and item fields must be escaped, never emitted as
// live markup or a script.
func TestRenderRankXSSEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  `站<script>alert(1)</script>`,
		RankTitle: `排行<img src=x onerror=alert(1)>`,
		All: []RankRow{
			{
				Type: TypeInfo{ID: 3, Name: `综艺"><script>alert(2)</script>`},
				Items: []RankItem{
					{ID: 9, Name: `剧名<img src=x onerror=alert(3)>`, Area: `美国"><script>`, Remarks: `<b>备注</b>`},
				},
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("hostile input produced a live <img> tag:\n%s", got)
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

// TestRenderRankEmptyState is the negative case: a rank page with no rows (and
// a row with no items) must render the server-side empty placeholder and no
// item rows, without JavaScript.
func TestRenderRankEmptyState(t *testing.T) {
	for _, tc := range []struct {
		name string
		page Page
	}{
		{"no-rows", Page{SiteName: "默认站"}},
		{"empty-items", Page{SiteName: "默认站", Week: []RankRow{{Type: TypeInfo{ID: 1, Name: "电影"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := render(t, tc.page)
			if !strings.Contains(got, `<p class="nodata-txt">暂无内容~~</p>`) {
				t.Errorf("empty placeholder missing:\n%s", got)
			}
			if strings.Contains(got, "ranklist_item") {
				t.Errorf("no items must render no item rows:\n%s", got)
			}
			if strings.Contains(strings.ToLower(got), "<script") {
				t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
			}
		})
	}
}

// TestRenderRankErrorState locks the server-rendered error state: when Error is
// set the page renders a friendly notice (role=alert) instead of the tab lists,
// escapes the message and stays JavaScript-free.
func TestRenderRankErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Error:    `排行榜数据加载失败 <retry> & 请稍后再试`,
	})

	if !strings.Contains(got, `class="mac-rank__error" role="alert"`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, `排行榜数据加载失败 &lt;retry&gt; &amp; 请稍后再试`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
	if strings.Contains(got, "ranklist_item") || strings.Contains(got, "title_nav") {
		t.Errorf("error state must not render the tab/rank lists:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderRankTabs locks the v11 radio+label tab structure: three radios
// (tab1/tab2/tab3, name="tab-control"), three labels (周榜/月榜/总榜) with their
// data-lang keys and three sections, with the first radio checked, so tab
// switching works without JavaScript.
func TestRenderRankTabs(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<input type="radio" id="tab1" name="tab-control" checked>`) {
		t.Errorf("first (checked) radio missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="radio" id="tab2" name="tab-control">`) {
		t.Errorf("month radio missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="radio" id="tab3" name="tab-control">`) {
		t.Errorf("all radio missing:\n%s", got)
	}
	if !strings.Contains(got, `<label for="tab1" role="button"><span data-lang="string_zhoub">周榜</span></label>`) ||
		!strings.Contains(got, `<label for="tab2" role="button"><span data-lang="string_yueb">月榜</span></label>`) ||
		!strings.Contains(got, `<label for="tab3" role="button"><span data-lang="string_zongb">总榜</span></label>`) {
		t.Errorf("tab labels (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="string_zhoub">周榜</h2>`) ||
		!strings.Contains(got, `<h2 data-lang="string_yueb">月榜</h2>`) ||
		!strings.Contains(got, `<h2 data-lang="string_zongb">总榜</h2>`) {
		t.Errorf("section headings (with data-lang) missing:\n%s", got)
	}
	if strings.Count(got, "<section>") != 3 {
		t.Errorf("three rank sections missing:\n%s", got)
	}
	// The v11 js-label-rank-{key}-root hooks must be preserved per tab.
	if !strings.Contains(got, `id="js-label-rank-week-root" data-tab-key="week"`) ||
		!strings.Contains(got, `id="js-label-rank-month-root" data-tab-key="month"`) ||
		!strings.Contains(got, `id="js-label-rank-all-root" data-tab-key="all"`) {
		t.Errorf("js-label-rank-{key}-root data hooks missing:\n%s", got)
	}
}

// TestRenderRankLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderRankLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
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
// once the embed glob includes templates/default/html-label-rank-twig/*.
func TestRenderRankTemplateName(t *testing.T) {
	if rankTmpl.Name() != "rank.html" {
		t.Errorf("template base name = %q, want %q", rankTmpl.Name(), "rank.html")
	}
	if rankTmpl.Lookup("rank.html") == nil {
		t.Errorf("Lookup(%q) is nil", "rank.html")
	}
}

// TestRankItemHref locks the link fallback: explicit URL wins, then the default
// play URL /play/{id}/1/1.html, then "#".
func TestRankItemHref(t *testing.T) {
	cases := []struct {
		name string
		in   RankItem
		want string
	}{
		{"explicit", RankItem{ID: 1, URL: "/vod/1.html"}, "/vod/1.html"},
		{"id-fallback", RankItem{ID: 1}, "/play/1/1/1.html"},
		{"none", RankItem{}, "#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Href(); got != tc.want {
				t.Errorf("Href() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRankItemStatusScore locks the score suffix and remarks/is_end status
// fallback, and the v11 "0" score falsy behaviour (v11 label_rank_item.twig).
func TestRankItemStatusScore(t *testing.T) {
	if got := (RankItem{Score: "8.5"}).ScoreText(); got != "8.5分" {
		t.Errorf("ScoreText() = %q, want 8.5分", got)
	}
	if got := (RankItem{}).ScoreText(); got != "" {
		t.Errorf("empty ScoreText() = %q, want empty", got)
	}
	if got := (RankItem{Score: "0"}).ScoreText(); got != "" {
		t.Errorf("zero ScoreText() = %q, want empty", got)
	}
	if got := (RankItem{Remarks: "更新至10集", IsEnd: true}).StatusText(); got != "更新至10集" {
		t.Errorf("StatusText(remarks) = %q, want 更新至10集", got)
	}
	if got := (RankItem{IsEnd: true}).StatusText(); got != "已完结" {
		t.Errorf("StatusText(end) = %q, want 已完结", got)
	}
	if got := (RankItem{}).StatusText(); got != "连载中" {
		t.Errorf("StatusText(default) = %q, want 连载中", got)
	}
}

// TestRankItemMetaFallback locks the v11 year/area meta fallback: an empty or
// zero year renders 暂无 (v11 `year|default(0)`), an empty area renders 暂无
// (v11 `area|default("")`).
func TestRankItemMetaFallback(t *testing.T) {
	if got := (RankItem{Year: "2025"}).YearText(); got != "2025" {
		t.Errorf("YearText(2025) = %q, want 2025", got)
	}
	if got := (RankItem{}).YearText(); got != "暂无" {
		t.Errorf("YearText(empty) = %q, want 暂无", got)
	}
	if got := (RankItem{Year: "0"}).YearText(); got != "暂无" {
		t.Errorf("YearText(0) = %q, want 暂无", got)
	}
	if got := (RankItem{Area: "大陆"}).AreaText(); got != "大陆" {
		t.Errorf("AreaText(大陆) = %q, want 大陆", got)
	}
	if got := (RankItem{}).AreaText(); got != "暂无" {
		t.Errorf("AreaText(empty) = %q, want 暂无", got)
	}
}

// TestSectionHeading locks the v11 heading branch: the factory "排行榜" title
// appends the factory suffix, a custom rank_title appends itself, and an empty
// rank_title behaves like the factory title.
func TestSectionHeading(t *testing.T) {
	cases := []struct {
		name      string
		rankTitle string
		typeName  string
		want      string
	}{
		{"factory", "排行榜", "电影", "电影排行榜"},
		{"empty-factory", "", "电影", "电影排行榜"},
		{"custom", "热播榜", "电影", "电影热播榜"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Page{RankTitle: tc.rankTitle}).SectionHeading(tc.typeName); got != tc.want {
				t.Errorf("SectionHeading(%q, %q) = %q, want %q", tc.rankTitle, tc.typeName, got, tc.want)
			}
		})
	}
}

// TestRankDocumentTitleFallback locks the document title derivation: the
// explicit Title wins, otherwise "{RankHeading} - {SiteName}".
func TestRankDocumentTitleFallback(t *testing.T) {
	if got := (Page{SiteName: "默认站", RankTitle: "排行榜"}).DocumentTitle(); got != "排行榜 - 默认站" {
		t.Errorf("DocumentTitle() = %q, want 排行榜 - 默认站", got)
	}
	if got := (Page{SiteName: "默认站", Title: "自定义标题"}).DocumentTitle(); got != "自定义标题" {
		t.Errorf("DocumentTitle(explicit) = %q, want 自定义标题", got)
	}
	if got := (Page{}).DocumentTitle(); got != "排行榜 - " {
		t.Errorf("DocumentTitle(empty) = %q, want 排行榜 - ", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the rank page must populate, and that it round
// trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "排行榜 - 默认站",
		Description: "本站提供最新最全热播影视排行榜数据",
		Keywords:    "电影排行榜",
		Canonical:   "https://example.test/label/rank",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/label/rank"}},
		RankTitle:   "排行榜",
		Week: []RankRow{{
			Type:  TypeInfo{ID: 7, Name: "电影", En: "dianying"},
			Items: []RankItem{{ID: 1, Name: "第一集", Score: "8.5", Year: "2025", Area: "大陆", Remarks: "更新至10集", IsEnd: false}},
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
