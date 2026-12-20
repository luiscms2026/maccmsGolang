package midnight

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p CatalogPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// pinYear overrides the package year source so the ethics year-filter window
// can be asserted deterministically, restoring the original on cleanup.
func pinYear(t *testing.T, y int) {
	t.Helper()
	old := yearFunc
	yearFunc = func() int { return y }
	t.Cleanup(func() { yearFunc = old })
}

// TestRenderCatalogNoJSFirstScreen asserts the catalog first screen is a
// standalone HTML document whose heading is server-rendered into <title> and
// <h1> (escaped), whose SEO metadata is present, and which has no <script>.
func TestRenderCatalogNoJSFirstScreen(t *testing.T) {
	got := render(t, CatalogPage{
		SiteName:    "看剧站",
		Title:       `合成 <伦理> "片库" & 详情`,
		Description: "合成描述",
		Canonical:   "https://example.test/midnight-theater/catalog",
		Robots:      "index,follow",
		Items:       []Item{{Name: "第一集", ID: 1}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;伦理&gt; &#34;片库&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-page__title">`+escaped+`</h1>`) {
		t.Errorf("escaped heading missing from <h1>:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escaped+`</span>`) {
		t.Errorf("escaped heading missing from the page bar:\n%s", got)
	}
	if strings.Contains(got, "<伦理>") {
		t.Errorf("raw heading markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/midnight-theater/catalog"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page__back" href="/midnight-theater"`) {
		t.Errorf("back link to /midnight-theater missing:\n%s", got)
	}
}

// TestRenderCatalogTitleFallback locks the <title> fallback chain: explicit
// Title wins; otherwise "{title} - {site}"; otherwise the bare default title.
func TestRenderCatalogTitleFallback(t *testing.T) {
	t.Run("explicit-title-wins", func(t *testing.T) {
		got := render(t, CatalogPage{SiteName: "站", Title: "显式标题"})
		if !strings.Contains(got, "<title>显式标题</title>") {
			t.Errorf("explicit title missing:\n%s", got)
		}
	})
	t.Run("composed-title", func(t *testing.T) {
		got := render(t, CatalogPage{SiteName: "站"})
		if !strings.Contains(got, "<title>伦理片库 - 站</title>") {
			t.Errorf("composed title missing:\n%s", got)
		}
	})
	t.Run("default-only", func(t *testing.T) {
		got := render(t, CatalogPage{})
		if !strings.Contains(got, "<title>伦理片库</title>") {
			t.Errorf("default title missing:\n%s", got)
		}
		if !strings.Contains(got, `<h1 class="k-page__title">伦理片库</h1>`) {
			t.Errorf("default heading missing from <h1>:\n%s", got)
		}
	})
}

// TestRenderCatalogXSSEscaping is the XSS counter-example: unsafe markup in item
// fields must be escaped, never emitted as executable markup, and no <script>
// may appear on the first screen.
func TestRenderCatalogXSSEscaping(t *testing.T) {
	got := render(t, CatalogPage{
		SiteName: "看剧站",
		Items: []Item{
			{Name: "<script>alert(1)</script>", Sub: "<img src=x onerror=alert(2)>", Remarks: "<b>badge</b>", Area: "<svg onload=alert(3)>", ID: 1},
			{Name: "正常 & 续集", Year: 2025, Area: "中国大陆", ID: 2},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("XSS payload must not survive as a <script> element:\n%s", got)
	}
	if strings.Contains(got, "<img src=x onerror") {
		t.Errorf("XSS payload in Sub was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<svg onload") {
		t.Errorf("XSS payload in Area was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>badge</b>") {
		t.Errorf("XSS payload in Remarks was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped script payload missing:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(2)&gt;") {
		t.Errorf("escaped img payload missing:\n%s", got)
	}
	if !strings.Contains(got, "正常 &amp; 续集") {
		t.Errorf("ampersand in item title not escaped:\n%s", got)
	}
	if !strings.Contains(got, "2025 · 中国大陆") {
		t.Errorf("year · area meta fallback missing:\n%s", got)
	}
}

// TestRenderCatalogEmptyState is the missing-data counter-example: an empty
// items list renders the v11 empty state server-side, still without JavaScript,
// and the empty text is overridable.
func TestRenderCatalogEmptyState(t *testing.T) {
	got := render(t, CatalogPage{SiteName: "看剧站"})

	if !strings.Contains(got, `<div class="k-midnight-eth__empty" data-k-mid-eth-empty>`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-midnight__empty-title">暂无符合条件的影片</p>`) {
		t.Errorf("default empty title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-midnight__empty-desc">试试其他关键词，或清空搜索查看影片。</p>`) {
		t.Errorf("default empty hint missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "k-mid-eth__card") {
		t.Errorf("empty catalog must not render any card:\n%s", got)
	}

	custom := render(t, CatalogPage{
		SiteName:   "看剧站",
		EmptyTitle: "该筛选下没有影片",
		EmptyHint:  "换个地区试试",
	})
	if !strings.Contains(custom, `<p class="k-midnight__empty-title">该筛选下没有影片</p>`) {
		t.Errorf("custom empty title missing:\n%s", custom)
	}
	if !strings.Contains(custom, `<p class="k-midnight__empty-desc">换个地区试试</p>`) {
		t.Errorf("custom empty hint missing:\n%s", custom)
	}
}

// TestRenderCatalogErrorState asserts the error state replaces the filters and
// grid, renders the friendly error heading and escapes the error text (the SSR
// must not leak raw internal details or executable markup).
func TestRenderCatalogErrorState(t *testing.T) {
	got := render(t, CatalogPage{
		SiteName: "看剧站",
		Error:    `<detail>db host 10.0.0.5:3306 failed</detail>`,
		Items:    []Item{{Name: "不该出现", ID: 1}},
	})

	if !strings.Contains(got, `<div class="k-errbox" role="alert">`) {
		t.Errorf("error box missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="k-errbox__title">加载失败</h2>`) {
		t.Errorf("error heading missing:\n%s", got)
	}
	if strings.Contains(got, "<detail>db host 10.0.0.5:3306 failed</detail>") {
		t.Errorf("error detail markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;detail&gt;db host 10.0.0.5:3306 failed&lt;/detail&gt;") {
		t.Errorf("escaped error detail missing:\n%s", got)
	}
	if strings.Contains(got, "不该出现") {
		t.Errorf("error state must not render the item grid:\n%s", got)
	}
	if strings.Contains(got, "k-midnight-eth__filters") {
		t.Errorf("error state must not render the filter form:\n%s", got)
	}
}

// TestRenderCatalogSortFilter asserts the sort toggle renders the active state
// for the current order (default hits) and switches the active class when order
// is "time".
func TestRenderCatalogSortFilter(t *testing.T) {
	got := render(t, CatalogPage{SiteName: "站"})

	if !strings.Contains(got, `<div class="k-midnight-eth__sort" role="group" aria-label="排序">`) {
		t.Errorf("sort group missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/midnight-theater/catalog?order=time">最新`) {
		t.Errorf("sort-to-time link missing:\n%s", got)
	}
	// Default order is hits: the 热门 link is active and the 最新 link is not.
	if !strings.Contains(got, `class="is-active" aria-pressed="true" href="/midnight-theater/catalog">热门`) {
		t.Errorf("active 热门 link missing:\n%s", got)
	}

	timeGot := render(t, CatalogPage{SiteName: "站", Order: "time"})
	if !strings.Contains(timeGot, `class="is-active" aria-pressed="true" href="/midnight-theater/catalog?order=time">最新`) {
		t.Errorf("active 最新 link missing when order=time:\n%s", timeGot)
	}
}

// TestRenderCatalogAreaYearOptions asserts the area and year selects render all
// v11 options and mark the selected value.
func TestRenderCatalogAreaYearOptions(t *testing.T) {
	pinYear(t, 2026)
	got := render(t, CatalogPage{SiteName: "站", Area: "日本", Year: 2024})

	for _, area := range Areas {
		if !strings.Contains(got, ">"+area+"</option>") {
			t.Errorf("area option %q missing:\n%s", area, got)
		}
	}
	if !strings.Contains(got, `<option value="日本" selected>日本</option>`) {
		t.Errorf("selected area option missing:\n%s", got)
	}
	// v11 `for i in 0..40` yields 2026..1986 (41 options), each labelled "N年".
	for y := 2026; y >= 1986; y-- {
		if !strings.Contains(got, fmt.Sprintf(`<option value="%d"`, y)) {
			t.Errorf("year option %d missing:\n%s", y, got)
		}
		if !strings.Contains(got, fmt.Sprintf(`>%d年</option>`, y)) {
			t.Errorf("year option %d label missing:\n%s", y, got)
		}
	}
	if strings.Contains(got, "1985年") {
		t.Errorf("year option outside the 41-year window rendered:\n%s", got)
	}
	if !strings.Contains(got, `<option value="2024" selected>2024年</option>`) {
		t.Errorf("selected year option missing:\n%s", got)
	}
}

// TestRenderCatalogAnimeFilter asserts the anime radio-group links render the
// correct active state for each filter value.
func TestRenderCatalogAnimeFilter(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		got := render(t, CatalogPage{SiteName: "站"})
		if !strings.Contains(got, `class="is-active" aria-pressed="true" href="/midnight-theater/catalog">全部`) {
			t.Errorf("active 全部 link missing:\n%s", got)
		}
	})
	t.Run("only", func(t *testing.T) {
		got := render(t, CatalogPage{SiteName: "站", Anime: "only"})
		if !strings.Contains(got, `class="is-active" aria-pressed="true" href="/midnight-theater/catalog?anime=only">仅看动漫`) {
			t.Errorf("active 仅看动漫 link missing:\n%s", got)
		}
	})
	t.Run("exclude", func(t *testing.T) {
		got := render(t, CatalogPage{SiteName: "站", Anime: "exclude"})
		if !strings.Contains(got, `class="is-active" aria-pressed="true" href="/midnight-theater/catalog?anime=exclude">排除动漫`) {
			t.Errorf("active 排除动漫 link missing:\n%s", got)
		}
	})
}

// TestRenderCatalogFilterURLs asserts the sort/anime link builders preserve the
// other active filters and reset the page, producing RFC-3986-safe URLs whose
// ampersands are escaped by html/template in the href context.
func TestRenderCatalogFilterURLs(t *testing.T) {
	p := CatalogPage{Keyword: "a b&c", Area: "日本", Year: 2024, Anime: "only", Order: "time"}

	// url.Values.Encode sorts keys alphabetically; buildQuery additionally
	// encodes spaces as %20 (RFC 3986). Assert the exact deterministic query.
	if got, want := p.SortURL("hits"), "/midnight-theater/catalog?anime=only&area=%E6%97%A5%E6%9C%AC&wd=a%20b%26c&year=2024"; got != want {
		t.Errorf("SortURL(hits) = %q, want %q", got, want)
	}
	if got, want := p.AnimeURL(""), "/midnight-theater/catalog?area=%E6%97%A5%E6%9C%AC&order=time&wd=a%20b%26c&year=2024"; got != want {
		t.Errorf("AnimeURL(\"\") = %q, want %q", got, want)
	}

	// Rendered href escapes the '&' separators as '&amp;' and keeps the
	// percent-encoded value bytes intact (no raw '+' and no mangled '&').
	got := render(t, p)
	if !strings.Contains(got, `href="/midnight-theater/catalog?anime=only&amp;area=%E6%97%A5%E6%9C%AC&amp;wd=a%20b%26c&amp;year=2024">热门`) {
		t.Errorf("escaped filtered href missing:\n%s", got)
	}
}

// TestRenderCatalogLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as executable
// javascript:).
func TestRenderCatalogLinkEscaping(t *testing.T) {
	got := render(t, CatalogPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/midnight-theater/catalog?a=1&b=2",
		Items: []Item{
			{Name: "带参数", Href: "/play/1/1/1.html?x=1&y=2", ID: 1},
			{Name: "危险协议", Href: "javascript:alert(1)", ID: 2},
		},
	})

	if !strings.Contains(got, `href="https://example.test/midnight-theater/catalog?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderCatalogPager asserts the no-JS "加载更多" link advances the page
// (preserving filters) while the last page renders the end hint instead.
func TestRenderCatalogPager(t *testing.T) {
	more := render(t, CatalogPage{
		SiteName:   "看剧站",
		Page:       1,
		Total:      50,
		TotalPages: 3,
		Items:      []Item{{Name: "影片", ID: 1}},
	})
	if !strings.Contains(more, `href="/midnight-theater/catalog?page=2">加载更多</a>`) {
		t.Errorf("load-more link missing:\n%s", more)
	}
	if strings.Contains(more, `data-k-mid-eth-end>已加载全部影片`) {
		t.Errorf("end hint must not render when more pages remain:\n%s", more)
	}

	last := render(t, CatalogPage{
		SiteName: "看剧站",
		Page:     3,
		Total:    50,
		Items:    []Item{{Name: "影片", ID: 1}},
	})
	if !strings.Contains(last, `>已加载全部影片</p>`) {
		t.Errorf("end hint missing on last page:\n%s", last)
	}
	if strings.Contains(last, "加载更多") {
		t.Errorf("load-more link must not render on the last page:\n%s", last)
	}
}

// TestCatalogPageJSONContract locks the wire shape the internal page API must
// produce for the kanju midnight ethics catalog page, and round-trips through
// json.
func TestCatalogPageJSONContract(t *testing.T) {
	p := CatalogPage{
		SiteName:    "看剧站",
		Title:       "伦理片库",
		Description: "示例描述",
		Canonical:   "https://example.test/midnight-theater/catalog",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Keyword:     "关键词",
		Order:       "time",
		Area:        "日本",
		Year:        2024,
		Anime:       "only",
		Items: []Item{{
			ID:      5,
			TypeID:  1,
			TypeID1: 2,
			Name:    "第一集",
			Sub:     "主演：某人",
			Pic:     "/p/1.jpg",
			Remarks: "更新至第3集",
			Year:    2024,
			Area:    "日本",
			Hits:    123,
		}},
		Page:    1,
		PerPage: 24,
		Total:   50,
		TypeIDs: []int64{1, 2},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	for _, want := range []string{
		`"site_name":"看剧站"`,
		`"keyword":"关键词"`,
		`"order":"time"`,
		`"area":"日本"`,
		`"year":2024`,
		`"anime":"only"`,
		`"items":[{"id":5,"type_id":1,"type_id_1":2,"name":"第一集","sub":"主演：某人","pic":"/p/1.jpg","remarks":"更新至第3集","year":2024,"area":"日本","hits":123}]`,
		`"page":1`,
		`"per_page":24`,
		`"total":50`,
		`"type_ids":[1,2]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal contract missing %s:\n got: %s", want, b)
		}
	}

	var back CatalogPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderCatalogTemplateName locks the lookup name: ParseFS names the
// template by its base name ("catalog.html"), which is the exact value the
// internal page API must dispatch on once the shared renderer learns theme
// dispatch.
func TestRenderCatalogTemplateName(t *testing.T) {
	if catalogTmpl.Name() != "catalog.html" {
		t.Errorf("template base name = %q, want %q", catalogTmpl.Name(), "catalog.html")
	}
	if catalogTmpl.Lookup("catalog.html") == nil {
		t.Errorf("Lookup(%q) is nil", "catalog.html")
	}
}
