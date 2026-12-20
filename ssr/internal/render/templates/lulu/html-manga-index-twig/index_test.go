package mangaindex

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

// sampleCard returns a fully-populated manga card for positive-render tests.
func sampleCard() Card {
	return Card{
		ID:            1,
		Name:          "海贼王",
		URL:           "/manga/1.html",
		Pic:           "https://img.example.test/cover.jpg",
		Remarks:       "连载中",
		LatestChapter: "第 1088 话",
		Meta:          "热血",
		ShowMeta:      true,
	}
}

// TestRenderNoJSFirstScreen asserts the channel home is a standalone HTML
// document whose title, SEO metadata and all three rails render server-side
// without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Title:       `合成 <漫画> "频道" & 首页`,
		Description: "合成描述",
		Keywords:    "漫画,小说,频道",
		Canonical:   "https://example.test/manga",
		Robots:      "index,follow",
		Latest:      []Card{sampleCard()},
		Hot:         []Card{{ID: 2, Name: "火影忍者", Remarks: "完结", LatestChapter: "第 700 话"}},
		Types:       []TypeSection{{ID: 7, En: "rexue", Name: "热血", Items: []Card{{ID: 3, Name: "进击的巨人", ShowMeta: true, Meta: "热血"}}}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;漫画&gt; &#34;频道&#34; &amp; 首页"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="漫画,小说,频道">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/manga"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="manga-sec-latest" class="vv-section-layout__title">最近更新</h2>`) {
		t.Errorf("latest section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="manga-sec-hot" class="vv-section-layout__title">热门漫画</h2>`) {
		t.Errorf("hot section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="manga-sec-type-7" class="vv-section-layout__title">热血</h2>`) {
		t.Errorf("type section title missing:\n%s", got)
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
			LatestChapter: `第1话 <script>alert(1)</script>`,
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
	if !strings.Contains(got, "危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集") {
		t.Errorf("escaped card name missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集"`) {
		t.Errorf("escaped img alt missing:\n%s", got)
	}
	if !strings.Contains(got, "连载 &lt;em&gt;中&lt;/em&gt;") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
	if !strings.Contains(got, "第1话 &lt;script&gt;alert(1)&lt;/script&gt;") {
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
	if !strings.Contains(got, "采集漫画后将显示在这里。") {
		t.Errorf("latest empty hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无热门漫画</strong>`) {
		t.Errorf("hot empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "稍后再来看看。") {
		t.Errorf("hot empty hint missing:\n%s", got)
	}
	if strings.Contains(got, "novel-page__card-grid") {
		t.Errorf("empty page must not render a card grid:\n%s", got)
	}
	if strings.Contains(got, "novel-card") {
		t.Errorf("empty page must not render a manga card:\n%s", got)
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

	if !strings.Contains(got, `<h2 id="manga-sec-type-9" class="vv-section-layout__title">空分类</h2>`) {
		t.Errorf("type section title missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无作品</strong>`) {
		t.Errorf("type empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "该分类下还没有漫画。") {
		t.Errorf("type empty hint missing:\n%s", got)
	}
}

// TestCardLinkDerivation locks the v11 _novel_card.twig link derivation with
// card_module='manga': a resolved URL wins; otherwise an id links to
// url_manga(id) (/manga/{id}.html); a card with neither URL nor id falls back
// to "#".
func TestCardLinkDerivation(t *testing.T) {
	t.Run("url-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 9, Name: "甲", URL: "/pre/manga-9.html"}}})
		if !strings.Contains(got, `href="/pre/manga-9.html"`) {
			t.Errorf("resolved URL must win over id:\n%s", got)
		}
		if strings.Contains(got, `href="/manga/9.html"`) {
			t.Errorf("id derivation must not override a resolved URL:\n%s", got)
		}
	})

	t.Run("id-derives-manga", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 5, Name: "漫画"}}})
		if !strings.Contains(got, `href="/manga/5.html"`) {
			t.Errorf("id must derive /manga/{id}.html:\n%s", got)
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
// pic" sentinel falls back to the manga-cover placeholder, and the placeholder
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
	if n := strings.Count(got, `src="/theme/lulu/asset/images/placeholder/manga-cover.svg"`); n != 2 {
		t.Errorf("no-pic and [db: sentinel must both use the placeholder, got %d occurrences:\n%s", n, got)
	}
}

// TestCardDisplayName locks the name fallback: a non-empty name renders as-is,
// an empty name renders "未命名漫画".
func TestCardDisplayName(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{{ID: 1, Name: "有名"}, {ID: 2, Name: ""}}})

	if !strings.Contains(got, `<strong>有名</strong>`) {
		t.Errorf("named card <strong> missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>未命名漫画</strong>`) {
		t.Errorf("unnamed card must render 未命名漫画:\n%s", got)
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
		Types:    []TypeSection{{ID: 3, En: "t", Name: "类型", Items: []Card{{ID: 4, Name: "类型作品", Meta: "热血", ShowMeta: true}}}},
	})

	if n := strings.Count(got, `class="novel-card__meta"`); n != 1 {
		t.Errorf("meta line rendered %d times, want 1 (only the category rail):\n%s", n, got)
	}
	if !strings.Contains(got, `<p class="novel-card__meta"><span>热血</span></p>`) {
		t.Errorf("category-rail meta line missing:\n%s", got)
	}
}

// TestCardOptionalLines asserts remarks/latest-chapter/meta render only when
// present, matching the v11 _novel_card.twig guards.
func TestCardOptionalLines(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Latest: []Card{
		{ID: 1, Name: "全字段", Remarks: "完结", LatestChapter: "最终话", Meta: "分类", ShowMeta: true},
		{ID: 2, Name: "无字段"},
	}})

	if !strings.Contains(got, `<span class="novel-card__status">完结</span>`) {
		t.Errorf("remarks status missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__chapter">最终话</p>`) {
		t.Errorf("latest chapter line missing:\n%s", got)
	}
	if n := strings.Count(got, `class="novel-card__status"`); n != 1 {
		t.Errorf("status rendered %d times, want 1 (only when present):\n%s", n, got)
	}
	if n := strings.Count(got, `class="novel-card__chapter"`); n != 1 {
		t.Errorf("chapter rendered %d times, want 1 (only when present):\n%s", n, got)
	}
}

// TestTypeMoreHref locks the category "更多" derivation (v11 manga/index.twig):
// pre-resolved wins, then url_type({en}), then /manga/show?tid={id}, then the
// bare /manga/show.
func TestTypeMoreHref(t *testing.T) {
	t.Run("resolved-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 1, En: "x", Name: "甲", MoreHref: "/pre/type-x.html"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/pre/type-x.html">更多</a>`) {
			t.Errorf("resolved MoreHref must win:\n%s", got)
		}
	})

	t.Run("en-derives-type", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 1, En: "rexue", Name: "热血"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/type/rexue.html">更多</a>`) {
			t.Errorf("en must derive /type/{en}.html:\n%s", got)
		}
	})

	t.Run("id-derives-manga-show", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{ID: 9, Name: "无别名"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/manga/show?tid=9">更多</a>`) {
			t.Errorf("id must derive /manga/show?tid={id}:\n%s", got)
		}
	})

	t.Run("bare-manga-show", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Types: []TypeSection{{Name: "无任何标识"}}})
		if !strings.Contains(got, `<a class="novel-page__more" href="/manga/show">更多</a>`) {
			t.Errorf("bare type must derive /manga/show:\n%s", got)
		}
	})
}

