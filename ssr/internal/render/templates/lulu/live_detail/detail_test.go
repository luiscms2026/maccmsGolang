package live_detail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the lulu live detail template for p and returns HTML.
func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic lulu live detail page exercising every rendered
// block. It deliberately carries an upstream source URL only as a non-model
// sentinel that must never appear in the output.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:  "噜噜视频",
		Title:     "央视一套 - 噜噜视频",
		Canonical: "https://example.test/live/1.html",
		Robots:    "index,follow",
		Lang:      "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/live/1.html"},
		},
		Live: LiveDetail{
			ID:     1,
			CateID: 2,
			Name:   "央视一套",
			Sub:    "CCTV-1 综合",
			En:     "cctv1",
			Pic:    "https://example.test/upload/cctv1.jpg",
			Blurb:  "一段简介 <b>文字</b> & 更多",
			URLs: []LiveURL{
				{Sort: 1, Quality: "高清", Protocol: "hls", SitePath: "/api/lives/1/play/1"},
				{Sort: 3, Protocol: "flv", SitePath: "/api/lives/1/play/3"},
			},
		},
		LiveCategories: []LiveCategory{
			{ID: 1, Name: "央视", En: "cctv", Pic: ""},
			{ID: 2, Name: "卫视", En: "satellite", Pic: ""},
		},
		Channels: []LiveChannel{
			{ID: 1, Name: "央视一套", Pic: "https://example.test/upload/cctv1.jpg", URL: "/live/1.html"},
			{ID: 3, Name: "央视三套", URL: "/live/3.html"},
		},
		FloatAds:  []AdItem{{URL: "https://example.test/float", Label: "浮窗广告", Image: "https://example.test/float.jpg"}},
		BannerAds: []AdItem{{URL: "https://example.test/banner", Label: "横幅广告", Image: "https://example.test/banner.jpg"}},
	}
}

// TestLiveDetailDocumentShell locks the lulu document shell: a standalone HTML
// document with the lulu theme viewport/referrer/theme-color and the
// vv-page-layout live-page wrapper carrying data-live-id.
func TestLiveDetailDocumentShell(t *testing.T) {
	got := render(t, DetailPage{SiteName: "噜噜视频", Live: LiveDetail{ID: 1, Name: "央视一套"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("lulu document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("lulu viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("lulu referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("lulu theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="vv-page-layout live-page"`) {
		t.Errorf("live-page wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `data-live-id="1"`) {
		t.Errorf("live-page data-live-id missing:\n%s", got)
	}
}

// TestLiveDetailNoJSFirstScreen asserts the page is a standalone document whose
// title and live name are server-rendered and escaped, with no <script>
// dependency at all.
func TestLiveDetailNoJSFirstScreen(t *testing.T) {
	const name = `合成 <频道> "标题" & 详情`
	got := render(t, DetailPage{Title: "合成标题", Live: LiveDetail{ID: 1, Name: name}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escaped = "合成 &lt;频道&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<h1>"+escaped+"</h1>") {
		t.Errorf("escaped live name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<频道>") {
		t.Errorf("raw live name markup was not escaped:\n%s", got)
	}
}

// TestLiveDetailTitleFallback asserts DocTitle resolves the document title from
// Title, else live name + site name, else site name / bare name alone.
func TestLiveDetailTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    DetailPage
		want string
	}{
		{"explicit", DetailPage{Title: "T", SiteName: "S", Live: LiveDetail{Name: "N"}}, "T"},
		{"name-site", DetailPage{SiteName: "S", Live: LiveDetail{Name: "N"}}, "N - S"},
		{"name-only", DetailPage{Live: LiveDetail{Name: "N"}}, "N"},
		{"site-only", DetailPage{SiteName: "S"}, "直播详情 - S"},
		{"empty", DetailPage{}, "直播详情"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.DocTitle(); got != tc.want {
				t.Errorf("DocTitle() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLiveDetailMetadata asserts title, description, canonical, robots and the
// single-default-language hreflang alternates are rendered.
func TestLiveDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>央视一套 - 噜噜视频</title>`) {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="一段简介 文字 &amp; 更多">`) {
		t.Errorf("derived description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live/1.html">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/live/1.html">`) {
		t.Errorf("default-language alternate missing:\n%s", got)
	}
}

// TestLiveDetailAlternatesSingleLanguage asserts alternates render exactly the
// entries the model carries and, per v11, live is single-language so the list
// holds only the default language.
func TestLiveDetailAlternatesSingleLanguage(t *testing.T) {
	got := render(t, fullPage())
	if n := strings.Count(got, "rel=\"alternate\""); n != 1 {
		t.Errorf("expected exactly 1 alternate link, got %d:\n%s", n, got)
	}

	empty := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}})
	if strings.Contains(empty, "rel=\"alternate\"") {
		t.Errorf("alternate link must be absent when model has none:\n%s", empty)
	}
}

// TestLiveDetailSubFallback asserts the header subtitle is live.sub when set,
// else the blurb stripped of tags and truncated to 80 runes (v11 `_sub` block).
func TestLiveDetailSubFallback(t *testing.T) {
	// Sub wins over blurb.
	if got := (DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套", Sub: "CCTV-1 综合", Blurb: "<b>忽略</b>"}}).Sub(); got != "CCTV-1 综合" {
		t.Errorf("Sub() = %q, want %q", got, "CCTV-1 综合")
	}

	// Sub empty → blurb stripped + truncated to 80 runes.
	long := strings.Repeat("很长的简介", 40) // 200 runes
	sub := (DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套", Blurb: "<b>开头</b>" + long}}).Sub()
	if strings.Contains(sub, "<b>") {
		t.Errorf("tags must be stripped from the derived subtitle: %q", sub)
	}
	if n := len([]rune(sub)); n != 80 {
		t.Errorf("derived subtitle length = %d runes, want 80: %q", n, sub)
	}
	if !strings.HasPrefix(sub, "开头") {
		t.Errorf("derived subtitle should keep the stripped blurb prefix, got %q", sub)
	}

	// Both empty → the header falls back to the display name.
	got := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}})
	if !strings.Contains(got, "<span>央视一套</span>") {
		t.Errorf("subtitle should fall back to the live name:\n%s", got)
	}
}

