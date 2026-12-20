package shortdramaindex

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

// TestRenderNoJSFirstScreen asserts the lulu short-drama feed first screen is a
// standalone HTML document whose topbar, feed metadata and slides are served
// server-side, without any <script> dependency.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜视频",
		Canonical: "/short-drama",
		Items: []Item{{
			VodID:        123,
			ID:           "123",
			Title:        "合成短剧",
			PosterURL:    "/upload/cover.jpg",
			Ep:           "正片",
			Heat:         99,
			LikeCount:    42,
			CommentCount: 3,
			Href:         "/short-drama/123",
		}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	for _, want := range []string{
		`<section class="short-video-page"`,
		`aria-label="短视频推荐流"`,
		`data-k-short`,
		`data-feed-url="/api/plugins/lulutheme/short-drama/feed"`,
		`class="short-video-page__feed" data-k-short-pager`,
		`data-vod-id="123"`,
		`data-index="0"`,
		`data-title="合成短剧"`,
		`data-heat="99"`,
		`data-like-count="42"`,
		`data-comment-count="3"`,
		`data-href="/short-drama/123"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s:\n%s", want, got)
		}
	}
}

// TestRenderEmptyState locks the v11 empty feed: no slides, the 暂无短视频
// strong + the hint span, and still no JavaScript.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.Contains(got, `<div class="short-video-page__empty" role="status">`) {
		t.Errorf("empty-state wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>暂无短视频</strong>`) {
		t.Errorf("empty-state strong missing:\n%s", got)
	}
	if !strings.Contains(got, `<span>请先在后台采集影片，或稍后再来看看。</span>`) {
		t.Errorf("empty-state hint missing:\n%s", got)
	}
	if strings.Contains(got, `class="short-video-page__feed"`) {
		t.Errorf("empty feed must not render slides:\n%s", got)
	}
	if strings.Contains(got, `data-k-short-slide`) {
		t.Errorf("empty feed must not render a slide:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty feed must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderFirstSlideActive locks the loop.first semantics: the first slide
// is is-active with aria-current=true, eager poster loading, auto video
// preload, the unmute button and the action rail; later slides are inert.
func TestRenderFirstSlideActive(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{VodID: 1, ID: "1", Title: "第一条", PosterURL: "/a.jpg", Ep: "正片", Heat: 10, LikeCount: 5},
			{VodID: 2, ID: "2", Title: "第二条", Pic: "/b.jpg", Ep: "第2集", Heat: 20, LikeCount: 6},
		},
	})

	if !strings.Contains(got, `class="short-video-page__slide is-active"`) {
		t.Errorf("first slide must be is-active:\n%s", got)
	}
	if !strings.Contains(got, `aria-current="true"`) {
		t.Errorf("first slide aria-current missing:\n%s", got)
	}
	if !strings.Contains(got, `loading="eager"`) {
		t.Errorf("first slide poster must load eager:\n%s", got)
	}
	if !strings.Contains(got, `preload="auto"`) {
		t.Errorf("first slide video preload must be auto:\n%s", got)
	}
	if !strings.Contains(got, `aria-hidden="true" inert`) {
		t.Errorf("non-first slide must be inert:\n%s", got)
	}
	if !strings.Contains(got, `loading="lazy"`) {
		t.Errorf("non-first slide poster must load lazy:\n%s", got)
	}
	if !strings.Contains(got, `preload="metadata"`) {
		t.Errorf("non-first slide video preload must be metadata:\n%s", got)
	}
	if !strings.Contains(got, `data-k-short-unmute`) {
		t.Errorf("first slide unmute button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-short-action="like"`) {
		t.Errorf("first slide action rail missing:\n%s", got)
	}
	// Actions render exactly once (only on the first slide).
	if strings.Count(got, `data-k-short-action="like"`) != 1 {
		t.Errorf("like action must render exactly once:\n%s", got)
	}
}

// TestRenderSingleSlideNoDesktopControls locks the v11 `items|length > 1` gate:
// one slide renders no desktop prev/next controls.
func TestRenderSingleSlideNoDesktopControls(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "一条"}},
	})

	if strings.Contains(got, `short-video-page__desktop-controls`) {
		t.Errorf("single slide must not render desktop controls:\n%s", got)
	}

	multi := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{VodID: 1, ID: "1", Title: "一"},
			{VodID: 2, ID: "2", Title: "二"},
		},
	})
	if !strings.Contains(multi, `short-video-page__desktop-controls`) {
		t.Errorf("two slides must render desktop controls:\n%s", multi)
	}
	if !strings.Contains(multi, `<span data-k-short-count>1 / 2</span>`) {
		t.Errorf("desktop count missing:\n%s", multi)
	}
	if !strings.Contains(multi, `data-k-short-prev`) || !strings.Contains(multi, `data-k-short-next`) {
		t.Errorf("desktop prev/next missing:\n%s", multi)
	}
}

