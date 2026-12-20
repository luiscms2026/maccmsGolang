package ulog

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

// sampleCard returns a fully-populated content card for positive-render tests.
func sampleCard() Card {
	return Card{
		ID:      1,
		Name:    "斗破苍穹",
		URL:     "/play/1/1/1.html",
		Pic:     "https://img.example.test/cover.jpg",
		Remarks: "连载中",
		Sub:     "2026 · 大陆",
		Year:    2026,
		Area:    "大陆",
	}
}

// TestRenderNoJSFirstScreen asserts the browsing-history page is a standalone
// HTML document whose title, header bar and content render server-side without
// any <script> dependency, and that it never emits a canonical link (G08).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜视频",
		Description: "合成描述",
		Keywords:    "浏览记录,历史",
		Items:       []Card{sampleCard()},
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
	// Member pages also emit no robots directive and no hreflang alternates.
	if strings.Contains(got, "robots") {
		t.Errorf("member page emitted a robots meta:\n%s", got)
	}
	if strings.Contains(got, "alternate") {
		t.Errorf("member page emitted an hreflang alternate:\n%s", got)
	}

	if !strings.Contains(got, `<title>浏览记录 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="浏览记录,历史">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">浏览记录</span>`) {
		t.Errorf("header bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts the empty rail renders with the v11 ulog_empty
// copy and no card grid leaks.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="k-rail-empty">还没有浏览记录</div>`) {
		t.Errorf("empty rail missing or wrong:\n%s", got)
	}
	if strings.Contains(got, "k-grid") {
		t.Errorf("empty page must not render a card grid:\n%s", got)
	}
	if strings.Contains(got, "k-lcard") {
		t.Errorf("empty page must not render a content card:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEmptyTextOverride asserts a custom empty_text wins over the
// default (v11 empty_text variable).
func TestRenderEmptyTextOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", EmptyText: "暂无浏览"})

	if !strings.Contains(got, `<div class="k-rail-empty">暂无浏览</div>`) {
		t.Errorf("custom empty text missing:\n%s", got)
	}
	if strings.Contains(got, "还没有浏览记录") {
		t.Errorf("custom empty text must override the default:\n%s", got)
	}
}

// TestRenderItemsGrid asserts the items branch renders a k-grid of k-lcard
// content cards, one per item, with the v11 content_card field order
// (poster, badge, title, meta).
func TestRenderItemsGrid(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Card{
			sampleCard(),
			{ID: 2, Name: "凡人修仙传", Remarks: "完结", Sub: "2024"},
		},
	})

	if !strings.Contains(got, `<div class="k-grid">`) {
		t.Errorf("k-grid missing:\n%s", got)
	}
	if n := strings.Count(got, `class="k-lcard"`); n != 2 {
		t.Errorf("content cards rendered %d times, want 2:\n%s", n, got)
	}
	if !strings.Contains(got, `<a class="k-lcard" href="/play/1/1/1.html">`) {
		t.Errorf("first card link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__badge">连载中</span>`) {
		t.Errorf("badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">斗破苍穹</span>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__meta">2026 · 大陆</span>`) {
		t.Errorf("meta missing:\n%s", got)
	}
}

// TestRenderEscapesContent asserts card fields (name, remarks, sub) and hrefs
// are escaped, and unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `噜噜 <b>视频</b> & "伙伴"`,
		Items: []Card{{
			ID:      1,
			Name:    "危险 <b>书名</b> & 续集",
			Remarks: `连载 <em>中</em>`,
			Sub:     `分类 & "标签"`,
		}, {
			Name: "协议书名",
			URL:  "javascript:alert(1)",
		}},
	})

	if strings.Contains(got, "<script") {
		t.Errorf("content injected a script tag:\n%s", got)
	}
	if strings.Contains(got, "<b>视频</b>") || strings.Contains(got, "<b>书名</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// The escaped site name appears in the document <title>.
	if !strings.Contains(got, "浏览记录 - 噜噜 &lt;b&gt;视频&lt;/b&gt; &amp; &#34;伙伴&#34;") {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, "<span class=\"k-lcard__title\">危险 &lt;b&gt;书名&lt;/b&gt; &amp; 续集</span>") {
		t.Errorf("escaped card title missing:\n%s", got)
	}
	if !strings.Contains(got, "连载 &lt;em&gt;中&lt;/em&gt;") {
		t.Errorf("escaped remarks missing:\n%s", got)
	}
	if !strings.Contains(got, "分类 &amp; &#34;标签&#34;") {
		t.Errorf("escaped meta missing:\n%s", got)
	}
}

// TestCardLinkDerivation locks the v11 content_card.twig generic link
// derivation: a resolved URL wins; otherwise url_play(id,1,1) (/play/{id}/1/
// 1.html); a card with neither URL nor id falls back to "#".
func TestCardLinkDerivation(t *testing.T) {
	t.Run("url-wins", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 9, Name: "甲", URL: "/pre/play-9.html"}}})
		if !strings.Contains(got, `href="/pre/play-9.html"`) {
			t.Errorf("resolved URL must win over id:\n%s", got)
		}
		if strings.Contains(got, `href="/play/9/1/1.html"`) {
			t.Errorf("id derivation must not override a resolved URL:\n%s", got)
		}
	})

	t.Run("id-derives-play", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{ID: 5, Name: "电影"}}})
		if !strings.Contains(got, `href="/play/5/1/1.html"`) {
			t.Errorf("id must derive /play/{id}/1/1.html:\n%s", got)
		}
	})

	t.Run("no-id-no-url-hash", func(t *testing.T) {
		got := render(t, Page{SiteName: "噜噜视频", Items: []Card{{Name: "无链接"}}})
		if !strings.Contains(got, `href="#"`) {
			t.Errorf("card without URL or id must fall back to href=#:\n%s", got)
		}
	})
}

