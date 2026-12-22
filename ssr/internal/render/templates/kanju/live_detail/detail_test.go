package live_detail

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// render executes the kanju theme live detail template for p and returns HTML.
func render(t *testing.T, p DetailPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a synthetic live detail page exercising every rendered
// block. It deliberately carries an upstream source URL only as a non-model
// sentinel that must never appear in the output.
func fullPage() DetailPage {
	return DetailPage{
		SiteName:  "看剧站",
		Title:     "央视一套 - 看剧站",
		Canonical: "https://example.test/live/1.html",
		Robots:    "index,follow",
		Lang:      "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "/live/1.html"},
		},
		Live: LiveDetail{
			ID:      1,
			CateID:  2,
			Name:    "央视一套",
			Sub:     "CCTV-1 综合",
			En:      "cctv1",
			Pic:     "https://example.test/upload/cctv1.jpg",
			Blurb:   "一段简介 <b>文字</b> & 更多",
			Content: "详情内容 <b>富文本</b> & 转义",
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
	}
}

// TestLiveDetailDocumentShell locks the kanju theme document shell: a
// standalone HTML document with the default language, the kanju viewport meta
// and the k-page body class (v11 _generic/detail.twig `k-page`).
func TestLiveDetailDocumentShell(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站", Live: LiveDetail{ID: 1, Name: "央视一套"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("kanju theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">`) {
		t.Errorf("kanju theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-page"`) {
		t.Errorf("k-page body class missing:\n%s", got)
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
	if !strings.Contains(got, "<h1 class=\"k-detail__title\">"+escaped) {
		t.Errorf("escaped live name missing from <h1>:\n%s", got)
	}
	if strings.Contains(got, "<频道>") {
		t.Errorf("raw live name markup was not escaped:\n%s", got)
	}
}

// TestLiveDetailBarShell asserts the k-page bar renders the back link to /live
// and the i18n page title "直播详情" (pt_live_detail, zh-Hans).
func TestLiveDetailBarShell(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<a class="k-page__back" href="/live" aria-label="返回">‹</a>`) {
		t.Errorf("back link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">直播详情</span>`) {
		t.Errorf("bar title missing:\n%s", got)
	}
}

// TestLiveDetailTitleFallback asserts TitleOr resolves the document title from
// Title, else live name + site name, else live name alone, else site name.
func TestLiveDetailTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    DetailPage
		want string
	}{
		{"explicit", DetailPage{Title: "T", SiteName: "S", Live: LiveDetail{Name: "N"}}, "T"},
		{"name-site", DetailPage{SiteName: "S", Live: LiveDetail{Name: "N"}}, "N - S"},
		{"name-only", DetailPage{Live: LiveDetail{Name: "N"}}, "N"},
		{"site-only", DetailPage{SiteName: "S"}, "S"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.TitleOr(); got != tc.want {
				t.Errorf("TitleOr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLiveDetailMetadata asserts title, description, canonical, robots and the
// single-default-language hreflang alternates are rendered.
func TestLiveDetailMetadata(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<title>央视一套 - 看剧站</title>`) {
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

// TestLiveDetailHeadMetas asserts the referrer/theme-color/keywords head metas
// (part of the kanju base layout head) are emitted when set.
func TestLiveDetailHeadMetas(t *testing.T) {
	got := render(t, DetailPage{
		Keywords: "直播,央视,频道",
		Live:     LiveDetail{ID: 1, Name: "央视一套"},
	})

	if !strings.Contains(got, `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#111214">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="直播,央视,频道">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}

	// Empty keywords must not render a keywords meta.
	empty := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}})
	if strings.Contains(empty, `<meta name="keywords"`) {
		t.Errorf("empty keywords must not render a keywords meta:\n%s", empty)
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

// TestLiveDetailMetaDescriptionStripsAndTruncates asserts the description is
// derived from blurb by stripping tags and truncating to 150 runes (v11
// `live.blurb|striptags|slice(0,150)`), and that an explicit Description wins.
func TestLiveDetailMetaDescriptionStripsAndTruncates(t *testing.T) {
	long := strings.Repeat("很长的简介", 40) // 200 runes
	got := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套", Blurb: "<b>开头</b>" + long}})

	if strings.Contains(got, "<b>") {
		t.Errorf("tags must be stripped from the derived description:\n%s", got)
	}
	idx := strings.Index(got, `<meta name="description" content="`)
	if idx < 0 {
		t.Fatalf("description meta missing:\n%s", got)
	}
	rest := got[idx+len(`<meta name="description" content="`):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("description meta unterminated:\n%s", got)
	}
	value := rest[:end]
	if n := len([]rune(value)); n != 150 {
		t.Errorf("derived description length = %d runes, want 150", n)
	}
	if !strings.HasPrefix(value, "开头") {
		t.Errorf("derived description should keep the stripped blurb prefix, got %q", value)
	}

	override := render(t, DetailPage{Description: "显式描述", Live: LiveDetail{ID: 1, Name: "央视一套", Blurb: "忽略我"}})
	if !strings.Contains(override, `<meta name="description" content="显式描述">`) {
		t.Errorf("explicit description should override blurb derivation:\n%s", override)
	}
}

// TestLiveDetailPlayerSitePath asserts the player uses the first line's
// site-internal playback path (PlaybackSource.SitePath) as the <video> source.
func TestLiveDetailPlayerSitePath(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<video class="k-live__player" controls playsinline preload="none" src="/api/lives/1/play/1">`) {
		t.Errorf("player must use the first line's site-internal path:\n%s", got)
	}
}

// TestLiveDetailNoSourceURL is the D5 core assertion: the upstream source
// address never appears anywhere in the rendered page — the player, the line
// buttons and every data attribute carry only site-internal paths. The raw
// source address is not a field of the model; this test also asserts the
// hostile sentinel never appears.
func TestLiveDetailNoSourceURL(t *testing.T) {
	const sourceURL = "https://upstream.example/live/cctv1hd.m3u8"
	got := render(t, fullPage())

	if strings.Contains(got, sourceURL) {
		t.Errorf("upstream source URL leaked into the page:\n%s", got)
	}
	if strings.Contains(got, "upstream.example") {
		t.Errorf("upstream host leaked into the page:\n%s", got)
	}
	if strings.Contains(got, ".m3u8") {
		t.Errorf("upstream media URL leaked into the page:\n%s", got)
	}
	if !strings.Contains(got, "/api/lives/1/play/1") {
		t.Errorf("site-internal playback path missing:\n%s", got)
	}
	if !strings.Contains(got, "/api/lives/1/play/3") {
		t.Errorf("second line site-internal path missing:\n%s", got)
	}
}

// TestLiveDetailLines asserts the 播放线路 buttons render with the
// site-internal path, the protocol and the quality-or-线路N label.
func TestLiveDetailLines(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `aria-label="播放线路"`) {
		t.Errorf("lines group aria-label missing:\n%s", got)
	}
	// First line: quality label + is-active + site-internal path.
	if !strings.Contains(got, `class="k-live__line is-active" data-live-url="/api/lives/1/play/1" data-live-protocol="hls">高清</button>`) {
		t.Errorf("first line button missing (quality label):\n%s", got)
	}
	// Second line: no quality -> 线路2 fallback (1-based index).
	if !strings.Contains(got, `data-live-url="/api/lives/1/play/3" data-live-protocol="flv">线路2</button>`) {
		t.Errorf("second line button missing (线路2 fallback):\n%s", got)
	}
}

// TestLiveDetailCategories asserts the 选台器 category tabs render with the
// current category marked active.
func TestLiveDetailCategories(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<h2 class="k-live__picker-title">选台器</h2>`) {
		t.Errorf("picker title missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="k-live__tab is-active" role="tab" data-cate-id="2">卫视</button>`) {
		t.Errorf("active category tab (cate_id=2) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-live__tab" role="tab" data-cate-id="1">央视</button>`) {
		t.Errorf("inactive category tab missing:\n%s", got)
	}
}

// TestLiveDetailChannels asserts the channel list renders with pre-resolved
// links and the current channel marked active with the 正在播放 badge.
func TestLiveDetailChannels(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<li class="k-live__channel is-active">`) {
		t.Errorf("active channel li missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-live__channel-btn" href="/live/1.html" data-live-id="1">`) {
		t.Errorf("current channel link missing:\n%s", got)
	}
	if !strings.Contains(got, `<img src="https://example.test/upload/cctv1.jpg" alt="" loading="lazy">`) {
		t.Errorf("channel logo missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-live__channel-badge">正在播放</span>`) {
		t.Errorf("now-playing badge missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-live__channel-btn" href="/live/3.html" data-live-id="3">`) {
		t.Errorf("other channel link missing:\n%s", got)
	}
}

// TestLiveDetailBlurbContentEscaped asserts blurb and content render as escaped
// plain text (no raw tags) and the info block is omitted when both are empty.
func TestLiveDetailBlurbContentEscaped(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, "一段简介 &lt;b&gt;文字&lt;/b&gt; &amp; 更多") {
		t.Errorf("escaped blurb missing:\n%s", got)
	}
	if !strings.Contains(got, "详情内容 &lt;b&gt;富文本&lt;/b&gt; &amp; 转义") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "<b>文字</b>") || strings.Contains(got, "<b>富文本</b>") {
		t.Errorf("rich text markup must be escaped:\n%s", got)
	}

	empty := render(t, DetailPage{Live: LiveDetail{ID: 1, Name: "央视一套"}})
	if strings.Contains(empty, "k-detail__content") {
		t.Errorf("content block must be absent when empty:\n%s", empty)
	}
}

// TestLiveDetailEmptyState asserts a minimal live (no URLs/categories/channels)
// renders a valid page with a fallback player hint and no lines/tabs/channels,
// still without JavaScript.
func TestLiveDetailEmptyState(t *testing.T) {
	got := render(t, DetailPage{SiteName: "看剧站", Live: LiveDetail{ID: 1, Name: "空态频道"}})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>空态频道 - 看剧站</title>`) {
		t.Errorf("fallback title missing:\n%s", got)
	}
	if !strings.Contains(got, "如加载失败请刷新") {
		t.Errorf("player fail hint should render for no lines:\n%s", got)
	}
	for _, absent := range []string{`class="k-live__lines"`, "k-live__tabs", "k-live__channel-list"} {
		if strings.Contains(got, absent) {
			t.Errorf("empty state must not render %q:\n%s", absent, got)
		}
	}
}

// TestLiveDetailLinkEscaping asserts URLs are context-escaped and unsafe schemes
// are neutralized by html/template (never emitted as executable javascript:).
func TestLiveDetailLinkEscaping(t *testing.T) {
	got := render(t, DetailPage{
		Title:     "链接页",
		Canonical: "https://example.test/live/1.html?a=1&b=2",
		Live: LiveDetail{
			ID:     1,
			CateID: 1,
			Name:   "链接频道",
			Pic:    "https://example.test/pic.jpg?x=1&y=2",
			URLs:   []LiveURL{{Sort: 1, Quality: "源", Protocol: "hls", SitePath: "/api/lives/1/play/1?x=1&y=2"}},
		},
		LiveCategories: []LiveCategory{{ID: 1, Name: "分类"}},
		Channels:       []LiveChannel{{ID: 1, Name: "危险频道", URL: "javascript:alert(1)"}},
	})

	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/live/1.html?a=1&amp;b=2">`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, `data-live-url="/api/lives/1/play/1?x=1&amp;y=2"`) {
		t.Errorf("ampersand in playback path not escaped:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.test/pic.jpg?x=1&amp;y=2"`) {
		t.Errorf("ampersand in cover img src not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestDetailPageJSONContract locks the wire shape the internal page API must
// produce: exact field names and a faithful round-trip. In particular the live
// url entries carry only site_path — no upstream "url" key exists at that level.
func TestDetailPageJSONContract(t *testing.T) {
	p := DetailPage{
		SiteName:  "看剧站",
		Title:     "央视一套 - 看剧站",
		Keywords:  "直播,央视",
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
	want := `{"site_name":"看剧站","title":"央视一套 - 看剧站","keywords":"直播,央视","canonical":"https://example.test/live/1.html","lang":"zh-Hans","alternates":[{"lang":"zh-Hans","href":"/live/1.html"}],"live":{"id":1,"cate_id":2,"name":"央视一套","sub":"CCTV-1 综合","en":"cctv1","pic":"https://example.test/upload/cctv1.jpg","blurb":"简介","urls":[{"sort":1,"quality":"高清","protocol":"hls","site_path":"/api/lives/1/play/1"}]},"live_categories":[{"id":2,"name":"卫视","en":"satellite","pic":""}],"channels":[{"id":1,"name":"央视一套","url":"/live/1.html"}]}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}
	// The exact-match above already locks the shape: a live URL entry carries
	// site_path only (no upstream "url" key at that level); the channel "url"
	// is the pre-resolved site-internal detail link, not an upstream source.

	var back DetailPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestDetailPageJSONZeroShape asserts an empty model still carries the always-
// present live object (never omitted) so the wire shape is stable.
func TestDetailPageJSONZeroShape(t *testing.T) {
	b, err := json.Marshal(DetailPage{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"live":{"id":0,"cate_id":0,"name":""}}`
	if string(b) != want {
		t.Errorf("zero marshal mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestLiveDetailTemplateName locks the lookup name: ParseFS names the template
// by its base name ("detail.html"), which is the exact value the internal page
// API must return in page.Model.Template once the render embed glob includes
// templates/kanju/live_detail/*.html. A rename here breaks render.Render.
func TestLiveDetailTemplateName(t *testing.T) {
	if detailTmpl.Name() != "detail.html" {
		t.Errorf("template base name = %q, want %q", detailTmpl.Name(), "detail.html")
	}
	if detailTmpl.Lookup("detail.html") == nil {
		t.Errorf("Lookup(%q) is nil", "detail.html")
	}
}
