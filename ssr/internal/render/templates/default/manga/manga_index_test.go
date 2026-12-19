package mangaindex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderMangaIndexNoJSFirstScreen locks the default theme 漫画频道首页
// document shell: a standalone HTML document whose title/canonical are served
// server-side, escaped, with no <script> dependency.
func TestRenderMangaIndexNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <漫画> "标题" & 详情`,
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/manga",
		Robots:      "index,follow",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}

	const escaped = "合成 &lt;漫画&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/manga"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="page-manga-channel"`) {
		t.Errorf("v11 page-manga-channel body class missing:\n%s", got)
	}
	if !strings.Contains(got, `id="manga_index_page"`) {
		t.Errorf("manga_index_page container id missing:\n%s", got)
	}
	if !strings.Contains(got, `class="manga-channel"`) {
		t.Errorf("manga-channel container class missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<漫画>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderMangaIndexTitleFallback asserts the v11 `漫画 - site.name` document
// title fallback and the bare fallback when both Title and SiteName are empty.
func TestRenderMangaIndexTitleFallback(t *testing.T) {
	withSite := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(withSite, "<title>漫画 - 默认站</title>") {
		t.Errorf("fallback title = %q, want %q", withSite, "漫画 - 默认站")
	}
	bare := render(t, Page{})
	if !strings.Contains(bare, "<title>漫画</title>") {
		t.Errorf("bare fallback title = %q, want %q", bare, "漫画")
	}
}

// TestRenderMangaIndexLangVariant locks the language-prefixed route
// (/:lang/manga): the <html lang> resolves through Lang → DefaultLang →
// zh-Hans, the data-lang-routed marker renders only when an active lang is
// present, the canonical is the language-prefixed URL and the hreflang
// alternates render with escaped hrefs — all without JavaScript.
func TestRenderMangaIndexLangVariant(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Lang:        "en",
		DefaultLang: "zh-Hans",
		Canonical:   "https://example.test/en/manga",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/manga"},
			{Lang: "en", Href: "https://example.test/en/manga"},
			{Lang: "ja", Href: "https://example.test/ja/manga?x=1&y=2"},
		},
	})

	if !strings.Contains(got, `<html lang="en" data-lang-routed="1">`) {
		t.Errorf("lang-prefixed <html lang> or data-lang-routed marker missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/en/manga"`) {
		t.Errorf("lang-prefixed canonical missing:\n%s", got)
	}
	for _, want := range []string{
		`<link rel="alternate" hreflang="zh-Hans" href="https://example.test/manga">`,
		`<link rel="alternate" hreflang="en" href="https://example.test/en/manga">`,
		`<link rel="alternate" hreflang="ja" href="https://example.test/ja/manga?x=1&amp;y=2">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("alternate missing:\n  want: %s\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("lang-prefixed first screen must not depend on JavaScript:\n%s", got)
	}

	// Default language (no Lang) falls back to DefaultLang and must not carry
	// the data-lang-routed marker.
	withDefault := render(t, Page{SiteName: "默认站", DefaultLang: "zh-Hans"})
	if !strings.Contains(withDefault, `<html lang="zh-Hans">`) {
		t.Errorf("DefaultLang fallback missing:\n%s", withDefault)
	}
	if strings.Contains(withDefault, `data-lang-routed`) {
		t.Errorf("data-lang-routed must be absent without an active lang:\n%s", withDefault)
	}
	bare := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(bare, `<html lang="zh-Hans">`) {
		t.Errorf("bare zh-Hans fallback missing:\n%s", bare)
	}
}

// TestRenderMangaIndexMosaicHero asserts the 推荐拼贴 mosaic hero renders the
// first six-card group with the v11 tall/md/sm shape mapping, the tall-card
// meta (name/tag/em) and escaping, without JavaScript.
func TestRenderMangaIndexMosaicHero(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "封面 <一> 号", URL: "/manga/1.html"}, ID: 1, Pic: "/pic/1.jpg", Remarks: "连载中", Author: "作者甲", Sub: "一段简介"},
			{Item: page.Item{Title: "二号", URL: "/manga/2.html"}, ID: 2, Pic: "/pic/2.jpg"},
			{Item: page.Item{Title: "三号", URL: "/manga/3.html"}, ID: 3},
			{Item: page.Item{Title: "四号", URL: "/manga/4.html"}, ID: 4, Pic: "/pic/4.jpg"},
			{Item: page.Item{Title: "五号", URL: "/manga/5.html"}, ID: 5},
			{Item: page.Item{Title: "六号", URL: "/manga/6.html"}, ID: 6},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic pb-manga-mosaic"`) {
		t.Errorf("mosaic section missing:\n%s", got)
	}
	if !strings.Contains(got, `data-component="manga_mosaic_hero"`) {
		t.Errorf("mosaic data-component missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__group is-focus" data-group="0"`) {
		t.Errorf("first mosaic group missing or not focused:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__card mc-mosaic__card--tall"`) {
		t.Errorf("tall card shape missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__card mc-mosaic__card--md"`) {
		t.Errorf("md card shape missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__card mc-mosaic__card--sm"`) {
		t.Errorf("sm card shape missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__stack"`) {
		t.Errorf("mosaic stack wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__slot"`) {
		t.Errorf("mosaic slot wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, "封面 &lt;一&gt; 号") {
		t.Errorf("escaped tall card name missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mc-mosaic__tag">连载中</span>`) {
		t.Errorf("tall card tag missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>一段简介</em>`) {
		t.Errorf("tall card em missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("raw tall card name markup was not escaped:\n%s", got)
	}
	// The mosaic renders exactly the first group (six cards), no JS carousel nav.
	if strings.Contains(got, `class="mc-mosaic__nav"`) || strings.Contains(got, `class="mc-mosaic__dots"`) {
		t.Errorf("JS carousel nav/dots must be absent from the no-JS first screen:\n%s", got)
	}
}

// TestRenderMangaIndexMosaicPartialGroup asserts a partial first group (fewer
// than six spotlight items) stays well-formed by closing the trailing stack.
func TestRenderMangaIndexMosaicPartialGroup(t *testing.T) {
	got := render(t, Page{
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "一", URL: "/manga/1.html"}},
			{Item: page.Item{Title: "二", URL: "/manga/2.html"}},
		},
	})
	if !strings.Contains(got, `class="mc-mosaic__group is-focus"`) {
		t.Errorf("mosaic group missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-mosaic__stack"`) {
		t.Errorf("stack wrapper missing:\n%s", got)
	}
	// A two-card group opens a stack at position 1 and must close it.
	if !strings.Contains(got, `class="mc-mosaic__card mc-mosaic__card--sm"`) {
		t.Errorf("sm card missing:\n%s", got)
	}
}

// TestRenderMangaIndexCatsAndExit asserts the category chip nav and the
// 进入分类筛选 exit link render server-side with real links and escaping.
func TestRenderMangaIndexCatsAndExit(t *testing.T) {
	withCats := render(t, Page{
		SiteName: "默认站",
		TypeItems: []TypeLink{
			{ID: 121, En: "rexue", Name: `热血 <漫画> & 格斗`, URL: "/type/rexue"},
			{ID: 122, En: "shaonian", Name: "少年", URL: "/type/shaonian"},
		},
	})
	if !strings.Contains(withCats, `class="manga-channel__cats"`) {
		t.Errorf("category nav missing:\n%s", withCats)
	}
	if !strings.Contains(withCats, `href="/type/rexue"`) || !strings.Contains(withCats, `href="/type/shaonian"`) {
		t.Errorf("category chip links missing:\n%s", withCats)
	}
	if !strings.Contains(withCats, "热血 &lt;漫画&gt; &amp; 格斗") {
		t.Errorf("escaped category name missing:\n%s", withCats)
	}
	if strings.Contains(withCats, `<漫画>`) {
		t.Errorf("raw category name markup was not escaped:\n%s", withCats)
	}
	if strings.Contains(withCats, `class="manga-channel__exit"`) {
		t.Errorf("exit link must not render when category chips are present:\n%s", withCats)
	}

	withExit := render(t, Page{
		SiteName: "默认站",
		TypeRoot: &TypeLink{ID: 12, En: "manhua", Name: "漫画", URL: "/type/manhua"},
		HotItems: []MangaItem{
			{Item: page.Item{Title: "热议", URL: "/manga/1.html"}},
		},
	})
	if strings.Contains(withExit, `class="manga-channel__cats"`) {
		t.Errorf("category nav must not render without type_items:\n%s", withExit)
	}
	if !strings.Contains(withExit, `class="manga-channel__exit"`) {
		t.Errorf("exit link missing:\n%s", withExit)
	}
	if !strings.Contains(withExit, `href="/type/manhua"`) {
		t.Errorf("exit link href missing:\n%s", withExit)
	}
	if !strings.Contains(withExit, "进入分类筛选") || !strings.Contains(withExit, "· 漫画") {
		t.Errorf("exit link text missing:\n%s", withExit)
	}
}

// TestRenderMangaIndexSpotlight asserts the 为你推荐 spotlight pick renders the
// first pick's name/tags/description/CTA server-side, the 暂无简介 fallback, and
// the inert thumbnail strip, all escaped and without JavaScript.
func TestRenderMangaIndexSpotlight(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "推荐 <一> 号", URL: "/manga/1.html"}, Pic: "/pic/1.jpg", Remarks: "完结", Author: "作者甲", Sub: "一段 <b>加粗</b> & 简介"},
			{Item: page.Item{Title: "推荐二号", URL: "/manga/2.html"}, Pic: "/pic/2.jpg", Remarks: "连载中"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `data-component="manga_home_spotlight"`) {
		t.Errorf("spotlight section missing:\n%s", got)
	}
	if !strings.Contains(got, "为你推荐") || !strings.Contains(got, "Pick 你的最爱") {
		t.Errorf("spotlight heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-spot__name" data-spot-name`) {
		t.Errorf("spotlight name missing:\n%s", got)
	}
	if !strings.Contains(got, "推荐 &lt;一&gt; 号") {
		t.Errorf("escaped spotlight name missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>完结</span>`) || !strings.Contains(got, `<span>作者甲</span>`) {
		t.Errorf("spotlight tags missing:\n%s", got)
	}
	if !strings.Contains(got, "一段 加粗 &amp; 简介") {
		t.Errorf("stripped+escaped spotlight description missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-spot__cta"`) || !strings.Contains(got, "立即阅读") {
		t.Errorf("spotlight CTA missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-spot__thumbs"`) {
		t.Errorf("spotlight thumb strip missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("raw spotlight name markup was not escaped:\n%s", got)
	}
}

// TestRenderMangaIndexSpotlightNoDescription asserts the 暂无简介 fallback when
// the pick has no description.
func TestRenderMangaIndexSpotlightNoDescription(t *testing.T) {
	got := render(t, Page{
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "无简介", URL: "/manga/1.html"}},
		},
	})
	if !strings.Contains(got, `<span>暂无简介</span>`) {
		t.Errorf("暂无简介 fallback missing:\n%s", got)
	}
	// A single pick renders no thumbnail strip.
	if strings.Contains(got, `class="mc-spot__thumbs"`) {
		t.Errorf("thumb strip must not render for a single pick:\n%s", got)
	}
}

// TestRenderMangaIndexRows asserts the 全网热议 and 最近更新 rows render the
// mc-row cards with cover, remarks badge, escaped name and the author→更新中
// subtitle fallback, without JavaScript.
func TestRenderMangaIndexRows(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		HotItems: []MangaItem{
			{Item: page.Item{Title: "热议 <一>", URL: "/manga/1.html"}, Pic: "/pic/1.jpg", Remarks: "完结", Author: "作者甲"},
			{Item: page.Item{Title: "热议二", URL: "/manga/2.html"}},
		},
		LatestItems: []MangaItem{
			{Item: page.Item{Title: "最新 <一>", URL: "/manga/3.html"}, Pic: "/pic/3.jpg", Remarks: "连载中", Author: "作者乙"},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "全网热议") || !strings.Contains(got, "恭喜你发现宝藏") {
		t.Errorf("hot row heading missing:\n%s", got)
	}
	if !strings.Contains(got, "最近更新") || !strings.Contains(got, "追更不间断") {
		t.Errorf("latest row heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-row"`) {
		t.Errorf("mc-row missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-row__item"`) {
		t.Errorf("mc-row item missing:\n%s", got)
	}
	if !strings.Contains(got, "热议 &lt;一&gt;") || !strings.Contains(got, "最新 &lt;一&gt;") {
		t.Errorf("escaped row name missing:\n%s", got)
	}
	if !strings.Contains(got, `<i>完结</i>`) || !strings.Contains(got, `<i>连载中</i>`) {
		t.Errorf("row remarks badge missing:\n%s", got)
	}
	if !strings.Contains(got, "<em>作者甲</em>") || !strings.Contains(got, "<em>作者乙</em>") {
		t.Errorf("row author subtitle missing:\n%s", got)
	}
	if !strings.Contains(got, "<em>更新中</em>") {
		t.Errorf("row 更新中 fallback subtitle missing:\n%s", got)
	}
	if strings.Contains(got, "<一>") {
		t.Errorf("raw row name markup was not escaped:\n%s", got)
	}
}

// TestRenderMangaIndexRank asserts the 热门排行 rank renders an ordered list of
// the top six hot items with 1-based rank numbers, cover, escaped name and the
// remarks→author→漫画 meta fallback, without JavaScript.
func TestRenderMangaIndexRank(t *testing.T) {
	items := []MangaItem{
		{Item: page.Item{Title: "排行1", URL: "/manga/1.html"}, Remarks: "完结"},
		{Item: page.Item{Title: "排行2", URL: "/manga/2.html"}, Author: "作者甲"},
		{Item: page.Item{Title: "排行3", URL: "/manga/3.html"}}, // no remarks/author -> falls back to 漫画.
		{Item: page.Item{Title: "排行4", URL: "/manga/4.html"}},
		{Item: page.Item{Title: "排行5", URL: "/manga/5.html"}},
		{Item: page.Item{Title: "排行6", URL: "/manga/6.html"}},
		{Item: page.Item{Title: "排行7", URL: "/manga/7.html"}},
		{Item: page.Item{Title: "排行8", URL: "/manga/8.html"}},
	}

	got := render(t, Page{SiteName: "默认站", HotItems: items})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, "热门排行") || !strings.Contains(got, "本周人气精选") {
		t.Errorf("rank heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-sec mc-sec--rank"`) {
		t.Errorf("rank section missing:\n%s", got)
	}
	if !strings.Contains(got, `id="manga-channel-hot"`) {
		t.Errorf("rank anchor id missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mc-rank"`) {
		t.Errorf("rank list missing:\n%s", got)
	}
	if !strings.Contains(got, `data-rank="1"`) || !strings.Contains(got, `data-rank="6"`) {
		t.Errorf("1-based rank data attributes missing:\n%s", got)
	}
	// The rank renders only the top six (eight hot items supplied).
	if strings.Contains(got, `data-rank="7"`) {
		t.Errorf("rank must render only the top six items:\n%s", got)
	}
	if !strings.Contains(got, "<em class=\"mc-rank__meta\">完结</em>") {
		t.Errorf("rank remarks meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<em class=\"mc-rank__meta\">作者甲</em>") {
		t.Errorf("rank author meta missing:\n%s", got)
	}
	if !strings.Contains(got, "<em class=\"mc-rank__meta\">漫画</em>") {
		t.Errorf("rank 漫画 fallback meta missing:\n%s", got)
	}
}

// TestRenderMangaIndexEmptyState asserts the server-rendered empty placeholder
// appears when the channel has no spotlight, no hot and no latest items, and
// every list section is absent, with no JavaScript dependency.
func TestRenderMangaIndexEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if !strings.Contains(got, `<div class="manga-channel__empty"><span>暂无漫画，请稍后再来</span></div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="mc-mosaic"`) {
		t.Errorf("mosaic hero must be absent without spotlight items:\n%s", got)
	}
	if strings.Contains(got, `class="mc-sec"`) {
		t.Errorf("no list sections must render without items:\n%s", got)
	}
	if strings.Contains(got, `class="mc-row__item"`) || strings.Contains(got, `class="mc-rank__card"`) {
		t.Errorf("no item rows must render:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMangaIndexPartialState asserts the empty placeholder does not render
// when some (but not all) lists are present, and the rank section is absent
// when there are no hot items.
func TestRenderMangaIndexPartialState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		LatestItems: []MangaItem{
			{Item: page.Item{Title: "只有最新", URL: "/manga/1.html"}},
		},
	})

	if strings.Contains(got, `class="manga-channel__empty"`) {
		t.Errorf("empty placeholder must not render when latest items exist:\n%s", got)
	}
	if strings.Contains(got, `class="mc-sec--rank"`) {
		t.Errorf("rank section must be absent without hot items:\n%s", got)
	}
	if !strings.Contains(got, "最近更新") {
		t.Errorf("latest row missing:\n%s", got)
	}
}

// TestRenderMangaIndexLinkEscaping asserts URLs are context-escaped and unsafe
// schemes are neutralized by html/template (never emitted as javascript:).
func TestRenderMangaIndexLinkEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/manga?a=1&b=2",
		TypeRoot:  &TypeLink{ID: 12, En: "manhua", Name: "漫画", URL: "/type/manhua?x=1&y=2"},
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "危险协议", URL: "javascript:alert(1)"}, Pic: "javascript:alert(1)", Sub: `<img src=x onerror=alert(1)>`},
		},
		HotItems: []MangaItem{
			{Item: page.Item{Title: "危险项", URL: "/manga/1.html?x=1&y=2"}, Pic: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/manga?a=1&amp;b=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/type/manhua?x=1&amp;y=2"`) {
		t.Errorf("ampersand in type_root href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/1.html?x=1&amp;y=2"`) {
		t.Errorf("ampersand in item href not escaped:\n%s", got)
	}
	// Navigable (href) and executable (CSS url) contexts must never carry the
	// unsafe scheme; html/template neutralizes them to #ZgotmplZ. Data
	// attributes are inert metadata (html-escaped, not URL-sanitized) matching
	// v11's raw data-current/data-img/data-href output.
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("unsafe URL scheme emitted in href:\n%s", got)
	}
	if strings.Contains(got, `url('javascript:`) {
		t.Errorf("unsafe URL scheme emitted in CSS url():\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// The striptags filter must drop the injected <img> markup from the blurb.
	if strings.Contains(got, "<img") || strings.Contains(got, "onerror") {
		t.Errorf("injected markup in blurb was not stripped:\n%s", got)
	}
}

// TestRenderMangaIndexTemplateName locks the lookup name: ParseFS names the
// template by its base name ("manga_index.html"), the name the shared renderer
// must dispatch to once the embed glob includes templates/default/manga/*.
func TestRenderMangaIndexTemplateName(t *testing.T) {
	if indexTmpl.Name() != "manga_index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "manga_index.html")
	}
	if indexTmpl.Lookup("manga_index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "manga_index.html")
	}
}

// TestMangaItemReusesPageItem locks the model reuse requirement: the manga item
// embeds the shared page.Item so its Title/URL semantics (and wire field names)
// come from the existing shared model rather than a parallel copy.
func TestMangaItemReusesPageItem(t *testing.T) {
	it := MangaItem{
		Item:    page.Item{Title: "标题", URL: "/manga/1.html"},
		ID:      1,
		Pic:     "/pic/1.jpg",
		Remarks: "完结",
		Author:  "作者甲",
		Sub:     "简介",
	}

	if it.Title != "标题" || it.URL != "/manga/1.html" {
		t.Errorf("promoted page.Item Title/URL not visible: %+v", it)
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"title":"标题","url":"/manga/1.html","id":1,"pic":"/pic/1.jpg","remarks":"完结","author":"作者甲","sub":"简介"}`
	if string(b) != want {
		t.Errorf("embedded page.Item must flatten to title/url:\n got: %s\nwant: %s", b, want)
	}
}

// TestMangaItemHelpers locks the v11 display-text fallback chains.
func TestMangaItemHelpers(t *testing.T) {
	rowMeta := []struct {
		name string
		item MangaItem
		want string
	}{
		{"author", MangaItem{Author: "作者甲"}, "作者甲"},
		{"fallback", MangaItem{}, "更新中"},
	}
	for _, tc := range rowMeta {
		if got := tc.item.RowMeta(); got != tc.want {
			t.Errorf("RowMeta(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	rankMeta := []struct {
		name string
		item MangaItem
		want string
	}{
		{"remarks", MangaItem{Remarks: "完结", Author: "作者甲"}, "完结"},
		{"author", MangaItem{Author: "作者甲"}, "作者甲"},
		{"fallback", MangaItem{}, "漫画"},
	}
	for _, tc := range rankMeta {
		if got := tc.item.RankMeta(); got != tc.want {
			t.Errorf("RankMeta(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	tag := []struct {
		name string
		item MangaItem
		want string
	}{
		{"remarks", MangaItem{Remarks: "完结", Author: "作者甲"}, "完结"},
		{"author", MangaItem{Author: "作者甲"}, "作者甲"},
		{"empty", MangaItem{}, ""},
	}
	for _, tc := range tag {
		if got := tc.item.Tag(); got != tc.want {
			t.Errorf("Tag(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMangaItemMosaicMeta locks the v11 mosaic tall-card <em> rule:
// sub|striptags|slice(0,36) with … when longer, else author when both author
// and remarks are set.
func TestMangaItemMosaicMeta(t *testing.T) {
	long := strings.Repeat("长", 40)
	cases := []struct {
		name string
		item MangaItem
		want string
	}{
		{"sub", MangaItem{Sub: "简介 <b>文字</b>"}, "简介 文字"},
		{"sub-long", MangaItem{Sub: long}, strings.Repeat("长", 36) + "…"},
		{"author-and-remarks", MangaItem{Author: "作者甲", Remarks: "完结"}, "作者甲"},
		{"author-only", MangaItem{Author: "作者甲"}, ""},
		{"empty", MangaItem{}, ""},
	}
	for _, tc := range cases {
		if got := tc.item.MosaicMeta(); got != tc.want {
			t.Errorf("MosaicMeta(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMangaItemBlurb locks the v11 spotlight description rule:
// sub|striptags|trim|slice(0,72) with … when longer.
func TestMangaItemBlurb(t *testing.T) {
	long := strings.Repeat("漫", 80)
	cases := []struct {
		name string
		item MangaItem
		want string
	}{
		{"trim", MangaItem{Sub: "  简介 <b>文字</b>  "}, "简介 文字"},
		{"long", MangaItem{Sub: long}, strings.Repeat("漫", 72) + "…"},
		{"empty", MangaItem{}, ""},
		{"whitespace-only", MangaItem{Sub: "   "}, ""},
	}
	for _, tc := range cases {
		if got := tc.item.Blurb(); got != tc.want {
			t.Errorf("Blurb(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMosaicCardsShapes locks the mosaic shape mapping and the trailing-stack
// close for partial groups.
func TestMosaicCardsShapes(t *testing.T) {
	p := Page{SpotlightItems: []MangaItem{
		{}, {}, {}, {}, {}, {},
	}}
	cards := p.MosaicCards()
	wantShapes := []string{"tall", "sm", "sm", "md", "sm", "sm"}
	if len(cards) != 6 {
		t.Fatalf("MosaicCards() len = %d, want 6", len(cards))
	}
	for i, c := range cards {
		if c.Shape != wantShapes[i] || c.Pos != i {
			t.Errorf("cards[%d] = {Pos:%d Shape:%q}, want {Pos:%d Shape:%q}", i, c.Pos, c.Shape, i, wantShapes[i])
		}
	}
	if p.MosaicTrailingClose() {
		t.Errorf("full six-card group must not need a trailing close")
	}

	two := Page{SpotlightItems: []MangaItem{{}, {}}}
	if !two.MosaicTrailingClose() {
		t.Errorf("two-card group (ends at pos 1) must close the trailing stack")
	}
	five := Page{SpotlightItems: []MangaItem{{}, {}, {}, {}, {}}}
	if !five.MosaicTrailingClose() {
		t.Errorf("five-card group (ends at pos 4) must close the trailing stack")
	}
	three := Page{SpotlightItems: []MangaItem{{}, {}, {}}}
	if three.MosaicTrailingClose() {
		t.Errorf("three-card group (ends at pos 2) must not need a trailing close")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the manga channel must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "漫画 - 默认站",
		Keywords:    "漫画,热血",
		Description: "示例描述",
		Canonical:   "https://example.test/manga",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/manga"},
			{Lang: "en", Href: "https://example.test/en/manga"},
		},
		TypeRoot:  &TypeLink{ID: 12, En: "manhua", Name: "漫画", URL: "/type/manhua"},
		TypeItems: []TypeLink{{ID: 121, En: "rexue", Name: "热血", URL: "/type/rexue"}},
		SpotlightItems: []MangaItem{
			{Item: page.Item{Title: "推荐", URL: "/manga/1.html"}, ID: 1, Pic: "/pic/1.jpg", Remarks: "完结", Author: "作者甲", Sub: "简介"},
		},
		HotItems:    []MangaItem{{Item: page.Item{Title: "热议", URL: "/manga/2.html"}, ID: 2}},
		LatestItems: []MangaItem{{Item: page.Item{Title: "最新", URL: "/manga/3.html"}, ID: 3}},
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