// TestCardPosterResolution locks the poster resolution: pic_thumb wins over
// pic, a "no pic" sentinel falls back to the poster-1 placeholder, and the
// placeholder is always emitted as an <img> (v11 content_card always renders
// an image).
func TestCardPosterResolution(t *testing.T) {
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
	if n := strings.Count(got, `src="`+PlaceholderPoster+`"`); n != 2 {
		t.Errorf("no-pic and [db: sentinel must both use the placeholder, got %d occurrences:\n%s", n, got)
	}
}

// TestCardTitleFallback locks the name fallback: name wins, else
// name_fallback, else no title line.
func TestCardTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Items: []Card{
		{ID: 1, Name: "有名", NameFallback: "回退名"},
		{ID: 2, NameFallback: "翻译名"},
		{ID: 3},
	}})

	if !strings.Contains(got, `<span class="k-lcard__title">有名</span>`) {
		t.Errorf("named card title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-lcard__title">翻译名</span>`) {
		t.Errorf("name_fallback must render when name is empty:\n%s", got)
	}
	if strings.Contains(got, "回退名") {
		t.Errorf("name must win over name_fallback:\n%s", got)
	}
	// The id-only card has no title line.
	if n := strings.Count(got, `class="k-lcard__title"`); n != 2 {
		t.Errorf("title lines rendered %d times, want 2:\n%s", n, got)
	}
}

// TestCardMetaDerivation locks the v11 content_card secondary-line derivation:
// sub wins; an empty sub or a sub equal to the title recomputes from
// year · area.
func TestCardMetaDerivation(t *testing.T) {
	cases := []struct {
		name string
		c    Card
		want string
	}{
		{"sub-wins", Card{Name: "甲", Sub: "2026 · 大陆", Year: 2020, Area: "其他"}, "2026 · 大陆"},
		{"sub-equals-title", Card{Name: "乙", Sub: "乙", Year: 2023, Area: "日本"}, "2023 · 日本"},
		{"year-area", Card{Name: "丙", Year: 2024, Area: "大陆"}, "2024 · 大陆"},
		{"year-only", Card{Name: "丁", Year: 1999}, "1999"},
		{"area-only", Card{Name: "戊", Area: "欧美"}, "欧美"},
		{"empty", Card{Name: "己"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Meta(); got != tc.want {
				t.Errorf("Meta() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDocumentTitle locks the <title> composition rule (v11
// "{page_title} - {_doc_site}", always with the " - " separator).
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"default", Page{SiteName: "噜噜视频"}, "浏览记录 - 噜噜视频"},
		{"custom-page-title", Page{SiteName: "噜噜视频", PageTitle: "我的记录"}, "我的记录 - 噜噜视频"},
		// v11 title block always emits " - " even with an empty site name.
		{"no-site", Page{}, "浏览记录 - "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLangAttr locks the html lang default.
func TestLangAttr(t *testing.T) {
	if got := (Page{}).LangAttr(); got != "zh-Hans" {
		t.Errorf("LangAttr() empty = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "en"}).LangAttr(); got != "en" {
		t.Errorf("LangAttr(en) = %q, want en", got)
	}
}

// TestNoCanonicalAcrossStates asserts the browsing-history render is
// structurally unable to emit a canonical link in both the items and empty
// states (G08).
func TestNoCanonicalAcrossStates(t *testing.T) {
	for name, got := range map[string]string{
		"items": render(t, Page{SiteName: "噜噜视频", Items: []Card{sampleCard()}}),
		"empty": render(t, Page{SiteName: "噜噜视频"}),
	} {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s state emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu browsing-history page, including the v11 content_card field
// names (id/name/name_fallback/url/pic/pic_thumb/remarks/sub/year/area)
// one-for-one.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:    "噜噜视频",
		Description: "描述",
		Keywords:    "浏览记录",
		Lang:        "zh-Hans",
		PageTitle:   "浏览记录",
		Items: []Card{{
			ID:       1,
			Name:     "第一集",
			URL:      "/play/1/1/1.html",
			Pic:      "https://img.example.test/1.jpg",
			PicThumb: "https://img.example.test/1t.jpg",
			Remarks:  "连载中",
			Sub:      "2026 · 大陆",
			Year:     2026,
			Area:     "大陆",
		}},
		EmptyText: "还没有浏览记录",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"page_title":"浏览记录"`,
		`"id":1`,
		`"name":"第一集"`,
		`"url":"/play/1/1/1.html"`,
		`"pic":"https://img.example.test/1.jpg"`,
		`"pic_thumb":"https://img.example.test/1t.jpg"`,
		`"remarks":"连载中"`,
		`"sub":"2026 · 大陆"`,
		`"year":2026`,
		`"area":"大陆"`,
		`"empty_text":"还没有浏览记录"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}
	// Member pages have no canonical/robots/alternates fields.
	for _, forbidden := range []string{"canonical", "robots", "alternate"} {
		if strings.Contains(string(b), forbidden) {
			t.Errorf("member page JSON must not carry %s:\n%s", forbidden, b)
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
