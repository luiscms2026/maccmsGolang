package artshow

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
	}
}

// TestRenderNoJSFirstScreen asserts the show page is a standalone HTML
// document whose title, SEO metadata, page stylesheet, intro, card grid and
// pager render server-side without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		TypeName:    "玄幻",
		Order:       "time",
		Description: "合成描述",
		Keywords:    "小说,漫画,频道",
		Canonical:   "https://example.test/art/show",
		Robots:      "index,follow",
		Items:       []Card{sampleCard()},
		Pagination:  Pagination{Page: 2, TotalPages: 5},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<title>玄幻 - 噜噜视频</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="小说,漫画,频道">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="canonical" href="https://example.test/art/show"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}

	// v11 show.twig page_css block stylesheet.
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-novels.css?v=1794764500">`) {
		t.Errorf("page_css stylesheet missing:\n%s", got)
	}
	// v11 _show_body.twig data-k-novel-css attribute on the page wrapper.
	if !strings.Contains(got, `data-k-novel-css="/theme/lulu/asset/css/lulu-novels.css?v=1794764500"`) {
		t.Errorf("data-k-novel-css attribute missing:\n%s", got)
	}

	// Intro header (v11 _show_body.twig).
	if !strings.Contains(got, `<span>NOVEL CATEGORY</span>`) {
		t.Errorf("intro eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>玄幻</h1>`) {
		t.Errorf("intro h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<p>浏览「玄幻」分类下的小说。</p>`) {
		t.Errorf("intro description missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 id="novel-sec-list" class="vv-section-layout__title">玄幻</h2>`) {
		t.Errorf("section title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-layout-index="0"`) {
		t.Errorf("card layout index missing:\n%s", got)
	}

	// Pager with the v11 page_url branch attributes (order from Page.Order).
	if !strings.Contains(got, `data-page-url="?order=time&amp;page=PAGELINK"`) {
		t.Errorf("pager data-page-url missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `data-page-sp="-"`) {
		t.Errorf("pager data-page-sp missing:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-pg-2-5"`) {
		t.Errorf("pager jump input id missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields (name, remarks, chapter, meta)
// and hrefs are escaped, and unsafe URL schemes are neutralized by
// html/template's contextual filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{{
			ID:            1,
			Name:          "危险 <b>书名</b> & 续集",
			Remarks:       `连载 <em>中</em>`,
			LatestChapter: `第1章 <script>alert(1)</script>`,
			Meta:          `分类 & "标签"`,
		}, {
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

// TestRenderEmptyState asserts the show page renders its own server-side empty
// placeholder when the list is empty, and no card grid leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<strong>暂无小说</strong>`) {
		t.Errorf("empty strong missing:\n%s", got)
	}
	if !strings.Contains(got, "换个筛选条件，或稍后再来。") {
		t.Errorf("empty hint missing:\n%s", got)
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

// TestHeading locks the <h1> resolution (v11 _h1): a hot sort fixes it to
// 热门小说; otherwise the type name, then page title, then the module label
// 文章 (v11 pt_art zh-Hans).
func TestHeading(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"hot-hits", Page{Order: "hits", TypeName: "玄幻"}, "热门小说"},
		{"hot-hits-week", Page{Order: "hits_week"}, "热门小说"},
		{"type-name", Page{TypeName: "玄幻"}, "玄幻"},
		{"page-title", Page{PageTitle: "文章"}, "文章"},
		{"default", Page{}, "文章"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.Heading(); got != c.want {
				t.Errorf("Heading() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestDocTitle locks the <title> composition rule (v11 art/show.twig title
// block): the SEO article name wins with no site suffix; otherwise
// "{Heading} - {SiteName}".
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"art-name-wins", Page{ArtName: "小说专区", TypeName: "玄幻", SiteName: "噜噜视频"}, "小说专区"},
		{"heading-and-site", Page{TypeName: "玄幻", SiteName: "噜噜视频"}, "玄幻 - 噜噜视频"},
		{"hot-heading", Page{Order: "hits", SiteName: "噜噜视频"}, "热门小说 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site-name", Page{TypeName: "玄幻"}, "玄幻 - "},
		// v11 default: ModuleShow passes an empty type.name and no page_title,
		// so the h1/title falls back to pt_art = "文章".
		{"all-empty", Page{}, "文章 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestDefaultChannelHeadingLocksPtArt locks the real /art/show default output
// (v11 ModuleShow::channelTypeRow always yields an empty type name and no
// page_title): the h1, document title and intro all resolve to 文章, never 小说.
func TestDefaultChannelHeadingLocksPtArt(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	for _, want := range []string{
		`<title>文章 - 噜噜视频</title>`,
		`<h1>文章</h1>`,
		`浏览「文章」分类下的小说。`,
		`<h2 id="novel-sec-list" class="vv-section-layout__title">文章</h2>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("default channel heading missing %q:\n%s", want, got)
		}
	}
	// The intro/section/empty-state word 小说 (v11 _eyebrow) is legitimate, but
	// the <title> and <h1> must never fall back to 小说 for the default art
	// channel (v11 pt_art = 文章).
	if strings.Contains(got, `<title>小说 - `) || strings.Contains(got, `<h1>小说</h1>`) {
		t.Errorf("default channel heading must not say 小说:\n%s", got)
	}
}

// TestSingleOrderSource locks the v11 single sort source (param.by|default
// (param.order)): the hot heading and the pager href prefix are driven by the
// same Page.Order, so they can never diverge.
func TestSingleOrderSource(t *testing.T) {
	t.Run("hot-order-drives-both", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Order: "hits_week",
			Items:      []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 2, TotalPages: 5}})

		if !strings.Contains(got, `<h1>热门小说</h1>`) {
			t.Errorf("hot order must drive the heading:\n%s", got)
		}
		if strings.Contains(got, "k-tabbar") {
			t.Errorf("hot order must hide the tabbar:\n%s", got)
		}
		if !strings.Contains(got, `data-page-url="?order=hits_week&amp;page=PAGELINK"`) {
			t.Errorf("hot order must drive the pager prefix:\n%s", got)
		}
	})

	t.Run("non-hot-order-drives-both", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Order: "time", TypeName: "玄幻",
			Items:      []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 1, TotalPages: 2}})

		if !strings.Contains(got, `<h1>玄幻</h1>`) {
			t.Errorf("non-hot order must keep the type heading:\n%s", got)
		}
		if !strings.Contains(got, `id="k-tabbar"`) {
			t.Errorf("non-hot order must show the tabbar:\n%s", got)
		}
		if !strings.Contains(got, `data-page-url="?order=time&amp;page=PAGELINK"`) {
			t.Errorf("non-hot order must drive the pager prefix:\n%s", got)
		}
	})
}

// TestCardLinkDerivation locks the v11 _novel_card.twig link derivation: a
// resolved URL wins; otherwise an id links to url_art(id) (/art/{id}.html); a
// card with neither URL nor id falls back to "#".
func TestCardLinkDerivation(t *testing.T) {
	t.Run("url-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 9, Name: "甲", URL: "/pre/art-9.html"}}})
		if !strings.Contains(got, `href="/pre/art-9.html"`) {
			t.Errorf("resolved URL must win over id:\n%s", got)
		}
		if strings.Contains(got, `href="/art/9.html"`) {
			t.Errorf("id derivation must not override a resolved URL:\n%s", got)
		}
	})

	t.Run("id-derives-art", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 5, Name: "电影"}}})
		if !strings.Contains(got, `href="/art/5.html"`) {
			t.Errorf("id must derive /art/{id}.html:\n%s", got)
		}
	})

	t.Run("no-id-no-url-hash", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{Name: "无链接"}}})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("card without URL or id must fall back to href=#:\n%s", got)
		}
	})
}

// TestCardCoverSrc locks the cover resolution: pic_thumb wins over pic, a "no
// pic" sentinel falls back to the novel-cover placeholder, and the placeholder
// is never empty.
func TestCardCoverSrc(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Items: []Card{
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

// TestCardLoading locks the v11 eager/lazy threshold: the first 8 cards load
// eagerly, the 9th and later lazily.
func TestCardLoading(t *testing.T) {
	items := make([]Card, 10)
	for i := range items {
		items[i] = Card{ID: int64(i + 1), Name: "书"}
	}
	got := render(t, Page{SiteName: "噜噜视频", Items: items})

	if n := strings.Count(got, `loading="eager"`); n != 8 {
		t.Errorf("eager cards: got %d, want 8:\n%s", n, got)
	}
	if n := strings.Count(got, `loading="lazy"`); n != 2 {
		t.Errorf("lazy cards: got %d, want 2:\n%s", n, got)
	}
}

// TestCardOptionalLines asserts remarks/latest-chapter/meta render only when
// present, matching the v11 _novel_card.twig guards (meta always shown when
// present since show_meta=true).
func TestCardOptionalLines(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Items: []Card{
		{ID: 1, Name: "全字段", Remarks: "完结", LatestChapter: "终章", Meta: "分类"},
		{ID: 2, Name: "无字段"},
	}})

	if !strings.Contains(got, `<span class="novel-card__status">完结</span>`) {
		t.Errorf("remarks status missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__chapter">终章</p>`) {
		t.Errorf("latest chapter line missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="novel-card__meta"><span>分类</span></p>`) {
		t.Errorf("meta line missing:\n%s", got)
	}
	if n := strings.Count(got, `class="novel-card__status"`); n != 1 {
		t.Errorf("status rendered %d times, want 1 (only when present):\n%s", n, got)
	}
	if n := strings.Count(got, `class="novel-card__chapter"`); n != 1 {
		t.Errorf("chapter rendered %d times, want 1 (only when present):\n%s", n, got)
	}
}

// TestPaginationPrevNext locks the prev/next links with the order prefix and
// the disabled state at the boundaries.
func TestPaginationPrevNext(t *testing.T) {
	t.Run("middle-page", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Order: "hits", Items: []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 2, TotalPages: 5}})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" href="?order=hits&amp;page=1"`) {
			t.Errorf("prev link missing or wrong:\n%s", got)
		}
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" href="?order=hits&amp;page=3"`) {
			t.Errorf("next link missing or wrong:\n%s", got)
		}
	})

	t.Run("first-page-disabled-prev", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 1, TotalPages: 3}})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--prev" type="button" disabled`) {
			t.Errorf("first-page prev must be a disabled button:\n%s", got)
		}
	})

	t.Run("last-page-disabled-next", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 3, TotalPages: 3}})
		if !strings.Contains(got, `class="lulu-browse__pager-btn lulu-browse__pager-btn--next" type="button" disabled`) {
			t.Errorf("last-page next must be a disabled button:\n%s", got)
		}
	})
}

