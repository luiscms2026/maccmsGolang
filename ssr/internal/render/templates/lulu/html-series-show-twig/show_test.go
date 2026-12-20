package seriesshow

import (
	"encoding/json"
	"html"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p ShowPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// fullPage returns a populated armed-player page for positive-path assertions.
func fullPage() ShowPage {
	return ShowPage{
		SiteName:      "噜噜视频",
		Description:   "合成剧集简介",
		Keywords:      "剧集,连续剧",
		Canonical:     "/series/7",
		Robots:        "index,follow",
		Lang:          "zh-Hans",
		PlayName:      "在线观看",
		DetailName:    "详情",
		SeriesID:      7,
		SeriesTitle:   "合成测试剧",
		SeriesBlurb:   "剧情 <b>简介</b> 文字",
		SeriesUpdated: 12,
		SeriesTotalEp: 24,
		SeriesIsEnd:   true,
		SeriesNID:     2,
		SeriesSID:     1,
		Vod:           Vod{ID: 7, Name: "合成测试剧", Pic: "https://example.test/poster/7.jpg"},
		Episodes: []Episode{
			{NID: 1, Name: "第一集", Title: "第1集 开端", Href: "/series/7?ep=1", URL: "https://example.test/e/1.mp4"},
			{NID: 2, Name: "第二集", Title: "第2集 出发", Href: "/series/7?ep=2", URL: "https://example.test/e/2.mp4"},
			{NID: 3, Name: "第三集", Title: "第3集 决斗", Href: "/series/7?ep=3", URL: "https://example.test/e/3.mp4"},
		},
		Current: &Episode{NID: 2, Name: "第二集", Title: "第2集 出发", Href: "/series/7?ep=2"},
		Prev:    &Episode{NID: 1, Name: "第一集", Title: "第1集 开端", Href: "/series/7?ep=1"},
		Next:    &Episode{NID: 3, Name: "第三集", Title: "第3集 决斗", Href: "/series/7?ep=3"},
		PlaySources: []PlaySource{
			{SID: 1, Flag: "play", Server: "线路一", URLs: []SourceURL{{NID: 1, Name: "第1集", URL: "https://example.test/e/1.mp4"}}},
		},
		PlayerAaaa: PlayerAaaa{
			Flag: "play", Encrypt: 0, Trysee: 0, Points: 0,
			Link: "/series/7?ep={nid}",
			URL:  "https://example.test/e/2.mp4",
			From: "play", Server: "线路一",
			ID: 7, SID: 1, NID: 2,
			VodData: PlayerVodData{VodName: "合成测试剧"},
		},
		PlayerConfig: map[string]any{"flag": "play", "width": "100%"},
		IconAds: []AdItem{
			{URL: "https://ad.example/1", Image: "https://ad.example/1.jpg", Label: "广告一"},
			{URL: "https://ad.example/2", Image: "", Label: "无图"},
			{URL: "", Image: "https://ad.example/3.jpg", Label: "无链"},
		},
	}
}

func TestRenderSeriesShowNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>合成测试剧在线观看 - 噜噜视频</title>`) {
		t.Errorf("play-suffix title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成剧集简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="/series/7">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
}

func TestRenderSeriesShowPlayerArmed(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `class="vv-video-player is-armed" data-lulu-series-player`) {
		t.Errorf("armed player shell missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lulu-series-poster role="button" tabindex="0" aria-label="播放"`) {
		t.Errorf("armed poster (role=button) missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-artplayer`) {
		t.Errorf("artplayer mount missing:\n%s", got)
	}
	if !strings.Contains(got, `<noscript><p class="k-apt__fallback">播放器需要启用 JavaScript。</p></noscript>`) {
		t.Errorf("noscript fallback missing:\n%s", got)
	}

	// The three JSON islands must be valid JSON once the html attribute
	// entities are decoded.
	aaaa := extractAttr(t, got, "data-k-player-aaaa=")
	var back PlayerAaaa
	if err := json.Unmarshal([]byte(aaaa), &back); err != nil {
		t.Fatalf("data-k-player-aaaa is not valid JSON: %v\nraw=%q", err, aaaa)
	}
	if back.URL != "https://example.test/e/2.mp4" || back.ID != 7 || back.NID != 2 {
		t.Errorf("player payload mismatch: %+v", back)
	}

	cfg := extractAttr(t, got, "data-k-parse-config=")
	var cfgBack map[string]any
	if err := json.Unmarshal([]byte(cfg), &cfgBack); err != nil {
		t.Fatalf("data-k-parse-config is not valid JSON: %v\nraw=%q", err, cfg)
	}

	sources := extractAttr(t, got, "data-k-sources=")
	var srcBack []PlaySource
	if err := json.Unmarshal([]byte(sources), &srcBack); err != nil {
		t.Fatalf("data-k-sources is not valid JSON: %v\nraw=%q", err, sources)
	}
	if len(srcBack) != 1 || srcBack[0].SID != 1 {
		t.Errorf("sources payload mismatch: %+v", srcBack)
	}
}

