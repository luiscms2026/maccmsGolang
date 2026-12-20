package artindex

import (
	"encoding/json"
	"reflect"
	"strconv"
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

// sampleCard returns a fully-populated novel card for positive-render tests.
func sampleCard() Card {
	return Card{
		ID:            1,
		Name:          "斗破苍穹",
		URL:           "/art/1.html",
		Pic:           "https://img.example.test/cover.jpg",
		Remarks:       "连载中",
		LatestChapter: "第一千二百三十四章 大结局",
		Meta:          "玄幻",
		ShowMeta:      true,
	}
}

// TestRenderNoJSFirstScreen asserts the channel home is a standalone HTML
// document whose title, SEO metadata and all three rails render server-side
// without any <script> dependency, and that the v11 page_css stylesheet is
// emitted in the head and on the page wrapper.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		ArtName:     `合成 <小说> "频道" & 首页`,
		Description: "合成描述",
		Keywords:    "小说,漫画,频道",
		Canonical:   "https://example.test/art",
		Robots:      "index,follow",
		Latest:      []Card{sampleCard()},
		Hot:         []Card{{ID: 2, Name: "凡人修仙传", Remarks: "完结", LatestChapter: "第两千章 终章"}},
		Types:       []TypeSection{{ID: 7, En: "xuanhuan", Name: "玄幻", Items: []Card{{ID: 3, Name: "完美世界", ShowMeta: true, Meta: "玄幻"}}}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;小说&gt; &#34;频道&#34; &amp; 首页 - 噜噜视频"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="小说,漫画,频道">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/art"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-sec-latest" class="vv-section-layout__title">最近更新</h2>`) {
		t.Errorf("latest section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-sec-hot" class="vv-section-layout__title">热门小说</h2>`) {
		t.Errorf("hot section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-sec-type-7" class="vv-section-layout__title">玄幻</h2>`) {
		t.Errorf("type section title missing:\n%s", got)
	}
}

// TestRenderNovelCSS asserts the v11 art/index.twig page_css block and
// data-k-novel-css attribute both carry the lulu-novels.css asset URL with the
// index-specific version string (v=1795200200).
func TestRenderNovelCSS(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	const css = "/theme/lulu/asset/css/lulu-novels.css?v=1795200200"
	if !strings.Contains(got, `<link rel="stylesheet" href="`+css+`">`) {
		t.Errorf("page_css stylesheet link missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `data-k-novel-css="`+css+`"`) {
		t.Errorf("data-k-novel-css wrapper attribute missing or wrong:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields (name, remarks, chapter, meta)
// and hrefs are escaped, and unsafe URL schemes are neutralized by
// html/template's contextual filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Latest: []Card{{
			ID:            1,
			Name:          "危险 <b>书名</b> & 续集",
			Remarks:       `连载 <em>中</em>`,
			LatestChapter: `第1章 <script>alert(1)</script>`,
			Meta:          `分类 & "标签"`,
			ShowMeta:      true,
		}},
		Hot: []Card{{
			Name: "协议书名",
			URL:  "javascript:alert(1)",
		}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// The card <strong> and the <img alt> are two distinct escaping contexts;
	// assert each one independently so a raw-HTML bypass in either position is
	// caught (a bare substring match would pass if only the alt was escaped).
	if !strings.Contains(got, "<strong>危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集</strong>") {
		t.Errorf("escaped card name missing from <strong>:\n%s", got)
	}
	if strings.Contains(got, "<strong>危险 <b>书名</b>") {
		t.Errorf("raw card name markup was not escaped in <strong>:\n%s", got)
	}
	if !strings.Contains(got, `alt="危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集"`) {
		t.Errorf("escaped img alt missing:\n%s", got)
	}
	if !strings.Contains(got, "连载 &lt;em&gt;中&lt;/em&gt;") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
	if !strings.Contains(got, "第1章 &lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped chapter missing:\n%s", got)
	}
	if !strings.Contains(got, "分类 &amp; &#34;标签&#34;") {
		t.Errorf("escaped meta missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderEmptyStates asserts each rail renders its own server-side empty
// placeholder when its list is empty, and no card grid leaks.
func TestRenderEmptyStates(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<strong>暂无最近更新</strong>`) {
		t.Errorf("latest empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "采集小说后将显示在这里。") {
		t.Errorf("latest empty hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无热门小说</strong>`) {
		t.Errorf("hot empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "稍后再来看看。") {
		t.Errorf("hot empty hint missing:\n%s", got)
	}
	if strings.Contains(got, "novel-page__card-grid") {
		t.Errorf("empty page must not render a card grid:\n%s", got)
	}
	if strings.Contains(got, "novel-card") {
		t.Errorf("empty page must not render a novel card:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderTypeEmptyState asserts a category rail with no items renders its
// own empty placeholder, while other rails may be populated.
func TestRenderTypeEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Types:    []TypeSection{{ID: 9, En: "kong", Name: "空分类"}},
	})

	if !strings.Contains(got, `<h2 id="novel-sec-type-9" class="vv-section-layout__title">空分类</h2>`) {
		t.Errorf("type section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无作品</strong>`) {
		t.Errorf("type empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "该分类下还没有小说。") {
		t.Errorf("type empty hint missing:\n%s", got)
	}
}

// TestRenderCardLayoutIndexAndLoading asserts the v11 art/index.twig card
// wrapper attributes: every card carries a 0-based data-layout-index, the
// latest rail loads the first 8 cards eagerly and the rest lazily, and the hot
// and type rails always load lazily.
func TestRenderCardLayoutIndexAndLoading(t *testing.T) {
	latest := make([]Card, 10)
	for i := range latest {
		latest[i] = Card{ID: int64(i + 1), Name: "书" + strconv.Itoa(i)}
	}
	got := render(t, Page{
		SiteName: "噜噜视频",
		Latest:   latest,
		Hot:      []Card{{ID: 100, Name: "热门"}},
		Types:    []TypeSection{{ID: 7, En: "xuanhuan", Name: "玄幻", Items: []Card{{ID: 200, Name: "类型书"}}}},
	})

	// data-layout-index is 0-based (v11 loop.index0).
	if !strings.Contains(got, `data-layout-index="0"`) {
		t.Errorf("first card data-layout-index=0 missing:\n%s", got)
	}
	if !strings.Contains(got, `data-layout-index="9"`) {
		t.Errorf("tenth card data-layout-index=9 missing:\n%s", got)
	}

	// Latest rail: first 8 eager, the 9th/10th lazy.
	if n := strings.Count(got, `loading="eager"`); n != 8 {
		t.Errorf("latest rail eager cards = %d, want 8:\n%s", n, got)
	}
	if n := strings.Count(got, `loading="lazy"`); n != 2+1+1 {
		t.Errorf("lazy cards = %d, want 4 (2 latest tail + 1 hot + 1 type):\n%s", n, got)
	}

	// The hot rail and type rail cards must be lazy, not eager: their hrefs
	// derive from their ids (/art/100.html and /art/200.html).
	if !strings.Contains(got, `<img class="vv-image__element" src="`+placeholderArt+`" alt="热门" loading="lazy"`) {
		t.Errorf("hot rail card must load lazily:\n%s", got)
	}
	if !strings.Contains(got, `<img class="vv-image__element" src="`+placeholderArt+`" alt="类型书" loading="lazy"`) {
		t.Errorf("type rail card must load lazily:\n%s", got)
	}
}

// TestCardLinkDerivation locks the v11 _novel_card.twig link derivation: a
// resolved URL wins; otherwise an id links to url_art(id) (/art/{id}.html); a
// card with neither URL nor id falls back to "#".
func TestCardLinkDerivation(t *testing.T) {
	t.Run("url-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 9, Name: "甲", URL: "/pre/art-9.html"}}})
		if !strings.Contains(got, `href="/pre/art-9.html"`) {
			t.Errorf("resolved URL must win over id:\n%s", got)
		}
		if strings.Contains(got, `href="/art/9.html"`) {
			t.Errorf("id derivation must not override a resolved URL:\n%s", got)
		}
	})

	t.Run("id-derives-art", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 5, Name: "电影"}}})
		if !strings.Contains(got, `href="/art/5.html"`) {
			t.Errorf("id must derive /art/{id}.html:\n%s", got)
		}
	})

	t.Run("no-id-no-url-hash", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{Name: "无链接"}}})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("card without URL or id must fall back to href=#:\n%s", got)
		}
	})
}

