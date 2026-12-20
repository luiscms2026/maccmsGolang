package userfavs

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

// sampleRow returns a fully-populated favourite row for positive-render tests.
func sampleRow() Row {
	return Row{
		ID:       42,
		Name:     "斗破苍穹",
		Pic:      "https://img.example.test/cover.jpg",
		Link:     "/vod/42.html",
		TypeName: "动漫",
		TypeID:   3,
		Cover:    Cover{W: 9, H: 16, Orient: "v"},
		UlogTime: 1710469800, // 2024-03-15 10:30 Asia/Shanghai
	}
}

// TestRenderNoJSFirstScreen asserts the favs page is a standalone HTML
// document whose title, member CSS, compact header, page header and list
// render server-side without any <script> dependency, and — as a member page —
// never emits a canonical link (G08).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Items:       []Row{sampleRow()},
		Pagination:  Pagination{Page: 1, TotalPages: 1},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// G08: member pages must never carry a canonical link.
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}

	if !strings.Contains(got, `<title>我的收藏 - 噜噜视频</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}

	// v11 favs.twig page_css block stylesheet.
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-mine.css?v=1797650500">`) {
		t.Errorf("page_css stylesheet missing:\n%s", got)
	}

	// Compact header (v11 favs.twig).
	if !strings.Contains(got, `<header class="mine-shell-header" data-mine-compact-bar>`) {
		t.Errorf("compact header missing:\n%s", got)
	}
	if !strings.Contains(got, `class="site-header__compact-button is-back is-previous" href="/user/index"`) {
		t.Errorf("back-to-/user/index link missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="site-header__compact-title">我的收藏</strong>`) {
		t.Errorf("compact title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-theme-toggle`) {
		t.Errorf("theme toggle missing:\n%s", got)
	}

	// Page header (v11 favs.twig).
	if !strings.Contains(got, `<span>FAVORITES</span>`) {
		t.Errorf("page eyebrow missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>我的收藏</h1>`) {
		t.Errorf("page h1 missing:\n%s", got)
	}

	// List (v11 favs.twig _list).
	if !strings.Contains(got, `<ul class="video-history-page__list favs-page__list" data-k-favs-list aria-label="我的收藏">`) {
		t.Errorf("favs list missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-name="斗破苍穹"`) {
		t.Errorf("row name attr missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/vod/42.html">`) {
		t.Errorf("row link missing:\n%s", got)
	}
	if !strings.Contains(got, `src="https://img.example.test/cover.jpg"`) {
		t.Errorf("row cover src missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>斗破苍穹</strong>`) {
		t.Errorf("row name missing:\n%s", got)
	}
	if !strings.Contains(got, `动漫 · 2024-03-15 10:30`) {
		t.Errorf("row meta line missing:\n%s", got)
	}
	if !strings.Contains(got, `<small>立即观看</small>`) {
		t.Errorf("row action missing:\n%s", got)
	}

	// Search box present only when the list is non-empty (v11).
	if !strings.Contains(got, `data-k-favs-filter`) {
		t.Errorf("search filter missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the favs page renders its own server-side empty
// placeholder when the list is empty, and no list/search/load-more leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<h2 class="vv-page-state__title">还没有收藏影片</h2>`) {
		t.Errorf("empty title missing:\n%s", got)
	}
	if !strings.Contains(got, "在视频或短剧页面点击收藏后，会同步显示在这里。") {
		t.Errorf("empty hint missing:\n%s", got)
	}
	if strings.Contains(got, "favs-page__list") {
		t.Errorf("empty page must not render a list:\n%s", got)
	}
	if strings.Contains(got, "favs-page__search") {
		t.Errorf("empty page must not render the search box:\n%s", got)
	}
	if strings.Contains(got, "data-k-favs-more") {
		t.Errorf("empty page must not render a load-more button:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEscapesContent asserts row fields (name, pic, link, type name) are
// escaped, and unsafe URL schemes are neutralized by html/template's contextual
// filtering.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Row{{
			ID:       1,
			Name:     `危险 <b>书名</b> & 续集`,
			Pic:      "https://img.example.test/<x>.jpg",
			Link:     "javascript:alert(1)",
			TypeName: `分类 & "标签"`,
		}, {
			Name:     "协议书名",
			TypeName: `类型 <em>斜体</em>`,
		}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// The <strong> name (DisplayName) and the data-k-favs-name attribute are
	// both escaped.
	if !strings.Contains(got, "危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集") {
		t.Errorf("escaped strong name missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-favs-name="危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集"`) {
		t.Errorf("escaped row name attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `alt="危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集"`) {
		t.Errorf("escaped img alt missing:\n%s", got)
	}
	// The pic URL is escaped in URL context: html/template percent-encodes the
	// raw < and > (v11 auto-escape would emit &lt;/&gt;, but both neutralize the
	// metacharacters — the point is the raw "<x>" never reaches the browser).
	if !strings.Contains(got, `src="https://img.example.test/%3cx%3e.jpg"`) {
		t.Errorf("escaped pic src missing:\n%s", got)
	}
	if strings.Contains(got, `<x>.jpg`) {
		t.Errorf("raw metacharacters in pic src were not escaped:\n%s", got)
	}
	if !strings.Contains(got, "分类 &amp; &#34;标签&#34;") {
		t.Errorf("escaped type name missing:\n%s", got)
	}
	if !strings.Contains(got, "类型 &lt;em&gt;斜体&lt;/em&gt;") {
		t.Errorf("escaped type name missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme was emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestCoverOrientation locks the v11 cover span: the portrait/landscape class,
// the aspect-ratio inline style when a ratio is resolved, and the
// data-fav-auto-ratio fallback when there is none.
func TestCoverOrientation(t *testing.T) {
	t.Run("portrait-by-orient", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{
			{Name: "竖", Cover: Cover{W: 9, H: 16, Orient: "v"}},
		}})
		if !strings.Contains(got, `class="favs-page__cover is-portrait" style="aspect-ratio: 9 / 16;"`) {
			t.Errorf("portrait cover missing or wrong:\n%s", got)
		}
	})

	t.Run("landscape-by-ratio", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{
			{Name: "横", Cover: Cover{W: 16, H: 9, Orient: "h"}},
		}})
		if !strings.Contains(got, `class="favs-page__cover is-landscape" style="aspect-ratio: 16 / 9;"`) {
			t.Errorf("landscape cover missing or wrong:\n%s", got)
		}
	})

	t.Run("tall-ratio-without-orient-is-portrait", func(t *testing.T) {
		// v11 _isPortrait also true when h > w even if orient is empty.
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{
			{Name: "高", Cover: Cover{W: 2, H: 3}},
		}})
		if !strings.Contains(got, `class="favs-page__cover is-portrait"`) {
			t.Errorf("tall ratio without orient must be portrait:\n%s", got)
		}
	})

	t.Run("no-cover-falls-back", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{
			{Name: "无比例"},
		}})
		if !strings.Contains(got, `class="favs-page__cover is-landscape" data-fav-auto-ratio="1"`) {
			t.Errorf("no-cover fallback missing:\n%s", got)
		}
		if strings.Contains(got, `style="aspect-ratio`) {
			t.Errorf("no-cover row must not emit aspect-ratio:\n%s", got)
		}
	})

	t.Run("no-pic-uses-placeholder", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{
			{Name: "无图"},
		}})
		if !strings.Contains(got, `src="/theme/lulu/asset/images/placeholder/poster-2.svg"`) {
			t.Errorf("no-pic placeholder missing:\n%s", got)
		}
	})
}

