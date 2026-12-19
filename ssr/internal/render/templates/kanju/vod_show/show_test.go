package vod_show

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts the vod/show page is a standalone document
// whose title and heading are server-rendered into <title>/<h1> (with the v11
// " - {site.name}" suffix), escaped, and whose first screen has no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  `合成 <站> "名" & 详情`,
		PageTitle: `全部 <影片> "标题" & 详情`,
		Lang:      "zh-Hans",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const title = `全部 &lt;影片&gt; &#34;标题&#34; &amp; 详情`
	const site = `合成 &lt;站&gt; &#34;名&#34; &amp; 详情`
	if !strings.Contains(got, "<title>"+title+" - "+site+"</title>") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, "<h1 class=\"k-page__title\">"+title+"</h1>") {
		t.Errorf("escaped heading missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<影片>") || strings.Contains(got, "<站>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderNoJSSEO asserts canonical/robots/description/hreflang render as
// static server-side markup without JavaScript.
func TestRenderNoJSSEO(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "看剧站",
		Description: "合成描述",
		Canonical:   "https://example.test/vod/show",
		Robots:      "index,follow",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/vod/show"}, {Lang: "en", Href: "/en/vod/show"}},
	})

	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/vod/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/vod/show">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/vod/show">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}

// TestRenderMeta asserts the v11 kanju base-shell metadata (referrer,
// theme-color) and the SEO keywords/description render server-side and are
// escaped contextually (v11 layout/base.twig + widget/seo_meta.twig).
func TestRenderMeta(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:    "看剧站",
		PageTitle:   "全部影片",
		Description: `合成 <影片> 描述 & "详情"`,
		Keywords:    "电影, 动作 & 冒险",
		Canonical:   "https://example.test/vod/show",
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影, 动作 &amp; 冒险">`) {
		t.Errorf("escaped keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成 &lt;影片&gt; 描述 &amp; &#34;详情&#34;">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if strings.Contains(got, "<影片> 描述") {
		t.Errorf("raw description markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/vod/show">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>全部影片 - 看剧站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}

	// Empty description/keywords must not emit empty meta tags (v11 seo_meta.twig
	// omits the tag when the value is empty).
	bare := render(t, ShowPage{SiteName: "看剧站"})
	if strings.Contains(bare, `name="description"`) || strings.Contains(bare, `name="keywords"`) {
		t.Errorf("empty description/keywords must not emit meta tags:\n%s", bare)
	}
}

// TestDefaultYears locks the v11 fixed vod year window (current year down 9,
// 10 entries descending).
func TestDefaultYears(t *testing.T) {
	got := DefaultYears(2026)
	want := []int{2026, 2025, 2024, 2023, 2022, 2021, 2020, 2019, 2018, 2017}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultYears(2026) = %v, want %v", got, want)
	}
}

// TestFilterYearsFallback locks the P1 fix: an empty Years field must still
// produce the 10-year window (never an empty year filter), while an explicit
// Years override is passed through unchanged.
func TestFilterYearsFallback(t *testing.T) {
	p := ShowPage{Children: []TypeChip{{ID: 1, Name: "电影"}}}
	got := p.FilterYears()
	if len(got) != 10 {
		t.Fatalf("FilterYears() empty fallback = %d entries, want 10", len(got))
	}
	if got[0] != time.Now().Year() || got[9] != time.Now().Year()-9 {
		t.Errorf("FilterYears() fallback = %v, want %d..%d", got, time.Now().Year(), time.Now().Year()-9)
	}

	p.Years = []int{2030, 2020}
	if !reflect.DeepEqual(p.FilterYears(), []int{2030, 2020}) {
		t.Errorf("explicit Years override not passed through: %v", p.FilterYears())
	}
}

// TestRenderFilterChips locks the filter navigation: up to 16 type chips plus
// the always-on 10-year vod window, with ?tid=17 truncated and the channel
// base defaulting to /vod/show.
func TestRenderFilterChips(t *testing.T) {
	children := make([]TypeChip, 17)
	for i := range children {
		children[i] = TypeChip{ID: int64(i + 1), Name: "类" + strconv.Itoa(i+1)}
	}
	got := render(t, ShowPage{Children: children})

	if !strings.Contains(got, `href="/vod/show?tid=16"`) {
		t.Errorf("16th type chip missing:\n%s", got)
	}
	if strings.Contains(got, `href="/vod/show?tid=17"`) {
		t.Errorf("17th type chip must be truncated (v11 children|slice(0,16)):\n%s", got)
	}
	if strings.Contains(got, `?tid=17`) {
		t.Errorf("?tid=17 leaked into output:\n%s", got)
	}

	cur := time.Now().Year()
	if !strings.Contains(got, `href="/vod/show?year=`+strconv.Itoa(cur)+`"`) {
		t.Errorf("current-year chip missing:\n%s", got)
	}
	if n := strings.Count(got, "?year="); n != 10 {
		t.Errorf("year filter links = %d, want 10:\n%s", n, got)
	}
}

// TestRenderNoFilterWithoutChildren asserts the filter nav (including the year
// window) is omitted when there are no type children, matching v11
// `_is_vod and children|length`.
func TestRenderNoFilterWithoutChildren(t *testing.T) {
	got := render(t, ShowPage{SiteName: "看剧站", Items: []CardItem{{ID: 1, Name: "影片"}}})
	if strings.Contains(got, "?year=") {
		t.Errorf("year filter must be absent without children:\n%s", got)
	}
	if strings.Contains(got, "k-chips") {
		t.Errorf("filter chips must be absent without children:\n%s", got)
	}
}

// TestCardHref locks the v11 content_card.twig vod link fallback: explicit URL
// → url_play(id,1,1) → "#".
func TestCardHref(t *testing.T) {
	cases := []struct {
		name string
		item CardItem
		want string
	}{
		{"explicit-url", CardItem{ID: 7, URL: "/vod/7.html"}, "/vod/7.html"},
		{"id-fallback", CardItem{ID: 42}, "/play/42/1/1.html"},
		{"no-id-no-url", CardItem{Name: "无链接"}, "#"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.item.Href(); got != c.want {
				t.Errorf("Href() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderCardLinkFallback locks the P1 fix: a v11-shaped list item (id but
// no url) must render url_play(id,1,1), not href="#".
func TestRenderCardLinkFallback(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items:    []CardItem{{ID: 42, Name: "有 ID 无 URL"}},
	})
	if !strings.Contains(got, `href="/play/42/1/1.html"`) {
		t.Errorf("id-derived card link missing:\n%s", got)
	}
	if strings.Contains(got, `href="#"`) {
		t.Errorf("card must not fall back to href=\"#\" when id is present:\n%s", got)
	}
}

// TestRenderCardFields asserts the card title/meta/poster are server-rendered
// and escaped: pic falls back to pic_thumb then the placeholder, sub falls back
// to "year · area", remarks renders the badge, and name_fallback supplies the
// title.
func TestRenderCardFields(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items: []CardItem{
			{
				ID:      1,
				Name:    `危险 <b>标题</b>`,
				Pic:     "/img/1.jpg",
				Remarks: "更新至 12 集",
				Sub:     "第一季",
				Year:    2024,
				Area:    "大陆",
			},
			{
				ID:           2,
				NameFallback: "回退标题",
				Year:         2023,
			},
		},
	})

	if strings.Contains(got, "<b>标题</b>") {
		t.Errorf("card title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "危险 &lt;b&gt;标题&lt;/b&gt;") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/img/1.jpg"`) {
		t.Errorf("card poster missing:\n%s", got)
	}
	if !strings.Contains(got, `>更新至 12 集<`) {
		t.Errorf("card remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, `>第一季<`) {
		t.Errorf("card sub meta missing:\n%s", got)
	}
	// name_fallback supplies the title; no pic → placeholder.
	if !strings.Contains(got, `>回退标题<`) {
		t.Errorf("name_fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/static/images/placeholder/poster-1.svg"`) {
		t.Errorf("poster placeholder missing:\n%s", got)
	}
}

// TestRenderSubDerivation asserts the "year · area" / year / area derivation
// used when sub is empty or equals the name.
func TestRenderSubDerivation(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items: []CardItem{
			{ID: 1, Name: "某片", Year: 2024, Area: "大陆"},
			{ID: 2, Name: "某剧", Year: 2023},
			{ID: 3, Name: "某影", Area: "美国"},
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

// TestRenderEmptyState asserts the server-rendered empty placeholder appears
// when the list has no items, still without JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, ShowPage{SiteName: "看剧站"})
	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-list placeholder missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}

	got = render(t, ShowPage{SiteName: "看剧站", EmptyText: "这里还没有内容"})
	if !strings.Contains(got, "这里还没有内容") {
		t.Errorf("custom empty text missing:\n%s", got)
	}
}

// TestRenderPaginationDefaults locks the infinite-scroll attributes: page and
// per_page default to 1/20 (v11 |default(1)/|default(20)), and the load-more
// block only renders when total_pages > 1.
func TestRenderPaginationDefaults(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:   "看剧站",
		Items:      []CardItem{{ID: 1, Name: "影片"}},
		Pagination: Pagination{TotalPages: 5},
	})
	if !strings.Contains(got, `data-k-infinite`) {
		t.Errorf("infinite-scroll marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-page="1"`) {
		t.Errorf("data-k-page default(1) missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-perpage="20"`) {
		t.Errorf("data-k-perpage default(20) missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-total="5"`) {
		t.Errorf("data-k-total missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-endpoint="/api/vods"`) {
		t.Errorf("data-k-endpoint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-inf-hint`) {
		t.Errorf("load-more hint missing:\n%s", got)
	}

	// total_pages <= 1 → no infinite-scroll markers.
	got = render(t, ShowPage{SiteName: "看剧站", Items: []CardItem{{ID: 1, Name: "影片"}}})
	if strings.Contains(got, "data-k-infinite") {
		t.Errorf("infinite-scroll must be absent when total_pages <= 1:\n%s", got)
	}
}

// TestRenderLinkEscaping asserts card URLs are context-escaped and unsafe
// schemes are neutralized by html/template.
func TestRenderLinkEscaping(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:  "看剧站",
		Canonical: "https://example.test/?a=1&b=2",
		Items: []CardItem{
			{ID: 1, Name: "带参数", URL: "/vod/1?x=1&y=2"},
			{ID: 2, Name: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in card href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestChannelBaseDefault locks the default channel base (/vod/show) and the
// explicit override, matching v11 ModuleShow's channel_base.
func TestChannelBaseDefault(t *testing.T) {
	p := ShowPage{Children: []TypeChip{{ID: 1, Name: "电影"}}}
	if got := p.Base(); got != "/vod/show" {
		t.Errorf("Base() = %q, want %q", got, "/vod/show")
	}
	got := render(t, p)
	if !strings.Contains(got, `href="/vod/show?tid=1"`) {
		t.Errorf("default channel base missing from chip link:\n%s", got)
	}

	p.ChannelBase = "/vod/show/other"
	if got := p.Base(); got != "/vod/show/other" {
		t.Errorf("explicit Base() = %q, want %q", got, "/vod/show/other")
	}
	got = render(t, p)
	if !strings.Contains(got, `href="/vod/show/other?tid=1"`) {
		t.Errorf("explicit channel base missing from chip link:\n%s", got)
	}
}

// TestRenderPosterStyle asserts the cover-ratio style renders only when both
// dimensions are positive.
func TestRenderPosterStyle(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items:    []CardItem{{ID: 1, Name: "影片", CoverW: 2, CoverH: 3}},
	})
	if !strings.Contains(got, `style="aspect-ratio: 2 / 3; --k-cover-ratio: 2 / 3; height: auto;"`) {
		t.Errorf("poster cover-ratio style missing:\n%s", got)
	}

	got = render(t, ShowPage{SiteName: "看剧站", Items: []CardItem{{ID: 1, Name: "影片"}}})
	if strings.Contains(got, "aspect-ratio:") {
		t.Errorf("poster style must be absent without cover dimensions:\n%s", got)
	}
}

// TestRenderLockBadges asserts VIP/coins lock badges render only when their
// inputs are set (v11 list items never set them, so they default to absent).
func TestRenderLockBadges(t *testing.T) {
	got := render(t, ShowPage{
		SiteName: "看剧站",
		Items: []CardItem{
			{ID: 1, Name: "普通", TypeIsVipExclusive: true, VodPointsPlay: 500},
		},
	})
	if !strings.Contains(got, "k-lcard__lock--vip") {
		t.Errorf("VIP lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, "k-lcard__lock--coins") {
		t.Errorf("coins lock badge missing:\n%s", got)
	}
	if !strings.Contains(got, ">500<") {
		t.Errorf("coins price missing:\n%s", got)
	}

	got = render(t, ShowPage{SiteName: "看剧站", Items: []CardItem{{ID: 1, Name: "普通"}}})
	if strings.Contains(got, "k-lcard__lock") {
		t.Errorf("lock badges must be absent for plain v11 list items:\n%s", got)
	}
}

// failingWriter fails every Write so Render's error propagation (the slice's
// error state path) can be exercised directly.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestRenderErrorPropagation asserts the slice's error state: Render surfaces an
// I/O failure from the writer instead of silently swallowing it (the shared SSR
// handler maps that error to the 502 controlled error page). v11
// show.twig/list.twig has no template-level error state, so this is the whole of
// the slice's error handling — consistent with the kanju vod_index precedent.
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failingWriter{}, ShowPage{SiteName: "看剧站", Items: []CardItem{{ID: 1, Name: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate a writer failure")
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestShowPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and the resolved fallbacks, and that a legal
// response round-trips through the model unchanged.
func TestShowPageJSONContract(t *testing.T) {
	const wire = `{
	  "site_name":"看剧站",
	  "page_title":"全部影片",
	  "description":"示例描述",
	  "keywords":"电影,动作",
	  "canonical":"https://example.test/vod/show",
	  "robots":"index,follow",
	  "lang":"zh-Hans",
	  "alternates":[{"lang":"zh-Hans","href":"/vod/show"},{"lang":"en","href":"/en/vod/show"}],
	  "channel_base":"/vod/show",
	  "children":[{"id":1,"en":"movie","name":"电影"}],
	  "years":[2026,2025],
	  "items":[{"id":1,"name":"影片","year":2024,"area":"大陆"}],
	  "pagination":{"page":1,"per_page":20,"total":100,"total_pages":5},
	  "empty_text":"暂无内容"
	}`

	var p ShowPage
	if err := json.Unmarshal([]byte(wire), &p); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if p.SiteName != "看剧站" || p.PageTitle != "全部影片" || p.Lang != "zh-Hans" {
		t.Errorf("top-level fields not decoded: %+v", p)
	}
	if p.Description != "示例描述" || p.Keywords != "电影,动作" {
		t.Errorf("seo meta not decoded: %+v", p)
	}
	if len(p.Children) != 1 || p.Children[0].ID != 1 || p.Children[0].En != "movie" {
		t.Errorf("children not decoded: %+v", p.Children)
	}
	if !reflect.DeepEqual(p.Years, []int{2026, 2025}) {
		t.Errorf("years not decoded: %v", p.Years)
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

// TestShowPageTemplateName locks the lookup name: ParseFS names the template by
// its base name ("show.html"), which is the exact value the internal page API
// must return in page.Model.Template once the render embed glob includes
// templates/kanju/vod_show/*.html.
func TestShowPageTemplateName(t *testing.T) {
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