// TestCardCoverSrc locks the cover resolution: pic_thumb wins over pic, a "no
// pic" sentinel falls back to the novel-cover placeholder, and the placeholder
// is never empty.
func TestCardCoverSrc(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{
		{ID: 1, Name: "缩略图", PicThumb: "https://img.example.test/thumb.jpg", Pic: "https://img.example.test/full.jpg"},
		{ID: 2, Name: "仅原图", Pic: "https://img.example.test/only.jpg"},
		{ID: 3, Name: "无图"},
		{ID: 4, Name: "占位哨兵", Pic: "[db:picture]"},
	}})

	if !strings.Contains(got, `src="https://img.example.test/thumb.jpg"`) {
		t.Errorf("pic_thumb must win over pic:\n%s", got)
	}
	if !strings.Contains(got, `src="https://img.example.test/only.jpg"`) {
		t.Errorf("pic must be used when pic_thumb is empty:\n%s", got)
	}
	if n := strings.Count(got, `src="/theme/lulu/asset/images/placeholder/novel-cover.svg"`); n != 2 {
		t.Errorf("no-pic and [db: sentinel must both use the placeholder, got %d occurrences:\n%s", n, got)
	}
}

// TestCardDisplayName locks the name fallback: a non-empty name renders as-is,
// an empty name renders "未命名小说".
func TestCardDisplayName(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 1, Name: "有名"}, {ID: 2, Name: ""}}})

	if !strings.Contains(got, `<strong>有名</strong>`) {
		t.Errorf("named card <strong> missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>未命名小说</strong>`) {
		t.Errorf("unnamed card must render 未命名小说:\n%s", got)
	}
}

