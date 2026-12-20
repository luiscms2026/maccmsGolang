package ai_search_index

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

// TestRenderNoJSFirstScreen asserts the kanju AI 搜索落地页 is a standalone
// HTML document whose header bar and states are served server-side, escaped,
// with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "<title>AI 搜索 - 看剧站</title>") {
		t.Errorf("derived <title> missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-page k-ais k-ais--chat" data-k-ais-page data-k-ais-scope="all" data-k-ais-mode="quick">`) {
		t.Errorf("kanju AI search page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">看剧站</span>`) {
		t.Errorf("header bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/kanju/asset/css/ai-chat.css?v=1797248900">`) {
		t.Errorf("stylesheet (with v11 version query) missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the no-keyword state renders the empty card
// (v11 `{% if not _has_wd %}`).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if !strings.Contains(got, `<section class="k-ais__card k-ais__empty">`) {
		t.Errorf("empty state card missing:\n%s", got)
	}
	if !strings.Contains(got, "输入想看的内容，AI 会整理可看结果") {
		t.Errorf("empty state copy missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search">搜索</a>`) {
		t.Errorf("empty state search link missing:\n%s", got)
	}
	// No result rows / thread / summary in the empty state.
	if strings.Contains(got, "k-ais__rows") || strings.Contains(got, "k-ais__sum") {
		t.Errorf("empty state must not render rows or summary:\n%s", got)
	}
	// The composer is always present.
	if !strings.Contains(got, `<div class="k-composer k-ais__composer" data-k-composer>`) {
		t.Errorf("composer missing:\n%s", got)
	}
}