// TestLiveDetailPlayerSitePath asserts the player uses the first line's
// site-internal playback path (PlaybackSource.SitePath) as the native <video>
// src and the data-live-url, and carries the lulu poster.
func TestLiveDetailPlayerSitePath(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `id="live-player-1"`) {
		t.Errorf("lulu player video id missing:\n%s", got)
	}
	if !strings.Contains(got, `src="/api/lives/1/play/1"`) {
		t.Errorf("player must use the first line's site-internal path:\n%s", got)
	}
	if !strings.Contains(got, `data-live-url="/api/lives/1/play/1"`) {
		t.Errorf("player data-live-url must be the site-internal path:\n%s", got)
	}
	if !strings.Contains(got, `data-live-protocol="hls"`) {
		t.Errorf("player data-live-protocol missing:\n%s", got)
	}
	if !strings.Contains(got, `poster="https://example.test/upload/cctv1.jpg"`) {
		t.Errorf("player poster missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="stripcash-player__live"><i></i> LIVE</span>`) {
		t.Errorf("lulu LIVE badge missing:\n%s", got)
	}
}

// TestLiveDetailNoSourceURL is the D5 core assertion: the upstream source
// address never appears anywhere in the rendered page — the player, the line
// buttons and every data attribute carry only site-internal paths.
func TestLiveDetailNoSourceURL(t *testing.T) {
	const sourceURL = "https://upstream.example/live/cctv1hd.m3u8"
	got := render(t, fullPage())

	if strings.Contains(got, sourceURL) {
		t.Errorf("upstream source URL leaked into the page:\n%s", got)
	}
	if strings.Contains(got, "upstream.example") {
		t.Errorf("upstream host leaked into the page:\n%s", got)
	}
	if !strings.Contains(got, "/api/lives/1/play/1") {
		t.Errorf("site-internal playback path missing:\n%s", got)
	}
	if !strings.Contains(got, "/api/lives/1/play/3") {
		t.Errorf("second line site-internal path missing:\n%s", got)
	}
}

