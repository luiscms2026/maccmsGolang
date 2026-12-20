package playlists

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShareCodePage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderShareCode(&sb, p); err != nil {
		t.Fatalf("RenderShareCode: %v", err)
	}
	return sb.String()
}

// TestRenderShareCodeNoJSFirstScreen asserts the share-code first screen is a
// standalone HTML document whose title is server-rendered (escaped), whose SEO
// metadata is present, and which has no <script>.
func TestRenderShareCodeNoJSFirstScreen(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName:    "看剧站",
		Title:       `合成 <片单> "标题" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/playlists/share-code",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;片单&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if strings.Contains(got, "<片单>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/playlists/share-code"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
}

// TestRenderShareCodeTitleFallback locks the <title> fallback chain: explicit
// Title wins; otherwise "片单分享 - {site}"; otherwise the bare "片单分享".
func TestRenderShareCodeTitleFallback(t *testing.T) {
	t.Run("explicit-title-wins", func(t *testing.T) {
		got := render(t, ShareCodePage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("explicit title missing:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, ShareCodePage{SiteName: "站"})
		if !strings.Contains(got, "<title>片单分享 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("bare-title", func(t *testing.T) {
		got := render(t, ShareCodePage{})
		if !strings.Contains(got, "<title>片单分享</title>") {
			t.Errorf("bare title missing:\n%s", got)
		}
	})
}

// TestRenderShareCodeToolbar asserts the playlist toolbar renders server-side:
// the sort tabs with the v11 active/aria-selected state, the "输入分享码"
// button (data-k-open hook), and the /search form.
func TestRenderShareCodeToolbar(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "站", Sort: "hot"})

	if !strings.Contains(got, `<div class="k-pltoolbar">`) {
		t.Errorf("toolbar missing:\n%s", got)
	}
	if !strings.Contains(got, `role="tablist" aria-label="片单排序"`) {
		t.Errorf("sort tablist missing:\n%s", got)
	}
	if !strings.Contains(got, `class="is-active" data-k-pl-sort="hot" aria-selected="true">热门`) {
		t.Errorf("hot tab active state missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-pl-sort="new" aria-selected="false">最新`) {
		t.Errorf("new tab inactive state missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-pltoolbar__code" data-k-open="share-code">输入分享码`) {
		t.Errorf("share-code entry button missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-plsearch" action="/search" method="get" role="search">`) {
		t.Errorf("search form missing:\n%s", got)
	}
	if !strings.Contains(got, `type="search" name="wd" placeholder="搜索片单标题或简介"`) {
		t.Errorf("search input missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-plsearch__submit">搜索`) {
		t.Errorf("search submit missing:\n%s", got)
	}
}

// TestRenderShareCodeToolbarSortNew asserts the "new" sort tab renders active
// when Sort == "new", and the "hot" tab is then inactive.
func TestRenderShareCodeToolbarSortNew(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "站", Sort: "new"})

	if !strings.Contains(got, `data-k-pl-sort="hot" aria-selected="false">热门`) {
		t.Errorf("hot tab must be inactive when sort=new:\n%s", got)
	}
	if !strings.Contains(got, `class="is-active" data-k-pl-sort="new" aria-selected="true">最新`) {
		t.Errorf("new tab active state missing:\n%s", got)
	}
}

// TestRenderShareCodeSortNormalization asserts any Sort other than "new"
// resolves to "hot" (v11: pl_sort != 'new' → 'hot').
func TestRenderShareCodeSortNormalization(t *testing.T) {
	for _, s := range []string{"", "hot", "bogus"} {
		got := render(t, ShareCodePage{SiteName: "站", Sort: s})
		if !strings.Contains(got, `class="is-active" data-k-pl-sort="hot" aria-selected="true">热门`) {
			t.Errorf("sort %q must normalize to hot:\n%s", s, got)
		}
		if strings.Contains(got, `data-k-pl-sort="new" aria-selected="true"`) {
			t.Errorf("sort %q must not activate new:\n%s", s, got)
		}
	}
}

// TestRenderShareCodeCards asserts the grid renders each playlist card with
// the /playlists/{id} link, the poster (falling back to the placeholder) and
// the "sub · num 部影片" meta line.
func TestRenderShareCodeCards(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items: []ShareCodeItem{
			{ID: 7, Title: "经典港片", Sub: "怀旧精选", Num: 12, Pic: "/pics/7.jpg"},
			{ID: 9, Title: "科幻合集", Num: 3},
		},
	})

	if !strings.Contains(got, `<div class="k-plgrid" aria-hidden="true">`) {
		t.Errorf("grid missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-plcard" href="/playlists/7" tabindex="-1"`) {
		t.Errorf("card link /playlists/7 missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/pics/7.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	if !strings.Contains(got, "经典港片") {
		t.Errorf("card title missing:\n%s", got)
	}
	if !strings.Contains(got, "怀旧精选 · 12 部影片") {
		t.Errorf("card meta missing:\n%s", got)
	}
	// Second card: no pic falls back to the placeholder poster.
	if !strings.Contains(got, `src="`+PlaceholderPoster+`"`) {
		t.Errorf("placeholder poster fallback missing:\n%s", got)
	}
	if !strings.Contains(got, " · 3 部影片") {
		t.Errorf("card meta with empty sub missing:\n%s", got)
	}
}

// TestRenderShareCodeEmptyState asserts the server-rendered empty placeholder
// appears when there are no items, still without JavaScript, and that a custom
// empty_text overrides the default.
func TestRenderShareCodeEmptyState(t *testing.T) {
	got := render(t, ShareCodePage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无片单</div>`) {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-plgrid") {
		t.Errorf("empty page must not render the grid:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	custom := render(t, ShareCodePage{SiteName: "看剧站", EmptyText: "输入分享码，查看朋友的片单"})
	if !strings.Contains(custom, `<div class="k-rail-empty">输入分享码，查看朋友的片单</div>`) {
		t.Errorf("custom empty text missing:\n%s", custom)
	}
}

// TestRenderShareCodeErrorState asserts the error state takes precedence over
// both the grid and the empty state, and that the toolbar is still rendered.
func TestRenderShareCodeErrorState(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Error:    "片单加载失败，请稍后重试",
		Items:    []ShareCodeItem{{ID: 1, Title: "片单"}},
	})

	if !strings.Contains(got, `<div class="k-rail-error" role="alert">片单加载失败，请稍后重试</div>`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if strings.Contains(got, "k-plgrid") {
		t.Errorf("error page must not render the card grid:\n%s", got)
	}
	if strings.Contains(got, "k-rail-empty") {
		t.Errorf("error page must not render the empty state:\n%s", got)
	}
	if !strings.Contains(got, "k-pltoolbar") {
		t.Errorf("error page must keep the toolbar:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderShareCodeEscapesItems asserts item title/sub markup and hostile
// URLs are escaped, never emitted as executable markup.
func TestRenderShareCodeEscapesItems(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Items: []ShareCodeItem{
			{ID: 1, Title: "第一片单 <b>危险</b>", Sub: "副标 & 续", Num: 2},
			{ID: 2, Title: "第二片单", Pic: "javascript:alert(1)"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded item markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第一片单 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if !strings.Contains(got, "副标 &amp; 续") {
		t.Errorf("ampersand in item sub not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderShareCodeEscapesErrorState is the XSS counter-example for the
// error state: a hostile error message must not inject markup.
func TestRenderShareCodeEscapesErrorState(t *testing.T) {
	got := render(t, ShareCodePage{
		SiteName: "看剧站",
		Error:    `<img src=x onerror=alert(1)>加载失败`,
	})

	if strings.Contains(got, "<img src=x") {
		t.Errorf("hostile error message was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;加载失败") {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// TestShareCodePageJSONContract locks the wire shape the internal page API
// must produce for the kanju playlist share-code page, and that a round-trip
// through json preserves the value.
func TestShareCodePageJSONContract(t *testing.T) {
	p := ShareCodePage{
		SiteName:    "看剧站",
		Title:       "片单分享 - 看剧站",
		Description: "示例描述",
		Canonical:   "https://example.test/playlists/share-code",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Sort:        "hot",
		Items:       []ShareCodeItem{{ID: 7, Pic: "/pics/7.jpg", Title: "经典港片", Sub: "怀旧精选", Num: 12}},
		EmptyText:   "暂无片单",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"title":"片单分享 - 看剧站"`,
		`"description":"示例描述"`,
		`"canonical":"https://example.test/playlists/share-code"`,
		`"robots":"index,follow"`,
		`"lang":"zh-Hans"`,
		`"sort":"hot"`,
		`"items":[{"id":7,"pic":"/pics/7.jpg","title":"经典港片","sub":"怀旧精选","num":12}]`,
		`"empty_text":"暂无片单"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
		}
	}

	var back ShareCodePage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestShareCodeItemOmitEmpty locks the omitempty wire behavior for the
// optional id/pic/sub/num fields (zero values must serialize away).
func TestShareCodeItemOmitEmpty(t *testing.T) {
	p := ShareCodePage{Items: []ShareCodeItem{{Title: "片单"}}}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"items":[{"title":"片单"}]`) {
		t.Errorf("item omitempty not honored:\n%s", b)
	}
}

// TestRenderShareCodeTemplateName locks the lookup name: ParseFS names the
// template by its base name ("share_code.html"), which is the exact value the
// internal page API must dispatch on once the shared renderer learns theme
// dispatch. A rename here breaks that lookup.
func TestRenderShareCodeTemplateName(t *testing.T) {
	if shareCodeTmpl.Name() != "share_code.html" {
		t.Errorf("template base name = %q, want %q", shareCodeTmpl.Name(), "share_code.html")
	}
	if shareCodeTmpl.Lookup("share_code.html") == nil {
		t.Errorf("Lookup(%q) is nil", "share_code.html")
	}
}