// TestMetaText locks the <small> line composition (v11 favs.twig): type name
// joined with time by " · ", time-only, type-name-only, and the "—" fallback.
func TestMetaText(t *testing.T) {
	cases := []struct {
		name string
		r    Row
		want string
	}{
		{"type-and-time", Row{TypeName: "动漫", UlogTime: 1710469800}, "动漫 · 2024-03-15 10:30"},
		{"type-only", Row{TypeName: "动漫"}, "动漫"},
		{"time-only", Row{UlogTime: 1710469800}, "2024-03-15 10:30"},
		{"neither", Row{}, "—"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.r.MetaText(); got != c.want {
				t.Errorf("MetaText() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestTimeLabelShanghai locks the Asia/Shanghai timezone formatting (v11
// config/app.php default_timezone=Asia/Shanghai, favs.twig date('Y-m-d H:i')).
func TestTimeLabelShanghai(t *testing.T) {
	if got := (Row{UlogTime: 1710469800}).TimeLabel(); got != "2024-03-15 10:30" {
		t.Errorf("TimeLabel() = %q, want %q", got, "2024-03-15 10:30")
	}
	// Epoch in Asia/Shanghai is 1970-01-01 08:00.
	if got := (Row{UlogTime: 0}).TimeLabel(); got != "1970-01-01 08:00" {
		t.Errorf("TimeLabel(0) = %q, want %q", got, "1970-01-01 08:00")
	}
}

// TestDisplayNameFallback locks the hist_unknown fallback (v11
// `_d.name|default(T.t('hist_unknown', lang))`).
func TestDisplayNameFallback(t *testing.T) {
	if got := (Row{}).DisplayName(); got != "未知影片" {
		t.Errorf("DisplayName(empty) = %q, want 未知影片", got)
	}
	if got := (Row{Name: "片名"}).DisplayName(); got != "片名" {
		t.Errorf("DisplayName(named) = %q, want 片名", got)
	}
}

// TestLoadMoreButton locks the v11 favs.twig load-more button: it renders only
// when page_total > page_current, and carries the next-page/total/mid/per-page
// and i18n label attributes.
func TestLoadMoreButton(t *testing.T) {
	t.Run("shown-with-attributes", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{{Name: "片"}},
			Pagination: Pagination{Page: 1, TotalPages: 3}, Mid: 1, PerPage: 20})

		if !strings.Contains(got, `data-k-favs-more`) {
			t.Errorf("load-more button missing:\n%s", got)
		}
		if !strings.Contains(got, `data-next-page="2"`) {
			t.Errorf("data-next-page missing:\n%s", got)
		}
		if !strings.Contains(got, `data-page-total="3"`) {
			t.Errorf("data-page-total missing:\n%s", got)
		}
		if !strings.Contains(got, `data-mid="1"`) {
			t.Errorf("data-mid missing:\n%s", got)
		}
		if !strings.Contains(got, `data-per-page="20"`) {
			t.Errorf("data-per-page missing:\n%s", got)
		}
		if !strings.Contains(got, `data-label-more="加载更多"`) {
			t.Errorf("data-label-more missing:\n%s", got)
		}
		if !strings.Contains(got, `data-label-loading="加载中…"`) {
			t.Errorf("data-label-loading missing:\n%s", got)
		}
		if !strings.Contains(got, `data-label-error="加载失败，点击重试"`) {
			t.Errorf("data-label-error missing:\n%s", got)
		}
		if !strings.Contains(got, `data-label-end="没有更多收藏了"`) {
			t.Errorf("data-label-end missing:\n%s", got)
		}
		if !strings.Contains(got, `>加载更多</button>`) {
			t.Errorf("load-more button label missing:\n%s", got)
		}
	})

	t.Run("per-page-defaults-to-20", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{{Name: "片"}},
			Pagination: Pagination{Page: 1, TotalPages: 2}})
		if !strings.Contains(got, `data-per-page="20"`) {
			t.Errorf("default per-page must be 20:\n%s", got)
		}
	})

	t.Run("hidden-on-last-page", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{{Name: "片"}},
			Pagination: Pagination{Page: 3, TotalPages: 3}})
		if strings.Contains(got, "data-k-favs-more") {
			t.Errorf("last page must not render a load-more button:\n%s", got)
		}
	})

	t.Run("hidden-when-no-more-than-current", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Row{{Name: "片"}},
			Pagination: Pagination{Page: 2, TotalPages: 1}})
		if strings.Contains(got, "data-k-favs-more") {
			t.Errorf("page_total <= page_current must not render a load-more button:\n%s", got)
		}
	})
}