// extractAttr returns the single-quoted value of the named data attribute,
// html-unescaped, so tests can parse it back as JSON.
func extractAttr(t *testing.T, got, key string) string {
	t.Helper()
	i := strings.Index(got, key)
	if i < 0 {
		t.Fatalf("attribute %q missing:\n%s", key, got)
	}
	i += len(key)
	if got[i] != '\'' {
		t.Fatalf("attribute %q is not single-quoted:\n%s", key, got)
	}
	j := strings.IndexByte(got[i+1:], '\'')
	if j < 0 {
		t.Fatalf("attribute %q unterminated:\n%s", key, got)
	}
	return html.UnescapeString(got[i+1 : i+1+j])
}

func TestRenderSeriesShowNoPlayer(t *testing.T) {
	p := fullPage()
	p.PlayerAaaa = PlayerAaaa{}
	p.PlaySources = nil
	got := render(t, p)

	if strings.Contains(got, "is-armed") || strings.Contains(got, "data-k-artplayer") {
		t.Errorf("unarmed page must not render the player mount:\n%s", got)
	}
	if strings.Contains(got, "data-lulu-series-poster role=") {
		t.Errorf("unarmed poster must not carry role=button:\n%s", got)
	}
	// Unarmed page uses the detail_name suffix ("_详情").
	if !strings.Contains(got, `<title>合成测试剧_详情 - 噜噜视频</title>`) {
		t.Errorf("detail-suffix title missing:\n%s", got)
	}
}

func TestRenderSeriesShowMissing(t *testing.T) {
	got := render(t, ShowPage{
		SiteName:      "噜噜视频",
		SeriesMissing: true,
		SeriesTitle:   "",
	})

	if !strings.Contains(got, `<h1>剧集不存在或已下架</h1>`) {
		t.Errorf("missing heading missing:\n%s", got)
	}
	if strings.Contains(got, "series-detail__controls") {
		t.Errorf("missing state must not render episode controls:\n%s", got)
	}
	if strings.Contains(got, "series-detail__episodes") {
		t.Errorf("missing state must not render the episode grid:\n%s", got)
	}
	if strings.Contains(got, "已更新") {
		t.Errorf("missing state must not render the update summary:\n%s", got)
	}
}

func TestRenderSeriesShowEpisodeGrid(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `已更新 12 / 24 集`) {
		t.Errorf("update summary missing:\n%s", got)
	}
	if !strings.Contains(got, ` · 已完结`) {
		t.Errorf("is_end badge missing:\n%s", got)
	}
	if !strings.Contains(got, `选集 <span>（3）</span>`) {
		t.Errorf("episode count missing:\n%s", got)
	}
	if !strings.Contains(got, `class="is-selected"`+"\n                   hx-boost=\"false\"\n                   data-lulu-series-ep\n                   aria-current=\"true\"") {
		t.Errorf("current episode is-selected/aria-current missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/series/7?ep=1"`) {
		t.Errorf("episode link missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="series-detail__episode-title">第2集 出发</p>`) {
		t.Errorf("current episode title missing:\n%s", got)
	}
	// 上一集/下一集 are real links.
	if !strings.Contains(got, `<a href="/series/7?ep=1" hx-boost="false" data-lulu-series-ep>上一集</a>`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/series/7?ep=3" hx-boost="false" data-lulu-series-ep>下一集</a>`) {
		t.Errorf("next link missing:\n%s", got)
	}
}

func TestRenderSeriesShowEmptyEpisodes(t *testing.T) {
	p := fullPage()
	p.Episodes = nil
	p.Current = nil
	p.Prev = nil
	p.Next = nil
	got := render(t, p)

	if !strings.Contains(got, `<span class="series-detail__episodes-empty">暂无选集</span>`) {
		t.Errorf("empty episodes placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" disabled>上一集</button>`) {
		t.Errorf("disabled prev button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" disabled>下一集</button>`) {
		t.Errorf("disabled next button missing:\n%s", got)
	}
	if strings.Contains(got, "series-detail__episode-title") {
		t.Errorf("no current episode must not render an episode-title line:\n%s", got)
	}
}

func TestRenderSeriesShowPosterFallback(t *testing.T) {
	p := fullPage()
	p.Vod.Pic = ""
	p.Vod.PicThumb = "https://example.test/poster/7-thumb.jpg"
	got := render(t, p)
	if !strings.Contains(got, `background-image:url('https://example.test/poster/7-thumb.jpg')`) {
		t.Errorf("poster thumb fallback missing:\n%s", got)
	}

	empty := fullPage()
	empty.Vod.Pic = ""
	empty.Vod.PicThumb = ""
	gotEmpty := render(t, empty)
	if !strings.Contains(gotEmpty, `vv-video-player__poster vv-video-player__poster--empty`) {
		t.Errorf("empty poster state missing:\n%s", gotEmpty)
	}
}

func TestRenderSeriesShowIconAds(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `data-lulu-series-icons aria-label="剧集广告"`) {
		t.Errorf("icon ads slot missing:\n%s", got)
	}
	// Only rows with both image and link render; the label-less row falls back
	// to "广告".
	if !strings.Contains(got, `href="https://ad.example/1"`) {
		t.Errorf("ad link missing:\n%s", got)
	}
	if strings.Contains(got, "https://ad.example/2") || strings.Contains(got, "https://ad.example/3.jpg") {
		t.Errorf("ads missing image or link must be filtered out:\n%s", got)
	}

	none := fullPage()
	none.IconAds = nil
	if strings.Contains(render(t, none), "data-lulu-series-icons") {
		t.Errorf("empty icon ads must not render the slot")
	}
}