// TestCardMetaRenderOption locks show_meta: the meta line renders only when
// ShowMeta is set (v11 category rails) and stays absent for the latest/hot
// rails even when a Meta value is present.
func TestCardMetaRenderOption(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Latest:   []Card{{ID: 1, Name: "最新", Meta: "隐藏的分类", ShowMeta: false}},
		Hot:      []Card{{ID: 2, Name: "热门", Meta: "隐藏的分类", ShowMeta: false}},
		Types:    []TypeSection{{ID: 3, En: "t", Name: "类型", Items: []Card{{ID: 4, Name: "类型作品", Meta: "玄幻", ShowMeta: true}}}},
	})

	if n := strings.Count(got, `class="novel-card__meta"`); n != 1 {
		t.Errorf("meta line rendered %d times, want 1 (only the category rail):\n%s", n, got)
	}
	if !strings.Contains(got, `<p class="novel-card__meta"><span>玄幻</span></p>`) {
		t.Errorf("category-rail meta line missing:\n%s", got)
	}
}

// TestCardOptionalLines asserts remarks/latest-chapter/meta render only when
// present, matching the v11 _novel_card.twig guards.
func TestCardOptionalLines(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{
		{ID: 1, Name: "全字段", Remarks: "完结", LatestChapter: "终章", Meta: "分类", ShowMeta: true},
		{ID: 2, Name: "无字段"},
	}})

	if !strings.Contains(got, `<span class="novel-card__status">完结</span>`) {
		t.Errorf("remarks status missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__chapter">终章</p>`) {
		t.Errorf("latest chapter line missing:\n%s", got)
	}
	if n := strings.Count(got, `class="novel-card__status"`); n != 1 {
		t.Errorf("status rendered %d times, want 1 (only when present):\n%s", n, got)
	}
	if n := strings.Count(got, `class="novel-card__chapter"`); n != 1 {
		t.Errorf("chapter rendered %d times, want 1 (only when present):\n%s", n, got)
	}
}

// TestTypeMoreHref locks the category "更多" derivation (v11 art/index.twig):
// pre-resolved wins, then url_type({en}), then /art/show?tid={id}.
func TestTypeMoreHref(t *testing.T) {
	t.Run("resolved-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 1, En: "x", Name: "甲", MoreHref: "/pre/type-x.html"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/pre/type-x.html">更多</a>`) {
			t.Errorf("resolved MoreHref must win:\n%s", got)
		}
	})

	t.Run("en-derives-type", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 1, En: "xuanhuan", Name: "玄幻"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/type/xuanhuan.html">更多</a>`) {
			t.Errorf("en must derive /type/{en}.html:\n%s", got)
		}
	})

	t.Run("id-derives-art-show", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 9, Name: "无别名"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/art/show?tid=9">更多</a>`) {
			t.Errorf("id must derive /art/show?tid={id}:\n%s", got)
		}
	})
}