// TestNoCanonicalAcrossStates locks the G08 guarantee for both the populated
// and the empty favs page.
func TestNoCanonicalAcrossStates(t *testing.T) {
	for name, p := range map[string]Page{
		"empty":     {SiteName: "噜噜视频"},
		"populated": {SiteName: "噜噜视频", Items: []Row{sampleRow()}},
	} {
		t.Run(name, func(t *testing.T) {
			got := render(t, p)
			if strings.Contains(got, "canonical") {
				t.Errorf("%s page emitted a canonical reference:\n%s", name, got)
			}
		})
	}
}

// TestDocTitleFallback locks the <title> composition (v11 favs.twig title
// block `{{ _title }} - {{ _doc_site }}`): the heading always joined with the
// site name, with the " - " separator emitted even when the site name is
// empty.
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"site", Page{SiteName: "噜噜视频"}, "我的收藏 - 噜噜视频"},
		{"no-site", Page{}, "我的收藏 - "},
		{"override", Page{Title: "收藏夹", SiteName: "噜噜视频"}, "收藏夹 - 噜噜视频"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
	if got := (Page{}).TitleOr(); got != "我的收藏" {
		t.Errorf("TitleOr(empty) = %q, want 我的收藏", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu favs page, including the v11 row field names (id/name/pic/link/
// type_name/type_id/cover/ulog_time) one-for-one.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Title:       "我的收藏",
		Description: "合成描述",
		Lang:        "zh-Hans",
		Items: []Row{{
			ID:       42,
			Name:     "第一片",
			Pic:      "https://img.example.test/1.jpg",
			Link:     "/vod/42.html",
			TypeName: "动漫",
			TypeID:   3,
			Cover:    Cover{W: 9, H: 16, Orient: "v"},
			UlogTime: 1710469800,
		}},
		Pagination: Pagination{Page: 1, TotalPages: 3},
		Mid:        1,
		PerPage:    20,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"我的收藏"`,
		`"id":42`,
		`"name":"第一片"`,
		`"pic":"https://img.example.test/1.jpg"`,
		`"link":"/vod/42.html"`,
		`"type_name":"动漫"`,
		`"type_id":3`,
		`"cover":{"w":9,"h":16,"orient":"v"}`,
		`"ulog_time":1710469800`,
		`"page":1`,
		`"total_pages":3`,
		`"mid":1`,
		`"per_page":20`,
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

// TestPageJSONMemberEnvelopeOmitsSEO locks the member-page envelope: no
// canonical/robots/alternates fields exist, so they can never appear on the
// wire for the favs page (G08).
func TestPageJSONMemberEnvelopeOmitsSEO(t *testing.T) {
	b, err := json.Marshal(Page{SiteName: "噜噜视频", Items: []Row{sampleRow()}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, banned := range []string{"canonical", "robots", "alternate"} {
		if strings.Contains(string(b), banned) {
			t.Errorf("member page JSON must not carry %q:\n%s", banned, b)
		}
	}
}