func TestRenderSeriesShowEscapesContent(t *testing.T) {
	p := fullPage()
	p.SeriesTitle = `剧集 <img src=x onerror=alert(1)> "标题" & 续`
	p.SeriesBlurb = `<script>alert(1)</script> 简介 & 更多`
	p.SiteName = "噜噜<script>alert(2)</script>视频"
	p.Vod.Pic = "https://example.test/poster/7.jpg"
	p.PlayerAaaa.URL = "https://example.test/e/2.mp4?' onclick=alert(3)"
	p.PlayerAaaa.VodData.VodName = "片名 </script><script>alert(4)</script>"
	got := render(t, p)

	if strings.Contains(strings.ToLower(got), "<script>") {
		t.Errorf("inline <script> injected through title/blurb/site-name:\n%s", got)
	}
	if strings.Contains(got, "<img src=x onerror") {
		t.Errorf("title <img> was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "剧集 &lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "alert(1)</script>") && !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("blurb tags were not stripped/escaped:\n%s", got)
	}
	// Blurb strips tags then escapes; the remaining "&" is entity-escaped.
	if !strings.Contains(got, " 简介 &amp; 更多") {
		t.Errorf("stripped+escaped blurb missing:\n%s", got)
	}
	// The JSON island must still be valid and not break out of the attribute.
	aaaa := extractAttr(t, got, "data-k-player-aaaa=")
	var back PlayerAaaa
	if err := json.Unmarshal([]byte(aaaa), &back); err != nil {
		t.Fatalf("player JSON with quote/apostrophe broke out of attribute: %v\nraw=%q", err, aaaa)
	}
	if back.VodData.VodName != "片名 </script><script>alert(4)</script>" {
		t.Errorf("player vod_name round-trip mismatch: %q", back.VodData.VodName)
	}
}

func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    ShowPage
		want string
	}{
		{"explicit-title", ShowPage{Title: "SEO 标题", SeriesTitle: "剧名", SiteName: "噜噜视频"}, "SEO 标题"},
		{"play-suffix", ShowPage{SeriesTitle: "剧名", PlayName: "在线观看", SiteName: "噜噜视频", PlayerAaaa: PlayerAaaa{URL: "https://e/1.mp4"}}, "剧名在线观看 - 噜噜视频"},
		{"detail-suffix", ShowPage{SeriesTitle: "剧名", DetailName: "详情", SiteName: "噜噜视频"}, "剧名_详情 - 噜噜视频"},
		{"no-title", ShowPage{SiteName: "噜噜视频"}, "剧集详情 - 噜噜视频"},
		{"no-site", ShowPage{SeriesTitle: "剧名", PlayName: "在线观看", PlayerAaaa: PlayerAaaa{URL: "https://e/1.mp4"}}, "剧名在线观看"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestRenderSeriesShowLangFallback(t *testing.T) {
	got := render(t, ShowPage{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, ShowPage{SiteName: "Lulu", Lang: "en", SeriesTitle: "Series A"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

func TestPageJSONContract(t *testing.T) {
	p := fullPage()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"series_id":7`,
		`"series_title":"合成测试剧"`,
		`"series_is_end":true`,
		`"series_nid":2`,
		`"series_episodes":[{"nid":1,"name":"第一集","title":"第1集 开端","href":"/series/7?ep=1","url":"https://example.test/e/1.mp4"}`,
		`"player_aaaa":{"flag":"play"`,
		`"play_name":"在线观看"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back ShowPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// The entity structs are always present in the wire shape (matching the
	// sibling vod_detail/art_detail entities), so a minimal page still carries
	// "vod" and "player_aaaa".
	min, err := json.Marshal(ShowPage{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	for _, want := range []string{`"vod":{}`, `"player_aaaa":{"vod_data":{}}`} {
		if !strings.Contains(string(min), want) {
			t.Errorf("minimal ShowPage = %s, missing %s", min, want)
		}
	}
}

func TestTemplateName(t *testing.T) {
	if showTmpl.Lookup("show.html") == nil {
		t.Errorf("Lookup(show.html) is nil")
	}
}
