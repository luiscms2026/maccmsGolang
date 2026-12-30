package down

import (
	"strings"
	"testing"
)

func renderDown(t *testing.T, p DownPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderDown(&sb, p); err != nil {
		t.Fatalf("RenderDown: %v", err)
	}
	return sb.String()
}

func sampleDown() DownPage {
	return DownPage{
		SiteName:    "默认站",
		Title:       "影片A第1集下载 - 默认站",
		Description: "影片A下载，剧情简介",
		Keywords:    "影片A",
		Canonical:   "https://example.test/down/1/1/1.html",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates:  []Alternate{{Lang: "en", Href: "https://example.test/en/down/1/1/1.html"}},
		Vod:         DownVod{ID: 1, Name: "影片A", Pic: "/pic/1.jpg", Score: 8.5, Year: 2024, Area: "中国内地", Content: "<p>剧情简介</p>", PlayURL: "/play/1/1/1.html"},
		TypeName:    "动作",
		Source:      DownSource{SID: 1, ShowName: "线路一", Episodes: []DownEpisode{{NID: 1, Name: "第1集", URL: "magnet:?xt=urn:btih:1"}, {NID: 2, Name: "第2集", URL: "magnet:?xt=urn:btih:2"}}},
		Episode:     DownEpisode{NID: 1, Name: "第1集", URL: "magnet:?xt=urn:btih:1"},
		Next:        &DownEpisode{NID: 2, Name: "第2集"},
		DownSources: []DownSource{
			{SID: 1, ShowName: "线路一", Episodes: []DownEpisode{{NID: 1, Name: "第1集", URL: "magnet:?xt=urn:btih:1"}, {NID: 2, Name: "第2集", URL: "magnet:?xt=urn:btih:2"}}},
			{SID: 2, ShowName: "线路二", Episodes: []DownEpisode{{NID: 1, Name: "第1集", Locked: true}}},
		},
		Gate: DownGate{State: "ok"},
	}
}

// TestRenderDownNoJSFirstScreen locks the document shell: title/description/
// keywords/canonical/robots/alternates/og/twitter and no <script>.
func TestRenderDownNoJSFirstScreen(t *testing.T) {
	got := renderDown(t, sampleDown())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<title>影片A第1集下载 - 默认站</title>`) {
		t.Errorf("title missing:\n%s", got)
	}
	if !strings.Contains(got, `content="影片A下载，剧情简介"`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="影片A"`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/down/1/1/1.html">`) {
		t.Errorf("hreflang alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type missing:\n%s", got)
	}
}

// TestRenderDownTitleFallback locks the title rule.
func TestRenderDownTitleFallback(t *testing.T) {
	if got := (DownPage{Title: "显式", Vod: DownVod{Name: "影片"}, Episode: DownEpisode{Name: "第1集"}, SiteName: "站"}).DocumentTitle(); got != "显式" {
		t.Errorf("explicit title = %q", got)
	}
	if got := (DownPage{Vod: DownVod{Name: "影片"}, Episode: DownEpisode{Name: "第1集"}, SiteName: "站"}).DocumentTitle(); got != "影片第1集下载 - 站" {
		t.Errorf("fallback title = %q", got)
	}
}