// TestRenderPosterPlaceholder locks the v11 poster fallback: an item without a
// usable poster renders the placeholder asset, and the poster-placeholder div
// replaces the vv-image span.
func TestRenderPosterPlaceholder(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "无图"}},
	})

	if !strings.Contains(got, `poster="/theme/lulu/asset/images/placeholder/poster-1.svg"`) {
		t.Errorf("placeholder poster missing from video:\n%s", got)
	}
	if !strings.Contains(got, `class="short-video-page__poster-placeholder" aria-hidden="true"`) {
		t.Errorf("poster-placeholder div missing:\n%s", got)
	}
	if strings.Contains(got, `class="vv-image short-video-page__poster"`) {
		t.Errorf("no-poster item must not render the vv-image poster:\n%s", got)
	}
}

// TestRenderAuthorAndInfo locks the author fallback and the info block: author
// wins over vod_actor, and the title <p> is rendered.
func TestRenderAuthorAndInfo(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items: []Item{
			{VodID: 1, ID: "1", Title: "甲", Author: "张三"},
			{VodID: 2, ID: "2", Title: "乙", VodActor: "李四"},
		},
	})

	if !strings.Contains(got, `<strong>@张三</strong>`) {
		t.Errorf("author line missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong>@李四</strong>`) {
		t.Errorf("vod_actor fallback author missing:\n%s", got)
	}
	if strings.Count(got, `<strong>@`) != 2 {
		t.Errorf("expected exactly two author lines:\n%s", got)
	}
	if !strings.Contains(got, `<p>甲</p>`) || !strings.Contains(got, `<p>乙</p>`) {
		t.Errorf("title <p> missing:\n%s", got)
	}
}

// TestRenderLikeNotHeat is the counter-example locking the like/heat
// distinction: like_count is the rail count and heat is only data-heat, never
// swapped.
func TestRenderLikeNotHeat(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "片", Heat: 9999, LikeCount: 7}},
	})

	if !strings.Contains(got, `data-heat="9999"`) {
		t.Errorf("heat must render on data-heat:\n%s", got)
	}
	if !strings.Contains(got, `data-like-count="7"`) {
		t.Errorf("like_count must render on data-like-count:\n%s", got)
	}
	// The rail <small> following the like button renders like_count (7), never
	// the heat (9999).
	if !strings.Contains(got, `<small>7</small>`) {
		t.Errorf("like rail must render like_count 7:\n%s", got)
	}
	if strings.Contains(got, `<small>9999</small>`) {
		t.Errorf("heat must not leak into the like rail as a count:\n%s", got)
	}
}

// TestRenderFloatingAds locks the v11 floating ad pair: only on the first
// slide, only when >=2 icon1 ads, sliced to 2, with side labels left/right and
// rel/nofollow only when the ad has a URL.
func TestRenderFloatingAds(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "片"}},
		FloatAds: []Ad{
			{URL: "https://a.example", Text: "广告甲", Image: "/ad1.jpg"},
			{URL: "", Note: "广告乙", Image: "/ad2.jpg"},
			{URL: "https://c.example", Text: "广告丙", Image: "/ad3.jpg"},
		},
	})

	if !strings.Contains(got, `class="floating-ad-pair floating-ad-pair--absolute floating-ad-pair--immersive"`) {
		t.Errorf("floating ad pair missing:\n%s", got)
	}
	if !strings.Contains(got, `class="floating-ad-pair__item is-left"`) {
		t.Errorf("left ad item missing:\n%s", got)
	}
	if !strings.Contains(got, `class="floating-ad-pair__item is-right"`) {
		t.Errorf("right ad item missing:\n%s", got)
	}
	// slice(0,2): the third ad must not render.
	if strings.Contains(got, "广告丙") {
		t.Errorf("third float ad must be sliced away:\n%s", got)
	}
	if !strings.Contains(got, `rel="nofollow noopener" data-external-browser-link`) {
		t.Errorf("nofollow rel missing on URL'd ad:\n%s", got)
	}
	// Second ad has empty URL -> href="#", no rel.
	if !strings.Contains(got, `href="#"`) {
		t.Errorf("empty-URL ad must fall back to #:\n%s", got)
	}
}