// TestHotMoreHref locks the hot rail "更多" link (v11 /art/show?order=hits_week).
func TestHotMoreHref(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Hot: []Card{{ID: 1, Name: "热门"}}})

	if !strings.Contains(got, `<a class="novel-page__more" href="/art/show?order=hits_week">更多</a>`) {
		t.Errorf("hot rail 更多 link missing or wrong:\n%s", got)
	}
}

// TestRenderLiveTabbarSwitch locks the 直播 tabbar switch (issue #2322): the
// entry appears when enabled (explicitly or by default) and disappears when
// disabled.
func TestRenderLiveTabbarSwitch(t *testing.T) {
	const liveHref = `href="/live" data-k-nav="live"`

	t.Run("default-nil-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, liveHref) {
			t.Errorf("default (nil) LiveEnabled must show the live tabbar entry:\n%s", got)
		}
		if !strings.Contains(got, "k-tabbar--live") {
			t.Errorf("default (nil) LiveEnabled must mark the tabbar k-tabbar--live:\n%s", got)
		}
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", LiveEnabled: LiveOff()})
		if strings.Contains(got, liveHref) {
			t.Errorf("LiveEnabled=false must hide the live tabbar entry:\n%s", got)
		}
		if strings.Contains(got, "直播") {
			t.Errorf("LiveEnabled=false must not render the 直播 label:\n%s", got)
		}
		if strings.Contains(got, "k-tabbar--live") {
			t.Errorf("LiveEnabled=false must not mark the tabbar k-tabbar--live:\n%s", got)
		}
	})
}