// TestPaginationWindow locks the mac_paging(half:5) window with first/last
// page links and ellipsis gaps, plus the current-page marker.
func TestPaginationWindow(t *testing.T) {
	t.Run("middle-window", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Order: "hits_week", Items: []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 10, TotalPages: 20}})
		if !strings.Contains(got, `<span class="lulu-browse__pager-num is-on" role="listitem" aria-current="page">10</span>`) {
			t.Errorf("current page marker missing:\n%s", got)
		}
		if !strings.Contains(got, `class="lulu-browse__pager-ellipsis"`) {
			t.Errorf("ellipsis separators missing:\n%s", got)
		}
		if !strings.Contains(got, `href="?order=hits_week&amp;page=1">1</a>`) {
			t.Errorf("first page link missing:\n%s", got)
		}
		if !strings.Contains(got, `href="?order=hits_week&amp;page=20">20</a>`) {
			t.Errorf("last page link missing:\n%s", got)
		}
	})

	t.Run("single-page-no-pager", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 1, Name: "书"}},
			Pagination: Pagination{Page: 1, TotalPages: 1}})
		if strings.Contains(got, "lulu-browse__pager") {
			t.Errorf("single page must not render a pager:\n%s", got)
		}
	})
}

// TestRenderTabbarHotOrderHides locks v11 hide_tabbar: a hot sort hides the
// bottom tabbar, while a normal sort shows it with the novels tab active.
func TestRenderTabbarHotOrderHides(t *testing.T) {
	t.Run("hot-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Order: "hits_week"})
		if strings.Contains(got, "k-tabbar") {
			t.Errorf("hot order must hide the tabbar:\n%s", got)
		}
	})

	t.Run("normal-shows", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频"})
		if !strings.Contains(got, `id="k-tabbar"`) {
			t.Errorf("normal order must show the tabbar:\n%s", got)
		}
		if !strings.Contains(got, `<a href="/art" data-k-nav="novels" aria-current="page" class="is-active">`) {
			t.Errorf("novels tab must be active (v11 tab_active='novels'):\n%s", got)
		}
	})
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
	})

	t.Run("explicit-false-hides", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", LiveEnabled: LiveOff()})
		if strings.Contains(got, liveHref) {
			t.Errorf("LiveEnabled=false must hide the live tabbar entry:\n%s", got)
		}
		if strings.Contains(got, "直播") {
			t.Errorf("LiveEnabled=false must not render the 直播 label:\n%s", got)
		}
	})
}