// TestRenderFloatingAdsGate locks the `_float_ads|length >= 2` gate: a single
// float ad renders no pair.
func TestRenderFloatingAdsGate(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "片"}},
		FloatAds: []Ad{{URL: "https://a.example", Text: "只有一个", Image: "/a.jpg"}},
	})
	if strings.Contains(got, `floating-ad-pair`) {
		t.Errorf("one float ad must not render a pair:\n%s", got)
	}
}

// TestRenderPopupAd locks the v11 popup ad slot: the section always renders,
// is-visible only when a popup ad exists, and the card uses note as the image
// alt.
func TestRenderPopupAd(t *testing.T) {
	noAd := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(noAd, `class="vv-ad-slot"`) {
		t.Errorf("popup slot must always render:\n%s", noAd)
	}
	if strings.Contains(noAd, `class="vv-ad-slot is-visible"`) {
		t.Errorf("no popup ad must not be visible:\n%s", noAd)
	}
	if strings.Contains(noAd, `vv-ad-slot__card`) {
		t.Errorf("no popup ad must not render a card:\n%s", noAd)
	}

	withAd := render(t, Page{
		SiteName: "噜噜视频",
		PopupAds: []Ad{{URL: "https://p.example", Note: "弹窗广告语", Image: "/pop.jpg"}},
	})
	if !strings.Contains(withAd, `class="vv-ad-slot is-visible"`) {
		t.Errorf("popup ad must be visible:\n%s", withAd)
	}
	if !strings.Contains(withAd, `data-slot-code="弹窗广告"`) {
		t.Errorf("popup slot code missing:\n%s", withAd)
	}
	if !strings.Contains(withAd, `alt="弹窗广告语"`) {
		t.Errorf("popup ad image alt must be the note:\n%s", withAd)
	}
	if !strings.Contains(withAd, `src="/pop.jpg"`) {
		t.Errorf("popup ad image missing:\n%s", withAd)
	}
}

// TestRenderEscapesContent is the XSS counter-example: a title/ep/href/
// author/next-cursor carrying markup or quotes must never emit raw markup or a
// script, in both attribute and text contexts.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:   `噜噜<script>alert(1)</script>视频`,
		NextCursor: `x"><script>alert(2)</script>`,
		PrepLead:   `正在准备"><img src=x onerror=alert(3)>`,
		Items: []Item{{
			VodID:  1,
			ID:     "1",
			Title:  `<img src=x onerror=alert(4)>`,
			Ep:     `第"1"集`,
			Href:   `javascript:alert(5)`,
			Author: `<b>作者</b>`,
		}},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("user content with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") {
		t.Errorf("user content with <img> must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `data-title="&lt;img src=x onerror=alert(4)&gt;"`) {
		t.Errorf("escaped title missing from data-title:\n%s", got)
	}
	// Go html/template URL-sanitizes href-like attributes (stricter than v11's
	// e('html_attr')): a javascript: URL is neutralized to #ZgotmplZ.
	if !strings.Contains(got, `data-href="#ZgotmplZ"`) {
		t.Errorf("javascript: href must be neutralized:\n%s", got)
	}
	if strings.Contains(got, `javascript:alert(5)`) {
		t.Errorf("javascript: URL must not be emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "&lt;b&gt;作者&lt;/b&gt;") {
		t.Errorf("escaped author missing:\n%s", got)
	}
}

// TestRenderPositionRegion locks the position live region: always "第 1 条",
// suffixed with the first item title when items exist.
func TestRenderPositionRegion(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜视频",
		Items:    []Item{{VodID: 1, ID: "1", Title: "首条"}},
	})
	if !strings.Contains(got, `data-k-short-position>第 1 条：首条</span>`) {
		t.Errorf("position region with title missing:\n%s", got)
	}

	empty := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(empty, `data-k-short-position`) {
		t.Errorf("empty feed must not render the position live region (v11 else-branch):\n%s", empty)
	}
}