// TestRenderTabbarActive locks the v11 tab_active='novels' state: the 小说/漫画
// tab is marked is-active + aria-current, and the tabbar carries the five v11
// labels with their data-k-nav keys and icon spans.
func TestRenderTabbarActive(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<a href="/art" data-k-nav="novels" aria-current="page" class="is-active">`) {
		t.Errorf("novels tab must be active (v11 tab_active='novels'):\n%s", got)
	}
	for _, tab := range []string{"首页", "直播", "短视频", "AI", "小说/漫画"} {
		if !strings.Contains(got, tab) {
			t.Errorf("tabbar label %q missing:\n%s", tab, got)
		}
	}
	for _, key := range []string{`data-k-nav="home"`, `data-k-nav="live"`, `data-k-nav="shorts"`, `data-k-nav="ai"`, `data-k-nav="novels"`} {
		if !strings.Contains(got, key) {
			t.Errorf("tabbar %s missing:\n%s", key, got)
		}
	}
	if n := strings.Count(got, `class="k-tabbar__icon"`); n != 5 {
		t.Errorf("tabbar icon spans: got %d, want 5:\n%s", n, got)
	}
}

// TestRenderMetadata asserts the v11 base.twig document-shell metadata
// (referrer, theme-color, favicon, hreflang alternates) renders.
func TestRenderMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Favicon:  "/theme/lulu/asset/logo.png",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art"},
			{Lang: "en", Href: "/en/art"},
		},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" href="/theme/lulu/asset/logo.png">`) {
		t.Errorf("favicon link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art">`) {
		t.Errorf("alternate en missing:\n%s", got)
	}
}

// TestDocTitle locks the <title> composition rule (v11
// "{_an|page_title} - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"art-name", Page{ArtName: "小说专区", SiteName: "噜噜视频"}, "小说专区 - 噜噜视频"},
		{"page-title-fallback", Page{SiteName: "噜噜视频"}, "文章 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{ArtName: "小说专区"}, "小说专区 - "},
		{"no-art-name-no-site", Page{}, "文章 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu article channel home, including the v11 art list-item field
// names (id/name/pic/pic_thumb/remarks/latest_chapter) one-for-one.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "噜噜视频",
		ArtName:   "文章",
		PageTitle: "文章",
		Canonical: "https://example.test/art",
		Lang:      "zh-Hans",
		Latest: []Card{
			{ID: 1, Name: "第一本", URL: "/art/1.html", Pic: "https://img.example.test/1.jpg", PicThumb: "https://img.example.test/1t.jpg", Remarks: "连载中", LatestChapter: "第1章"},
		},
		Hot:   []Card{{ID: 2, Name: "第二本", URL: "/art/2.html"}},
		Types: []TypeSection{{ID: 7, En: "xuanhuan", Name: "玄幻", MoreHref: "/type/xuanhuan.html", Items: []Card{{ID: 3, Name: "第三本", Meta: "玄幻", ShowMeta: true}}}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"art_name":"文章"`,
		`"page_title":"文章"`,
		`"id":1`,
		`"name":"第一本"`,
		`"url":"/art/1.html"`,
		`"pic":"https://img.example.test/1.jpg"`,
		`"pic_thumb":"https://img.example.test/1t.jpg"`,
		`"remarks":"连载中"`,
		`"latest_chapter":"第1章"`,
		`"id":7`,
		`"en":"xuanhuan"`,
		`"more_href":"/type/xuanhuan.html"`,
		`"meta":"玄幻"`,
		`"show_meta":true`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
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

// TestPageJSONLiveDefaultOmitted locks the default: an unset live switch is
// omitted from the wire, decodes to nil, and still resolves to "shown".
func TestPageJSONLiveDefaultOmitted(t *testing.T) {
	p := Page{SiteName: "噜噜视频"}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "live_enabled") {
		t.Errorf("nil LiveEnabled must be omitted, got: %s", b)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.LiveEnabled != nil {
		t.Errorf("unmarshaled live_enabled should be nil, got %v", back.LiveEnabled)
	}
	if !back.LiveShown() {
		t.Errorf("default (nil) LiveEnabled must show the live entry")
	}
}

// TestRenderTypeNameDefaultsEmpty asserts a category with an empty name still
// renders the section (with an empty <h2>), matching v11's unfiltered
// t.name defaulting to empty — the page API is expected to always supply a
// name.
func TestRenderTypeNameDefaultsEmpty(t *testing.T) {
	sec := TypeSection{ID: 5, Items: []Card{{ID: 6, Name: "作品", ShowMeta: true}}}
	got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{sec}})

	if !strings.Contains(got, `<h2 id="novel-sec-type-5" class="vv-section-layout__title"></h2>`) {
		t.Errorf("empty type name must render an empty title (not be dropped):\n%s", got)
	}
}