// TestLiveDetailLines asserts the 播放线路 buttons render only when more than
// one line exists (v11 `_urls|length > 1`), with the site-internal path, the
// protocol and the quality-or-线路N label.
func TestLiveDetailLines(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="live-page__lines" role="group" aria-label="播放线路">`) {
		t.Errorf("lines group missing:\n%s", got)
	}
	if !strings.Contains(got, `data-live-url="/api/lives/1/play/1"`) {
		t.Errorf("first line button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-live-protocol="hls"`) {
		t.Errorf("first line protocol missing:\n%s", got)
	}
	if !strings.Contains(got, `data-live-url="/api/lives/1/play/3"`) {
		t.Errorf("second line button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-live-protocol="flv"`) {
		t.Errorf("second line protocol missing:\n%s", got)
	}
	if !strings.Contains(got, "高清") {
		t.Errorf("quality line label missing:\n%s", got)
	}
	if !strings.Contains(got, "线路2") {
		t.Errorf("线路2 fallback label missing:\n%s", got)
	}

	// A single line must not render the line switcher (v11 `length > 1`).
	single := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套", URLs: []LiveURL{{Sort: 1, Quality: "高清", Protocol: "hls", SitePath: "/api/lives/1/play/1"}}}})
	if strings.Contains(single, `class="live-page__lines"`) {
		t.Errorf("line switcher must be absent with a single line:\n%s", single)
	}
}

// TestLiveDetailRelatedChannels asserts the 更多直播 / 同分类频道 selector
// renders the first 12 channels with pre-resolved links and the current
// channel marked active.
func TestLiveDetailRelatedChannels(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<section class="live-page__related" aria-label="同分类频道">`) {
		t.Errorf("related section missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="live-page__related-title">更多直播</h2>`) {
		t.Errorf("related title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="live-page__related-item is-active"`) {
		t.Errorf("active channel item missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/1.html" title="央视一套"`) {
		t.Errorf("current channel link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/live/3.html" title="央视三套"`) {
		t.Errorf("other channel link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/cctv1.jpg" alt="" loading="lazy" decoding="async">`) {
		t.Errorf("channel cover image missing:\n%s", got)
	}
}

// TestLiveDetailChannelListCapped asserts only the first 12 channels render
// (v11 `channels|slice(0, 12)`), even when the caller passes more.
func TestLiveDetailChannelListCapped(t *testing.T) {
	ch := make([]LiveChannel, 20)
	for i := range ch {
		ch[i] = LiveChannel{ID: uint32(i + 1), Name: "频道", URL: "/live/1.html"}
	}
	got := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}, Channels: ch})
	if n := strings.Count(got, `class="live-page__related-item`); n != 12 {
		t.Errorf("expected 12 related items, got %d:\n%s", n, got)
	}
}

// TestLiveDetailEscaping asserts title/name/sub and attribute values are
// context-escaped, and unsafe URL schemes are neutralized by html/template.
func TestLiveDetailEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Title:     "链接页",
		Canonical: "https://example.test/live/1.html?a=1&b=2",
		Live: LiveDetail{
			ID:     1,
			CateID: 1,
			Name:   `链接 <频道> & "直播"`,
			Pic:    "https://example.test/pic.jpg?x=1&y=2",
			URLs:   []LiveURL{{Sort: 1, Quality: "源", Protocol: "hls", SitePath: "/api/lives/1/play/1?x=1&y=2"}},
		},
		Channels: []LiveChannel{{ID: 1, Name: "危险频道", URL: "javascript:alert(1)"}},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live/1.html?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="/api/lives/1/play/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in playback path not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// The escaped live name appears in the h1.
	if !strings.Contains(got, "链接 &lt;频道&gt; &amp; &#34;直播&#34;") {
		t.Errorf("escaped live name missing:\n%s", got)
	}
}

// TestLiveDetailEmptyState asserts a minimal live (no URLs/categories/channels/
// ads) renders a valid page with the lulu "暂无可用线路" hint and placeholder
// floating ads, still without JavaScript and without error.
func TestLiveDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "噜噜视频", Live: LiveDetail{ID: 1, Name: "空态频道"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>空态频道 - 噜噜视频</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "暂无可用线路") {
		t.Errorf("empty player hint should render for no lines:\n%s", got)
	}
	for _, absent := range []string{`class="live-page__lines"`, "live-page__related", `class="k-ads-banner1"`} {
		if strings.Contains(got, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, got)
		}
	}
	// The floating-ad-pair placeholder pair always renders (two items).
	if n := strings.Count(got, `class="floating-ad-pair__item`); n != 2 {
		t.Errorf("empty state must render 2 placeholder floating ad items, got %d:\n%s", n, got)
	}
}