// TestDocTitle locks the <title> composition rule (v11 title block
// "短视频 - {_doc_site}").
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义", SiteName: "噜噜视频"}, "自定义"},
		{"composed", Page{SiteName: "噜噜视频"}, "短视频 - 噜噜视频"},
		{"no-site-name", Page{}, "短视频"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLangFallback locks the <html lang> default: empty renders "zh-Hans",
// explicit renders as given.
func TestLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	en := render(t, Page{SiteName: "Lulu", Lang: "en", Title: "Shorts"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
	if !strings.Contains(en, `<title>Shorts</title>`) {
		t.Errorf("explicit title missing:\n%s", en)
	}
}

// TestItemHelpers locks the per-item resolution helpers.
func TestItemHelpers(t *testing.T) {
	it := Item{PosterURL: "/p.jpg", Pic: "/fallback.jpg", Author: "", VodActor: "演员", VodID: 0, ID: "42", Href: ""}
	if got := it.Poster(); got != "/p.jpg" {
		t.Errorf("Poster() = %q, want /p.jpg", got)
	}
	if got := it.PosterSrc(); got != "/p.jpg" {
		t.Errorf("PosterSrc() = %q, want /p.jpg", got)
	}
	if got := it.AuthorName(); got != "演员" {
		t.Errorf("AuthorName() = %q, want 演员", got)
	}
	if got := it.VodIDOr(); got != 42 {
		t.Errorf("VodIDOr() = %d, want 42", got)
	}
	if got := it.HrefOr(); got != "/short-drama/42" {
		t.Errorf("HrefOr() = %q, want /short-drama/42", got)
	}

	noPic := Item{VodID: 7, ID: "7"}
	if got := noPic.PosterSrc(); got != PlaceholderPoster {
		t.Errorf("PosterSrc() no pic = %q, want %q", got, PlaceholderPoster)
	}
	if got := noPic.VodIDOr(); got != 7 {
		t.Errorf("VodIDOr() = %d, want 7", got)
	}
	if got := noPic.HrefOr(); got != "/short-drama/7" {
		t.Errorf("HrefOr() = %q, want /short-drama/7", got)
	}

	ad := Ad{URL: "https://x", Text: "文案", Note: "备注"}
	if got := ad.Label(); got != "文案" {
		t.Errorf("Label() = %q, want 文案", got)
	}
	if got := ad.HrefOr(); got != "https://x" {
		t.Errorf("HrefOr() = %q, want https://x", got)
	}
	if got := ad.NoteOr(); got != "备注" {
		t.Errorf("NoteOr() = %q, want 备注", got)
	}
	blank := Ad{}
	if got := blank.Label(); got != "广告" {
		t.Errorf("blank Label() = %q, want 广告", got)
	}
	if got := blank.HrefOr(); got != "#" {
		t.Errorf("blank HrefOr() = %q, want #", got)
	}
	if got := blank.NoteOr(); got != "广告" {
		t.Errorf("blank NoteOr() = %q, want 广告", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// field names, and that it round-trips losslessly; a minimal model is {}.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:   "噜噜视频",
		Canonical:  "/short-drama",
		Lang:       "zh-Hans",
		Items:      []Item{{VodID: 1, ID: "1", Title: "片", Ep: "正片", Heat: 10, LikeCount: 2}},
		NextCursor: "abc",
		PrepLead:   "正在准备播放",
		FloatAds:   []Ad{{URL: "https://a", Text: "文案", Image: "/a.jpg"}},
		PopupAds:   []Ad{{URL: "https://p", Note: "备注", Image: "/p.jpg"}},
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "/short-drama"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"canonical":"/short-drama"`,
		`"vod_id":1`,
		`"id":"1"`,
		`"title":"片"`,
		`"heat":10`,
		`"like_count":2`,
		`"next_cursor":"abc"`,
		`"prep_lead":"正在准备播放"`,
		`"float_ads":[{"url":"https://a","text":"文案","image":"/a.jpg"}]`,
		`"popup_ads":[{"url":"https://p","note":"备注","image":"/p.jpg"}]`,
		`"alternates":[{"lang":"zh-Hans","href":"/short-drama"}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-short_drama-index-twig/*.
func TestTemplateName(t *testing.T) {
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(index.html) is nil")
	}
}