// TestRenderNotFoundState asserts the keyword-but-no-results state renders the
// user bubble with a valueless data-k-msg-text attribute (v11
// `<div class="k-msg__bubble" data-k-msg-text>{{ _wd }}</div>`), the keyword as
// text content, and the urlencoded /search link.
func TestRenderNotFoundState(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站", WD: "科幻"})

	// data-k-msg-text must be a valueless attribute, NOT data-k-msg-text="…".
	if strings.Contains(got, `data-k-msg-text="`) {
		t.Errorf("data-k-msg-text must be valueless:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-msg__bubble" data-k-msg-text>科幻</div>`) {
		t.Errorf("user bubble with valueless data-k-msg-text and keyword content missing:\n%s", got)
	}
	if !strings.Contains(got, "未找到与「科幻」相关的影片，换个词试试。") {
		t.Errorf("not-found summary missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/search?wd=%E7%A7%91%E5%B9%BB"`) {
		t.Errorf("urlencoded /search link missing:\n%s", got)
	}
	// No result rows in the not-found state.
	if strings.Contains(got, "k-ais__rows") {
		t.Errorf("not-found state must not render rows:\n%s", got)
	}
}

// TestRenderResultsState asserts the results state renders the status phrase,
// summary, filter chips, rows, sub count and alt cards faithfully.
func TestRenderResultsState(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		WD:       "科幻",
		Scope:    "all",
		Mode:     "quick",
		Total:    42,
		Filters: []Filter{
			{Key: "all", Label: "综合", N: 42, On: true},
			{Key: "title", Label: "片名", N: 12},
		},
		Rows: []Row{
			{ID: 1, Title: "科幻片", Pic: "/p/1.jpg", TypeRoot: "电影", Tags: []string{"科幻", "动作"}},
		},
	})

	if !strings.Contains(got, `<span class="k-ais__state">挑好了</span>`) {
		t.Errorf("status phrase missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-ais__mode">综合 · 快速</span>`) {
		t.Errorf("scope · mode chip missing:\n%s", got)
	}
	if !strings.Contains(got, "找到 <b>42</b> 个与「科幻」相关的可看结果") {
		t.Errorf("normal summary missing:\n%s", got)
	}
	if !strings.Contains(got, "相关结果<small>(约1)</small>") {
		t.Errorf("related count missing:\n%s", got)
	}
	// sub count: ais_versions carries a leading space → double space (v11).
	if !strings.Contains(got, "已整理 42  个相关版本") {
		t.Errorf("sub count (double space) missing:\n%s", got)
	}
	// filter chips: active one carries is-active + aria-current.
	if !strings.Contains(got, `class="k-ais__chip is-active"`) {
		t.Errorf("active filter chip missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-ais-filter="all"`) || !strings.Contains(got, `data-k-ais-filter="title"`) {
		t.Errorf("filter chip data attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-current="true"`) {
		t.Errorf("active filter aria-current missing:\n%s", got)
	}
	// alt cards, including the cast link with an escaped &amp;.
	if !strings.Contains(got, `data-k-ais-alt-card="title"`) {
		t.Errorf("title alt card missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/ai-search?wd=%E7%A7%91%E5%B9%BB&amp;scope=cast"`) {
		t.Errorf("cast alt card link missing or &amp; not escaped:\n%s", got)
	}
	if !strings.Contains(got, "这次结果怎么样？") {
		t.Errorf("rate question missing:\n%s", got)
	}
}

// TestRenderFallbackSummary asserts the fallback wording (v11 `{% if _fallback %}`).
func TestRenderFallbackSummary(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		WD:       "科幻",
		Total:    42,
		Fallback: true,
		Rows:     []Row{{ID: 1, Title: "科幻片"}},
	})

	if !strings.Contains(got, "未精确匹配「科幻」，为你推荐热门 <b>42</b> 部。") {
		t.Errorf("fallback summary missing:\n%s", got)
	}
	if strings.Contains(got, "相关的可看结果") {
		t.Errorf("fallback state must not render the normal summary:\n%s", got)
	}
}

// TestRenderRowLinkPriority locks the v11 row-link priority (P1): a non-zero id
// forces url_play(id,1,1) even when an explicit href is present; href is used
// only when id is zero; "#" is the final fallback.
func TestRenderRowLinkPriority(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		WD:       "科幻",
		Rows: []Row{
			{ID: 7, Href: "/custom?x=1", Title: "有id也有href"},
			{ID: 0, Href: "/custom?x=2", Title: "只有href"},
			{ID: 0, Href: "", Title: "都没有"},
		},
	})

	// id present → url_play wins over href (data-href and link href both).
	if !strings.Contains(got, `data-href="/play/7/1/1.html"`) {
		t.Errorf("row data-href must prefer url_play over href:\n%s", got)
	}
	if strings.Contains(got, `/custom?x=1`) {
		t.Errorf("href must not win over id:\n%s", got)
	}
	// id absent → href wins.
	if !strings.Contains(got, `data-href="/custom?x=2"`) {
		t.Errorf("href fallback missing:\n%s", got)
	}
	// neither → "#".
	if !strings.Contains(got, `data-href="#"`) {
		t.Errorf("'#' fallback missing:\n%s", got)
	}
}

// TestResolvedHref locks the link resolution helper in isolation.
func TestResolvedHref(t *testing.T) {
	if got := (Row{ID: 7, Href: "/x"}).ResolvedHref(); got != "/play/7/1/1.html" {
		t.Errorf("id wins: got %q", got)
	}
	if got := (Row{Href: "/x"}).ResolvedHref(); got != "/x" {
		t.Errorf("href fallback: got %q", got)
	}
	if got := (Row{}).ResolvedHref(); got != "#" {
		t.Errorf("empty fallback: got %q", got)
	}
}

// TestRenderRowEscaping asserts row fields are escaped contextually and unsafe
// URL schemes are neutralized by html/template.
func TestRenderRowEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		WD:       "危险 & 科",
		Rows: []Row{
			{ID: 1, Title: "第一集 <b>危险</b>", Meta: "更新中 & 热", Tags: []string{"A&B", "<tag>"}},
			{ID: 0, Href: "javascript:alert(1)", Title: "第二集", Pic: "javascript:alert(2)"},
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
		t.Errorf("ampersand in meta not escaped:\n%s", got)
	}
	// tags joined by | and escaped.
	if !strings.Contains(got, `data-tags="A&amp;B|&lt;tag&gt;"`) {
		t.Errorf("tags join/escape missing:\n%s", got)
	}
	// unsafe URL schemes are neutralized in the navigable/loadable URL contexts
	// (<a href>/<img src>) by html/template's contextual URL filtering (id=0
	// row falls through to the javascript href/src).
	if !strings.Contains(got, `<a class="k-ais__poster" href="#ZgotmplZ"`) {
		t.Errorf("unsafe poster href not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `<img src="#ZgotmplZ" alt="第二集"`) {
		t.Errorf("unsafe img src not neutralized:\n%s", got)
	}
	// data-pic is a data-* attribute, HTML-escaped only (faithful to v11
	// `_pic|e('html_attr')`), so the raw javascript: string survives there.
	if !strings.Contains(got, `data-pic="javascript:alert(2)"`) {
		t.Errorf("data-pic attribute missing or altered:\n%s", got)
	}
	// query keyword chip rendered escaped.
	if !strings.Contains(got, "危险 &amp; 科") {
		t.Errorf("query keyword chip not escaped:\n%s", got)
	}
}

// TestRowHelpers locks the row field resolution helpers.
func TestRowHelpers(t *testing.T) {
	if got := (Row{Pic: "/a.jpg"}).Poster(); got != "/a.jpg" {
		t.Errorf("Poster = %q, want /a.jpg", got)
	}
	if got := (Row{}).Poster(); got != placeholderPoster {
		t.Errorf("Poster fallback = %q, want %q", got, placeholderPoster)
	}
	if got := (Row{Badge: "正片"}).BadgeOr(); got != "正片" {
		t.Errorf("BadgeOr = %q, want 正片", got)
	}
	if got := (Row{}).BadgeOr(); got != "正片" {
		t.Errorf("BadgeOr fallback = %q, want 正片", got)
	}
	if got := (Row{Tags: []string{"a", "b"}}).TagsJoined(); got != "a|b" {
		t.Errorf("TagsJoined = %q, want a|b", got)
	}
	if got := (Row{}).TagsJoined(); got != "" {
		t.Errorf("TagsJoined empty = %q, want empty", got)
	}
}

// TestPageHelpers locks the page-level defaulting helpers.
func TestPageHelpers(t *testing.T) {
	if got := (Page{SiteName: "看剧站"}).TitleOr(); got != "AI 搜索 - 看剧站" {
		t.Errorf("TitleOr = %q", got)
	}
	if got := (Page{Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr override = %q", got)
	}
	if got := (Page{}).LangOr(); got != "zh-Hans" {
		t.Errorf("LangOr = %q, want zh-Hans", got)
	}
	if got := (Page{}).ScopeOr(); got != "all" {
		t.Errorf("ScopeOr = %q, want all", got)
	}
	if got := (Page{Scope: "cast"}).ScopeOr(); got != "cast" {
		t.Errorf("ScopeOr override = %q", got)
	}
	if got := (Page{}).ModeOr(); got != "quick" {
		t.Errorf("ModeOr = %q, want quick", got)
	}
	if got := (Page{Mode: "smart"}).ModeOr(); got != "smart" {
		t.Errorf("ModeOr override = %q", got)
	}
	if got := (Page{Total: 0, Rows: []Row{{}, {}}}).TotalCount(); got != 2 {
		t.Errorf("TotalCount fallback = %d, want 2", got)
	}
	if got := (Page{Total: 42, Rows: []Row{{}, {}}}).TotalCount(); got != 42 {
		t.Errorf("TotalCount explicit = %d, want 42", got)
	}
	if got := (Page{Total: 42}).RowCount(); got != 0 {
		t.Errorf("RowCount = %d, want 0", got)
	}
	// scope/mode chip keys.
	if got := (Page{}).ScopeKey(); got != scopeKeyAll {
		t.Errorf("ScopeKey default = %q", got)
	}
	if got := (Page{Scope: "title"}).ScopeKey(); got != scopeKeyTitle {
		t.Errorf("ScopeKey title = %q", got)
	}
	if got := (Page{Scope: "cast"}).ScopeKey(); got != scopeKeyCast {
		t.Errorf("ScopeKey cast = %q", got)
	}
	if got := (Page{}).ModeKey(); got != modeKeyFast {
		t.Errorf("ModeKey default = %q", got)
	}
	if got := (Page{Mode: "smart"}).ModeKey(); got != modeKeySmart {
		t.Errorf("ModeKey smart = %q", got)
	}
}

// TestPageJSONRoundTrip locks the wire shape the internal page API must produce
// for the kanju AI 搜索落地页: exact field names and lossless round-trip.
func TestPageJSONRoundTrip(t *testing.T) {
	p := Page{
		SiteName:  "看剧站",
		Lang:      "zh-Hans",
		Canonical: "/ai-search?wd=x",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/ai-search?wd=x"},
		},
		Scope:    "all",
		Mode:     "quick",
		WD:       "科幻",
		Filters:  []Filter{{Key: "all", Label: "综合", N: 42, On: true}},
		Total:    42,
		Fallback: true,
		Rows: []Row{{
			ID: 1, Href: "", Pic: "/p/1.jpg", Badge: "正片", TypeRoot: "电影",
			Year: 2026, Hits: 100, UpdatedAt: "2026-12-20", Title: "科幻片",
			Meta: "更新中", Remarks: "热", Area: "大陆", Tags: []string{"科幻", "动作"},
		}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"alternates"`, `"scope"`, `"mode"`, `"wd"`, `"filters"`,
		`"total"`, `"rows"`, `"fallback"`, `"type_root"`, `"updated_at"`,
		`"remarks"`, `"area"`, `"tags"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("wire key %s missing from JSON:\n%s", key, b)
		}
	}
	for _, leak := range []string{`"SiteName"`, `"ScopeKey"`, `"ModeKey"`, `"ResolvedHref"`, `"TypeRoot"`, `"UpdatedAt"`, `"TagsJoined"`} {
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
		Canonical: "/ai-search?wd=x&scope=all",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/ai-search?wd=x&scope=all"},
		},
	})

	if !strings.Contains(got, `<link rel="canonical" href="/ai-search?wd=x&amp;scope=all">`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/ai-search?wd=x&amp;scope=all">`) {
		t.Errorf("alternate link missing or unescaped:\n%s", got)
	}
}

// TestRenderOverlays asserts the static overlays (drawer / fmore / pip) are
// rendered server-side.
func TestRenderOverlays(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	for _, want := range []string{
		`<div class="k-ais-drawer" data-k-ais-drawer hidden>`,
		`<div class="k-ais-fmore" data-k-ais-fmore-root hidden>`,
		`<div class="k-ais-pip" data-k-ais-pip-root hidden>`,
		`data-k-ais-d-title`,
		`data-k-ais-d-eps`,
		`data-k-ais-fmore-dims`,
		`data-k-ais-pip-stage`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("overlay element missing: %q\n%s", want, got)
		}
	}
}