// TestLiveDetailAds asserts the foot banner and floating ads render with
// escaped, structured AdItem data (v11 theme_ads.twig banner1/icon1 slots).
func TestLiveDetailAds(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="live-page__foot-ad">`) {
		t.Errorf("foot-ad container missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-ads-banner1" data-k-theme-ads="banner1" aria-label="广告"`) {
		t.Errorf("banner1 slot missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/banner"`) {
		t.Errorf("banner ad link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="floating-ad-pair__item is-left"`) {
		t.Errorf("floating left ad missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/float"`) {
		t.Errorf("floating ad link missing:\n%s", got)
	}

	// No banner ads → foot-ad omitted.
	noBanner := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}})
	if strings.Contains(noBanner, `class="live-page__foot-ad"`) {
		t.Errorf("foot-ad must be absent when there are no banner ads:\n%s", noBanner)
	}
}

// TestLiveDetailIcons asserts the icon.twig widget renders inline SVGs for the
// back, player controls and ad close buttons.
func TestLiveDetailIcons(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"`) {
		t.Errorf("back chevronL icon (16px) missing:\n%s", got)
	}
	if !strings.Contains(got, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"`) {
		t.Errorf("player control icon (20px) missing:\n%s", got)
	}
	if !strings.Contains(got, `width="13" height="13"`) {
		t.Errorf("ad close icon (13px) missing:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a faithful round-trip.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:  "噜噜视频",
		Title:     "央视一套 - 噜噜视频",
		Canonical: "https://example.test/live/1.html",
		Lang:      "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/live/1.html"},
		},
		Live: LiveDetail{
			ID:     1,
			CateID: 2,
			Name:   "央视一套",
			Sub:    "CCTV-1 综合",
			En:     "cctv1",
			Pic:    "https://example.test/upload/cctv1.jpg",
			Blurb:  "简介",
			URLs: []LiveURL{
				{Sort: 1, Quality: "高清", Protocol: "hls", SitePath: "/api/lives/1/play/1"},
			},
		},
		LiveCategories: []LiveCategory{{ID: 2, Name: "卫视", En: "satellite", Pic: ""}},
		Channels:       []LiveChannel{{ID: 1, Name: "央视一套", Pic: "", URL: "/live/1.html"}},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"噜噜视频","title":"央视一套 - 噜噜视频","canonical":"https://example.test/live/1.html","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/live/1.html"}],"live":{"id":1,"cate_id":2,"name":"央视一套","sub":"CCTV-1 综合","en":"cctv1","pic":"https://example.test/upload/cctv1.jpg","blurb":"简介","urls":[{"sort":1,"quality":"高清","protocol":"hls","site_path":"/api/lives/1/play/1"}]},"live_categories":[{"id":2,"name":"卫视","en":"satellite","pic":""}],"channels":[{"id":1,"name":"央视一套","url":"/live/1.html"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestLiveDetailTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), which is the exact value the internal page
// API must return in page.Model.Template once the render embed glob includes
// templates/lulu/live_detail/*.html. A rename here breaks render.Render.
func TestLiveDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}

// TestTakeBounds locks the bounded slice helper used by ChannelList/FloatAdList.
func TestTakeBounds(t *testing.T) {
	if got := take([]int{1, 2, 3}, 2); len(got) != 2 {
		t.Errorf("take should cap to n: %v", got)
	}
	if got := take([]int{1, 2}, 5); len(got) != 2 {
		t.Errorf("take should not grow the slice: %v", got)
	}
	if got := take([]int(nil), 5); got != nil {
		t.Errorf("take(nil) should stay nil: %v", got)
	}
	if got := take([]int{1, 2, 3}, 0); len(got) != 3 {
		t.Errorf("take with n<=0 should return the whole slice: %v", got)
	}
}