// TestRenderDownHero locks the vod hero card.
func TestRenderDownHero(t *testing.T) {
	got := renderDown(t, sampleDown())

	if !strings.Contains(got, `<h2 class="title fl">影片A</h2>`) {
		t.Errorf("vod name missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="text_score">8.5</span>`) {
		t.Errorf("score missing:\n%s", got)
	}
	if !strings.Contains(got, `年份：</span>2024`) {
		t.Errorf("year missing:\n%s", got)
	}
	if !strings.Contains(got, `地区：</span>中国内地`) {
		t.Errorf("area missing:\n%s", got)
	}
	if !strings.Contains(got, `类型：</span>动作`) {
		t.Errorf("type missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="bo_tip fr" href="/play/1/1/1.html">播放</a>`) {
		t.Errorf("play button missing:\n%s", got)
	}
}

// TestRenderDownList locks the download list: unlocked episodes render their
// address link, locked episodes render 未解锁.
func TestRenderDownList(t *testing.T) {
	got := renderDown(t, sampleDown())

	if !strings.Contains(got, `href="magnet:?xt=urn:btih:1"`) || !strings.Contains(got, "本地下载") {
		t.Errorf("download address link missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="down-locked-hint">未解锁</span>`) {
		t.Errorf("locked episode hint missing:\n%s", got)
	}
	if !strings.Contains(got, `<h3 class="title">线路一</h3>`) || !strings.Contains(got, `<h3 class="title">线路二</h3>`) {
		t.Errorf("source headings missing:\n%s", got)
	}
}

// TestRenderDownGateClosed locks the copyright notice state.
func TestRenderDownGateClosed(t *testing.T) {
	got := renderDown(t, DownPage{
		SiteName: "默认站",
		Vod:      DownVod{ID: 1, Name: "影片"},
		Gate:     DownGate{State: "closed", CopyrightNotice: "版权方要求关闭"},
	})
	if !strings.Contains(got, "版权方要求关闭") {
		t.Errorf("copyright notice missing:\n%s", got)
	}
	if strings.Contains(got, "本地下载") {
		t.Errorf("download list must not render in the closed state:\n%s", got)
	}
}

// TestRenderDownGateLocked locks the purchase gate state.
func TestRenderDownGateLocked(t *testing.T) {
	got := renderDown(t, DownPage{
		SiteName: "默认站",
		Vod:      DownVod{ID: 1, Name: "影片"},
		Gate:     DownGate{State: "locked", Points: 10},
	})
	if !strings.Contains(got, `可选选择金币单次购买（10金币）`) {
		t.Errorf("purchase points missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lock-buy" href="/user/index">确认购买</a>`) {
		t.Errorf("buy link missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="lock-upgrade" href="/user/upgrade">升级会员</a>`) {
		t.Errorf("upgrade link missing:\n%s", got)
	}
}

// TestRenderDownContentEscaped locks the 剧情介绍 escaped content.
func TestRenderDownContentEscaped(t *testing.T) {
	got := renderDown(t, DownPage{
		SiteName: "默认站",
		Vod:      DownVod{ID: 1, Name: "影片", Content: "<script>alert(1)</script>"},
		Gate:     DownGate{State: "ok"},
	})
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("content script must not be injected:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped content missing:\n%s", got)
	}
}

// TestRenderDownPrevNext locks the prev/next navigation.
func TestRenderDownPrevNext(t *testing.T) {
	got := renderDown(t, sampleDown())
	if !strings.Contains(got, `下一集：第2集`) {
		t.Errorf("next episode link missing:\n%s", got)
	}
	if !strings.Contains(got, "已是第一集") {
		t.Errorf("first-episode hint missing:\n%s", got)
	}
}

// TestRenderDownErrorState locks the controlled error state.
func TestRenderDownErrorState(t *testing.T) {
	got := renderDown(t, DownPage{SiteName: "默认站", Vod: DownVod{ID: 1, Name: "影片"}, Error: "下载地址获取失败"})
	if !strings.Contains(got, `<div class="no-data mac-down-error" role="alert">`) {
		t.Errorf("error container missing:\n%s", got)
	}
	if !strings.Contains(got, "下载地址获取失败") {
		t.Errorf("error text missing:\n%s", got)
	}
	if strings.Contains(got, "downlist") {
		t.Errorf("download content must not render in the error state:\n%s", got)
	}
}

// TestRenderDownEscaping locks ampersand escaping and the verbatim rendering of
// the server-validated download address (magnet/ed2k/thunder — html/template
// would otherwise neutralize the non-http scheme).
func TestRenderDownEscaping(t *testing.T) {
	got := renderDown(t, DownPage{
		SiteName:    "默认站",
		Vod:         DownVod{ID: 1, Name: "张三 & 李四"},
		Canonical:   "https://e.test/down/1/1/1.html?a=1&b=2",
		Gate:        DownGate{State: "ok"},
		DownSources: []DownSource{{SID: 1, Episodes: []DownEpisode{{NID: 1, Name: "第1集", URL: "magnet:?xt=urn:btih:abc"}}}},
	})
	if !strings.Contains(got, "张三 &amp; 李四") {
		t.Errorf("ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, "href=\"magnet:?xt=urn:btih:abc\"") {
		t.Errorf("magnet download address must render verbatim:\n%s", got)
	}
	if strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("validated download address must not be neutralized:\n%s", got)
	}
}

// TestRenderDownGateDefault locks the ok default.
func TestRenderDownGateDefault(t *testing.T) {
	if got := (DownGate{}).StateOr(); got != "ok" {
		t.Errorf("empty gate state = %q", got)
	}
	if got := (DownGate{State: "closed"}).IsClosed(); !got {
		t.Errorf("closed state not detected")
	}
}