// TestRenderMetadata asserts the v11 base.twig document-shell metadata
// (referrer, theme-color, favicon, hreflang alternates) renders.
func TestRenderMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Favicon:  "/theme/lulu/asset/logo.png",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/art/show"},
			{Lang: "en", Href: "/en/art/show"},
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
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/art/show">`) {
		t.Errorf("alternate zh-Hans missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="/en/art/show">`) {
		t.Errorf("alternate en missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu novel show page, including the v11 art list-item field names
// (id/name/pic/pic_thumb/remarks/latest_chapter) one-for-one and the single
// page-level order field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:  "噜噜视频",
		ArtName:   "小说专区",
		TypeName:  "玄幻",
		PageTitle: "文章",
		Order:     "hits_week",
		Canonical: "https://example.test/art/show",
		Lang:      "zh-Hans",
		Items: []Card{
			{ID: 1, Name: "第一本", URL: "/art/1.html", Pic: "https://img.example.test/1.jpg", PicThumb: "https://img.example.test/1t.jpg", Remarks: "连载中", LatestChapter: "第1章", Meta: "玄幻"},
		},
		Pagination: Pagination{Page: 2, TotalPages: 5},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"art_name":"小说专区"`,
		`"type_name":"玄幻"`,
		`"order":"hits_week"`,
		`"id":1`,
		`"name":"第一本"`,
		`"url":"/art/1.html"`,
		`"pic":"https://img.example.test/1.jpg"`,
		`"pic_thumb":"https://img.example.test/1t.jpg"`,
		`"remarks":"连载中"`,
		`"latest_chapter":"第1章"`,
		`"meta":"玄幻"`,
		`"page":2`,
		`"total_pages":5`,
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