// TestHotMoreHref locks the hot rail "更多" link (v11
// /manga/show?order=hits_week).
func TestHotMoreHref(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Hot: []Card{{ID: 1, Name: "热门"}}})

	if !strings.Contains(got, `<a class="novel-page__more" href="/manga/show?order=hits_week">更多</a>`) {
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
			{Lang: "zh-Hans", Href: "/manga"},
			{Lang: "en", Href: "/en/manga"},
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
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/manga">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/manga">`) {
		t.Errorf("alternate en missing:\n%s", got)
	}
}

// TestDocTitle locks the <title> composition rule (v11
// "{{ page_title }} - {{ _doc_site }}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义", PageTitle: "漫画", SiteName: "噜噜视频"}, "自定义"},
		{"page-title", Page{PageTitle: "漫画专区", SiteName: "噜噜视频"}, "漫画专区 - 噜噜视频"},
		{"page-title-fallback", Page{SiteName: "噜噜视频"}, "漫画 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{PageTitle: "漫画专区"}, "漫画专区 - "},
		{"no-page-title-no-site", Page{}, "漫画 - "},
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
// for the lulu comic channel home, including the v11 art list-item field names
// (id/name/pic/pic_thumb/remarks/latest_chapter) one-for-one.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "噜噜视频",
		Title:     "漫画 - 噜噜视频",
		PageTitle: "漫画",
		Canonical: "https://example.test/manga",
		Lang:      "zh-Hans",
		Latest: []Card{
			{ID: 1, Name: "第一本", URL: "/manga/1.html", Pic: "https://img.example.test/1.jpg", PicThumb: "https://img.example.test/1t.jpg", Remarks: "连载中", LatestChapter: "第1话"},
		},
		Hot:   []Card{{ID: 2, Name: "第二本", URL: "/manga/2.html"}},
		Types: []TypeSection{{ID: 7, En: "rexue", Name: "热血", MoreHref: "/type/rexue.html", Items: []Card{{ID: 3, Name: "第三本", Meta: "热血", ShowMeta: true}}}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"page_title":"漫画"`,
		`"id":1`,
		`"name":"第一本"`,
		`"url":"/manga/1.html"`,
		`"pic":"https://img.example.test/1.jpg"`,
		`"pic_thumb":"https://img.example.test/1t.jpg"`,
		`"remarks":"连载中"`,
		`"latest_chapter":"第1话"`,
		`"id":7`,
		`"en":"rexue"`,
		`"more_href":"/type/rexue.html"`,
		`"meta":"热血"`,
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

	if !strings.Contains(got, `<h2 id="manga-sec-type-5" class="vv-section-layout__title"></h2>`) {
		t.Errorf("empty type name must render an empty title (not be dropped):\n%s", got)
	}
}
