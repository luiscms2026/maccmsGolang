package play

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderPage(t *testing.T, p PlayPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func renderPlayer(t *testing.T, p PlayPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderPlayer(&sb, p); err != nil {
		t.Fatalf("RenderPlayer: %v", err)
	}
	return sb.String()
}

func samplePage() PlayPage {
	return PlayPage{
		SiteName:    "默认站",
		Lang:        "zh-Hans",
		Title:       "合成影片第1集 - 默认站",
		PlayName:    "在线播放",
		Description: "合成影片的描述",
		Keywords:    "电影,动作",
		Canonical:   "https://example.test/play/1/1/1",
		Robots:      "index,follow",
		Vod: Vod{
			ID:       1,
			Name:     "合成影片",
			Pic:      "https://example.test/pic.jpg",
			Year:     "2026",
			Area:     "大陆",
			Score:    8.5,
			Classes:  []string{"动作", "科幻"},
			Director: "张导",
			Actor:    "李演",
			Content:  "这是剧情介绍",
			TypeName: "动作片",
			PlaySources: []Source{
				{SID: 1, ShowName: "线路一", From: "dplayer", Note: "高清", Episodes: []Episode{
					{NID: 1, Name: "第1集", Href: "/play/1/1/1"},
					{NID: 2, Name: "第2集", Href: "/play/1/1/2"},
				}},
				{SID: 2, ShowName: "线路二", From: "videojs", Href: "/play/1/2/1", Episodes: []Episode{
					{NID: 1, Name: "第1集", Href: "/play/1/2/1"},
				}},
			},
			DownSources: []DownSource{{SID: 1, ShowName: "下载一", Href: "/down/1/1/1"}},
		},
		Source: Source{SID: 1, ShowName: "线路一", From: "dplayer", Note: "高清", Tip: "在线播放", Href: "/play/1/1/1", Episodes: []Episode{
			{NID: 1, Name: "第1集", URL: "https://cdn.example/1.mp4", Href: "/play/1/1/1"},
			{NID: 2, Name: "第2集", URL: "https://cdn.example/2.mp4", Href: "/play/1/1/2"},
		}},
		Episode:  Episode{NID: 1, Name: "第1集", URL: "https://cdn.example/1.mp4", Href: "/play/1/1/1"},
		Prev:     nil,
		Next:     &Episode{NID: 2, Name: "第2集", Href: "/play/1/1/2"},
		Gate:     Gate{State: GateOK},
		PlayerJS: "/player/dplayer.js",
	}
}

// TestPlayDocumentShell locks the default theme play page document shell: a
// standalone HTML document with the zh-Hans lang, viewport, theme-color and
// referrer meta inherited from the v11 default base layout + webapp_head.
func TestPlayDocumentShell(t *testing.T) {
	got := renderPage(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default theme document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="viewport" content="width=device-width, initial-scale=1.0">`) {
		t.Errorf("default theme viewport meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#40cc92">`) {
		t.Errorf("theme-color meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="referrer" content="no-referrer-when-downgrade">`) {
		t.Errorf("referrer meta missing:\n%s", got)
	}
	if !strings.Contains(got, `class="play-page-body"`) {
		t.Errorf("play page body class missing:\n%s", got)
	}
}

// TestPlayNoJSFirstScreen asserts the first screen is server-rendered: title,
// description, keywords, canonical and robots are escaped and present, and the
// only <script> is the deferred Alpine runtime (no inline blocking script).
func TestPlayNoJSFirstScreen(t *testing.T) {
	p := samplePage()
	p.Title = `合成 <影片> "标题" & 详情`
	got := renderPage(t, p)

	const escaped = "合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成影片的描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="电影,动作">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/play/1/1/1">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<script defer src="/theme/default/js/alpine.min.js">`) {
		t.Errorf("deferred Alpine runtime missing:\n%s", got)
	}
	if n := strings.Count(got, "<script"); n != 1 {
		t.Errorf("first screen must have exactly one <script> (deferred Alpine), got %d:\n%s", n, got)
	}
	if strings.Contains(got, "<script>") || strings.Contains(got, `<script type="text/javascript">`) {
		t.Errorf("inline blocking script present:\n%s", got)
	}
}

// TestPlayEscapesVodName asserts the vod name is escaped in both the <title>
// and the <h1> heading, never emitted as raw markup.
func TestPlayEscapesVodName(t *testing.T) {
	p := samplePage()
	p.Vod.Name = `危险 <b>影片</b> & "续集"`
	got := renderPage(t, p)

	if strings.Contains(got, "<b>影片</b>") {
		t.Errorf("raw vod-name markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `危险 &lt;b&gt;影片&lt;/b&gt; &amp; &#34;续集&#34;`) {
		t.Errorf("escaped vod name missing:\n%s", got)
	}
}

// TestPlaySocialMeta asserts og:title/twitter:title use the v11 social form
// "vod.name · episode.name" (social_meta), distinct from the <title> block.
func TestPlaySocialMeta(t *testing.T) {
	got := renderPage(t, samplePage())

	if !strings.Contains(got, `<meta property="og:title" content="合成影片 · 第1集">`) {
		t.Errorf("og:title must be vod.name · episode.name:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:title" content="合成影片 · 第1集">`) {
		t.Errorf("twitter:title must be vod.name · episode.name:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type missing:\n%s", got)
	}

	// The social title is also context-escaped.
	p := samplePage()
	p.Vod.Name = `<片>`
	p.Episode.Name = `第1集 & "续"`
	got = renderPage(t, p)
	if !strings.Contains(got, `<meta property="og:title" content="&lt;片&gt; · 第1集 &amp; &#34;续&#34;">`) {
		t.Errorf("escaped social title missing:\n%s", got)
	}
}

// TestPlayGateOK asserts the playable state renders the server-side player
// panel with the pre-resolved player data attributes and no gate notice.
func TestPlayGateOK(t *testing.T) {
	got := renderPage(t, samplePage())

	if !strings.Contains(got, `id="player-panel"`) {
		t.Errorf("player panel missing:\n%s", got)
	}
	if !strings.Contains(got, `data-vod-id="1"`) || !strings.Contains(got, `data-sid="1"`) || !strings.Contains(got, `data-nid="1"`) {
		t.Errorf("player data attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `data-player-js="/player/dplayer.js"`) {
		t.Errorf("player js data attribute missing:\n%s", got)
	}
	if strings.Contains(got, "应版权方要求") || strings.Contains(got, "会员才能观看") {
		t.Errorf("ok gate must not render closed/locked notices:\n%s", got)
	}
}

// TestPlayGateClosed asserts the copyright-closed state renders the
// "应版权方要求…已关闭" error notice with role=alert and no player panel.
func TestPlayGateClosed(t *testing.T) {
	p := samplePage()
	p.Gate = Gate{State: GateClosed}
	got := renderPage(t, p)

	if !strings.Contains(got, "应版权方要求！本片相关资源已关闭！") {
		t.Errorf("closed copyright notice missing:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("closed notice must use role=alert:\n%s", got)
	}
	if strings.Contains(got, `id="player-panel"`) {
		t.Errorf("closed state must not render the player panel:\n%s", got)
	}
}

// TestPlayGateLocked asserts the locked state renders the purchase/upgrade
// guidance with the points amount and the 确认购买/升级会员 actions, still no
// player panel.
func TestPlayGateLocked(t *testing.T) {
	p := samplePage()
	p.Gate = Gate{State: GateLocked, Reason: "points", Code: 3003, Points: 100}
	got := renderPage(t, p)

	if !strings.Contains(got, "这部分内容需要会员才能观看哦～") {
		t.Errorf("locked notice missing:\n%s", got)
	}
	if !strings.Contains(got, "可选选择金币单次购买（100 金币）") {
		t.Errorf("locked points amount missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) || !strings.Contains(got, `href="/user/upgrade"`) {
		t.Errorf("locked buy/upgrade actions missing:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("locked notice must use role=alert:\n%s", got)
	}
	if strings.Contains(got, `id="player-panel"`) {
		t.Errorf("locked state must not render the player panel:\n%s", got)
	}
}

// TestPlayGateLockedNoPoints asserts a member-group (no points) locked state
// renders only the upgrade action, never the buy action.
func TestPlayGateLockedNoPoints(t *testing.T) {
	p := samplePage()
	p.Gate = Gate{State: GateLocked, Reason: "group", Code: 3001}
	got := renderPage(t, p)

	if !strings.Contains(got, "本内容需会员观看，请升级会员后即可观看") {
		t.Errorf("locked no-points notice missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/upgrade"`) {
		t.Errorf("locked upgrade action missing:\n%s", got)
	}
	if strings.Contains(got, `href="/user/index"`) {
		t.Errorf("no-points locked state must not render the buy action:\n%s", got)
	}
	if strings.Contains(got, `id="player-panel"`) {
		t.Errorf("locked state must not render the player panel:\n%s", got)
	}
}

// TestPlayGateUnknownState asserts an unknown gate state is denied by default:
// it renders the purchase/upgrade guidance and never leaks the player panel or
// a play URL (the r49-228 P1 regression).
func TestPlayGateUnknownState(t *testing.T) {
	for _, state := range []string{"blocked", "suspended", "weird-future-state"} {
		p := samplePage()
		p.Gate = Gate{State: state}
		got := renderPage(t, p)

		if strings.Contains(got, `id="player-panel"`) {
			t.Errorf("unknown state %q must not render the player panel:\n%s", state, got)
		}
		if strings.Contains(got, "data-play-url") {
			t.Errorf("unknown state %q must not leak the play URL:\n%s", state, got)
		}
		if !strings.Contains(got, "会员才能观看") && !strings.Contains(got, "会员观看") {
			t.Errorf("unknown state %q must render the restricted guidance:\n%s", state, got)
		}
		if !strings.Contains(got, `role="alert"`) {
			t.Errorf("unknown state %q guidance must use role=alert:\n%s", state, got)
		}
	}
}

// TestPlayGateEmbed asserts the embed state renders an iframe to the
// pre-resolved standalone player page (player_url), with no inline player.
func TestPlayGateEmbed(t *testing.T) {
	p := samplePage()
	p.Gate = Gate{State: GateEmbed, Reason: "play_password", PlayerURL: "/vod/player/1/1/1"}
	got := renderPage(t, p)

	if !strings.Contains(got, `<iframe src="/vod/player/1/1/1"`) {
		t.Errorf("embed iframe missing or wrong src:\n%s", got)
	}
	if strings.Contains(got, `id="player-panel"`) {
		t.Errorf("embed state must not render the player panel:\n%s", got)
	}
}

// TestPlayEmptyState asserts the server-rendered empty placeholder appears when
// there are no play sources and no episodes, still without a blocking script.
func TestPlayEmptyState(t *testing.T) {
	p := samplePage()
	p.Vod.PlaySources = nil
	p.Source = Source{}
	p.Episode = Episode{}
	got := renderPage(t, p)

	if !strings.Contains(got, "暂无剧集") {
		t.Errorf("empty playlist placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "content_playlist") {
		t.Errorf("empty state must not render an episode list:\n%s", got)
	}
}

// TestPlayErrorState asserts a whole-page Error suppresses the normal content
// and renders a role=alert block, without leaking the player panel.
func TestPlayErrorState(t *testing.T) {
	p := samplePage()
	p.Error = `依赖服务暂不可用`
	got := renderPage(t, p)

	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("error state must use role=alert:\n%s", got)
	}
	if !strings.Contains(got, "播放页暂时无法加载") {
		t.Errorf("error heading missing:\n%s", got)
	}
	if !strings.Contains(got, "依赖服务暂不可用") {
		t.Errorf("error message missing:\n%s", got)
	}
	if strings.Contains(got, `id="player-panel"`) || strings.Contains(got, "播放列表") {
		t.Errorf("error state must suppress normal content:\n%s", got)
	}
}

// TestPlayEpisodeListEscaped asserts every episode is server-rendered with an
// escaped name and a pre-resolved link, and the active episode is marked.
func TestPlayEpisodeListEscaped(t *testing.T) {
	p := samplePage()
	p.Source.Episodes = []Episode{
		{NID: 1, Name: "第1集 <b>危险</b>", Href: "/play/1/1/1"},
		{NID: 2, Name: "第2集 & 续", Href: "/play/1/1/2?x=1&y=2"},
	}
	p.Episode = Episode{NID: 1, Name: "第1集 <b>危险</b>", Href: "/play/1/1/1"}
	got := renderPage(t, p)

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("embedded episode markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "第1集 &lt;b&gt;危险&lt;/b&gt;") {
		t.Errorf("escaped episode name missing:\n%s", got)
	}
	if !strings.Contains(got, "第2集 &amp; 续") {
		t.Errorf("ampersand in episode name not escaped:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/1/2?x=1&amp;y=2"`) {
		t.Errorf("episode href ampersand not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<li class="active">`) {
		t.Errorf("active episode not marked:\n%s", got)
	}
}

// TestPlayPrevNext asserts prev/next render server-side with rel hints, escaped
// names, and are absent when both are nil.
func TestPlayPrevNext(t *testing.T) {
	p := samplePage()
	p.Prev = &Episode{NID: 0, Name: "", Href: ""} // v11 prev for nid>1 gives an empty-name row
	p.Next = &Episode{NID: 2, Name: "第2集 <x>", Href: "/play/1/1/2"}
	got := renderPage(t, p)

	if !strings.Contains(got, `<a class="js-play-link-pre" rel="prev" href="#">`) {
		t.Errorf("prev link with # fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="js-play-link-next" rel="next" href="/play/1/1/2">`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, "第2集 &lt;x&gt;") {
		t.Errorf("next episode name not escaped:\n%s", got)
	}

	empty := samplePage()
	empty.Next = nil
	empty.Prev = nil
	gotEmpty := renderPage(t, empty)
	if strings.Contains(gotEmpty, "js-play-link-pre") || strings.Contains(gotEmpty, "js-play-link-next") {
		t.Errorf("prev/next must be absent when both nil:\n%s", gotEmpty)
	}
}

// TestPlayLineTabs asserts every 线路 tab is server-rendered, the active tab is
// marked and non-active tabs carry pre-resolved links (no-JS navigable).
func TestPlayLineTabs(t *testing.T) {
	got := renderPage(t, samplePage())

	if !strings.Contains(got, `class="tab-play active"`) {
		t.Errorf("active line tab not marked:\n%s", got)
	}
	if !strings.Contains(got, `aria-selected="true"`) {
		t.Errorf("active tab aria-selected missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/1/2/1"`) {
		t.Errorf("non-active line tab link missing:\n%s", got)
	}
	if !strings.Contains(got, "线路一") || !strings.Contains(got, "线路二") {
		t.Errorf("line tab names missing:\n%s", got)
	}
}

// TestPlayAlpineDirectives asserts the Alpine enhancement hooks are present:
// the 简介 toggle (x-data/@click/x-show) and the playlist expand, plus the
// deferred Alpine runtime. Expressions use no quotes so html/template escapes
// nothing.
func TestPlayAlpineDirectives(t *testing.T) {
	got := renderPage(t, samplePage())

	for _, want := range []string{
		`x-data="{ intro: true }"`,
		`@click="intro = !intro"`,
		`x-show="intro"`,
		`<script defer src="/theme/default/js/alpine.min.js">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Alpine directive %q missing:\n%s", want, got)
		}
	}
}

// TestPlayLongPlaylistCollapse asserts a line with more than six episodes
// renders the "展开全部" Alpine expand button and hides items past the sixth
// behind x-show.
func TestPlayLongPlaylistCollapse(t *testing.T) {
	p := samplePage()
	eps := make([]Episode, 8)
	for i := range eps {
		eps[i] = Episode{NID: i + 1, Name: "第" + string(rune('1'+i)) + "集", Href: "/play/1/1/1"}
	}
	p.Source.Episodes = eps
	p.Vod.PlaySources = []Source{p.Source}
	got := renderPage(t, p)

	if !strings.Contains(got, "展开全部") {
		t.Errorf("playlist expand button missing:\n%s", got)
	}
	if !strings.Contains(got, `x-data="{ expanded: false }"`) {
		t.Errorf("playlist Alpine state missing:\n%s", got)
	}
	if !strings.Contains(got, `x-show="expanded"`) {
		t.Errorf("collapsed episode x-show missing:\n%s", got)
	}
}

// TestPlayLinkEscaping asserts URLs are context-escaped and unsafe schemes are
// neutralized by html/template (never emitted as executable javascript:).
func TestPlayLinkEscaping(t *testing.T) {
	p := samplePage()
	p.Canonical = "https://example.test/play/1/1/1?a=1&b=2"
	p.Source.Episodes = []Episode{{NID: 1, Name: "危险", Href: "javascript:alert(1)"}}
	p.Episode = Episode{NID: 1, Href: "javascript:alert(1)"}
	got := renderPage(t, p)

	if !strings.Contains(got, `href="https://example.test/play/1/1/1?a=1&amp;b=2"`) {
		t.Errorf("canonical ampersand not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestPlayTemplateName locks the lookup names: ParseFS names each template by
// its base name, which is the value the page API must dispatch against.
func TestPlayTemplateName(t *testing.T) {
	if playTmpl.Name() != "play.html" {
		t.Errorf("play template base name = %q, want %q", playTmpl.Name(), "play.html")
	}
	if playTmpl.Lookup("play.html") == nil {
		t.Errorf("Lookup(%q) is nil", "play.html")
	}
	if playerTmpl.Name() != "player.html" {
		t.Errorf("player template base name = %q, want %q", playerTmpl.Name(), "player.html")
	}
	if playerTmpl.Lookup("player.html") == nil {
		t.Errorf("Lookup(%q) is nil", "player.html")
	}
}

// TestPlayerDocumentShell locks the standalone player page shell: noindex/
// nofollow robots, the vod - episode - site title, canonical and a body class
// distinct from the play page.
func TestPlayerDocumentShell(t *testing.T) {
	got := renderPlayer(t, samplePage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("player page is not a standalone document:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("player page noindex robots missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>合成影片 - 第1集 - 默认站</title>") {
		t.Errorf("player page title missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/play/1/1/1">`) {
		t.Errorf("player page canonical missing:\n%s", got)
	}
	if strings.Contains(got, "播放列表") || strings.Contains(got, "play-box") {
		t.Errorf("player page must not render the play page chrome:\n%s", got)
	}
}

// TestPlayerEscapesTitle asserts the standalone player title escapes the vod
// and episode names.
func TestPlayerEscapesTitle(t *testing.T) {
	p := samplePage()
	p.Vod.Name = `<影片> & "名"`
	p.Episode.Name = `<集>`
	got := renderPlayer(t, p)

	if strings.Contains(got, "<影片>") {
		t.Errorf("raw vod name emitted in player title:\n%s", got)
	}
	if !strings.Contains(got, "&lt;影片&gt; &amp; &#34;名&#34; - &lt;集&gt; - 默认站") {
		t.Errorf("escaped player title missing:\n%s", got)
	}
}

// TestPlayerEmptyState asserts the standalone player renders the 暂无播放地址
// empty state (role=alert) when the media URL is missing, and no player
// fallback.
func TestPlayerEmptyState(t *testing.T) {
	p := samplePage()
	p.Episode = Episode{NID: 1, Name: "第1集", URL: ""}
	got := renderPlayer(t, p)

	if !strings.Contains(got, "暂无播放地址") {
		t.Errorf("player empty state missing:\n%s", got)
	}
	if !strings.Contains(got, `role="alert"`) {
		t.Errorf("player empty state must use role=alert:\n%s", got)
	}
	if strings.Contains(got, "播放器加载中") {
		t.Errorf("player fallback must not render with an empty URL:\n%s", got)
	}
}

// TestPlayerTryseeOverlay asserts the试看 overlay is wrapped in the hidden
// <template id="player-showtry-tpl"> (v11 player.twig) so it never blocks the
// first screen, and carries the points hint plus the 马上充值 action when
// priced.
func TestPlayerTryseeOverlay(t *testing.T) {
	p := samplePage()
	p.Vod.Trysee = 5
	p.Vod.PlayPoints = 200
	got := renderPlayer(t, p)

	if !strings.Contains(got, `<template id="player-showtry-tpl">`) {
		t.Errorf("trysee overlay must be wrapped in a <template> (hidden first screen):\n%s", got)
	}
	if !strings.Contains(got, "试看") || !strings.Contains(got, "5") || !strings.Contains(got, "分钟结束") {
		t.Errorf("trysee overlay missing:\n%s", got)
	}
	if !strings.Contains(got, "需要花费 200 金币") {
		t.Errorf("trysee points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/buy"`) {
		t.Errorf("trysee buy action missing:\n%s", got)
	}

	// No-points (member-group) trysee renders the upgrade / member-centre
	// actions, never the buy action.
	up := samplePage()
	up.Vod.Trysee = 5
	up.Vod.PlayPoints = 0
	upGot := renderPlayer(t, up)
	if !strings.Contains(upGot, `href="/user/upgrade"`) || !strings.Contains(upGot, `href="/user/index"`) {
		t.Errorf("trysee upgrade actions missing:\n%s", upGot)
	}
	if strings.Contains(upGot, `href="/user/buy"`) {
		t.Errorf("no-points trysee must not render the buy action:\n%s", upGot)
	}
}

// TestPlayerTryseeAbsent asserts the试看 overlay is absent when trysee_minutes
// is zero.
func TestPlayerTryseeAbsent(t *testing.T) {
	p := samplePage()
	p.Vod.Trysee = 0
	got := renderPlayer(t, p)

	// The `.player_showtry` CSS is a static style block and stays; only the
	// overlay element/template and its 试看 copy must be absent.
	if strings.Contains(got, "player-showtry-tpl") || strings.Contains(got, `id="player-showtry"`) || strings.Contains(got, "分钟结束") {
		t.Errorf("trysee overlay must be absent when trysee_minutes is 0:\n%s", got)
	}
}

// TestPlayTitleFallback asserts TitleOr falls back to vod.name + episode.name
// + play_name + " - " + site.name, and to site.name alone.
func TestPlayTitleFallback(t *testing.T) {
	if got := (PlayPage{SiteName: "站", Vod: Vod{Name: "片"}, Episode: Episode{Name: "第1集"}}).TitleOr(); got != "片第1集 - 站" {
		t.Errorf("TitleOr fallback = %q", got)
	}
	if got := (PlayPage{SiteName: "站", Vod: Vod{Name: "片"}, Episode: Episode{Name: "第1集"}, PlayName: "在线播放"}).TitleOr(); got != "片第1集在线播放 - 站" {
		t.Errorf("TitleOr fallback with play_name = %q", got)
	}
	if got := (PlayPage{SiteName: "站"}).TitleOr(); got != "站" {
		t.Errorf("TitleOr site-only fallback = %q", got)
	}
	if got := (PlayPage{Title: "显式标题"}).TitleOr(); got != "显式标题" {
		t.Errorf("TitleOr explicit = %q", got)
	}
}

// TestPlaySocialTitleFallback asserts SocialTitleOr returns
// vod.name · episode.name (and vod.name alone / empty).
func TestPlaySocialTitleFallback(t *testing.T) {
	if got := (PlayPage{Vod: Vod{Name: "片"}, Episode: Episode{Name: "第1集"}}).SocialTitleOr(); got != "片 · 第1集" {
		t.Errorf("SocialTitleOr = %q", got)
	}
	if got := (PlayPage{Vod: Vod{Name: "片"}}).SocialTitleOr(); got != "片" {
		t.Errorf("SocialTitleOr single-part = %q", got)
	}
	if got := (PlayPage{}).SocialTitleOr(); got != "" {
		t.Errorf("SocialTitleOr empty = %q", got)
	}
}

// TestPlayerTitleFallback asserts PlayerTitleOr joins only the non-empty
// vod/episode/site parts with " - ".
func TestPlayerTitleFallback(t *testing.T) {
	if got := (PlayPage{SiteName: "站", Vod: Vod{Name: "片"}, Episode: Episode{Name: "第1集"}}).PlayerTitleOr(); got != "片 - 第1集 - 站" {
		t.Errorf("PlayerTitleOr = %q", got)
	}
	if got := (PlayPage{Vod: Vod{Name: "片"}}).PlayerTitleOr(); got != "片" {
		t.Errorf("PlayerTitleOr single-part = %q", got)
	}
}

// TestGatePredicates locks the gate state predicates, including the zero-value
// default to ok and the deny-by-default IsRestricted for unknown states.
func TestGatePredicates(t *testing.T) {
	if !(Gate{State: ""}).IsOK() || !(Gate{State: GateOK}).IsOK() {
		t.Errorf("zero/ok gate must be IsOK")
	}
	if (Gate{State: GateClosed}).IsOK() || !(Gate{State: GateClosed}).IsClosed() {
		t.Errorf("closed gate predicate wrong")
	}
	if (Gate{State: GateLocked}).IsOK() || !(Gate{State: GateLocked}).IsLocked() {
		t.Errorf("locked gate predicate wrong")
	}
	if !(Gate{State: GateEmbed}).IsEmbed() {
		t.Errorf("embed gate predicate wrong")
	}

	if (Gate{State: GateOK}).IsRestricted() || (Gate{State: ""}).IsRestricted() {
		t.Errorf("ok gate must not be restricted")
	}
	if !(Gate{State: GateLocked}).IsRestricted() {
		t.Errorf("locked gate must be restricted")
	}
	if (Gate{State: GateClosed}).IsRestricted() || (Gate{State: GateEmbed}).IsRestricted() {
		t.Errorf("closed/embed gate must not be restricted (dedicated branches)")
	}
	if !(Gate{State: "blocked"}).IsRestricted() || !(Gate{State: "suspended"}).IsRestricted() {
		t.Errorf("unknown gate state must be restricted (deny by default)")
	}
}

// TestPlayJSONContract locks the wire shape the internal page API must produce:
// exact field names via json tags and a lossless round-trip for the nested
// model (vod/source/episode/gate/prev/next).
func TestPlayJSONContract(t *testing.T) {
	p := samplePage()
	p.Prev = &Episode{NID: 0, Name: "上一集", Href: "/play/1/1/0"}
	p.Vod.Trysee = 5
	p.Vod.PlayPoints = 200
	p.Gate = Gate{State: GateEmbed, Reason: "play_password", PlayerURL: "/vod/player/1/1/1"}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"site_name"`, `"title"`, `"play_name"`, `"description"`, `"keywords"`, `"canonical"`, `"robots"`,
		`"vod"`, `"source"`, `"episode"`, `"prev"`, `"next"`, `"play_gate"`, `"player_js"`,
		`"play_sources"`, `"down_sources"`, `"show_name"`, `"from"`, `"trysee_minutes"`,
		`"play_points"`, `"nid"`, `"href"`, `"state"`, `"player_url"`,
	} {
		if !strings.Contains(string(b), key) {
			t.Errorf("json contract key %s missing:\n%s", key, b)
		}
	}

	var back PlayPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestRenderPlayAlternates locks the hreflang alternates on the play page
// (the standalone player page is noindex and emits none).
func TestRenderPlayAlternates(t *testing.T) {
	got := renderPage(t, PlayPage{
		SiteName:   "默认站",
		Vod:        Vod{ID: 1, Name: "影片"},
		Alternates: []Alternate{{Lang: "zh-Hans", Href: "https://example.test/play/1/1/1.html"}, {Lang: "en", Href: "https://example.test/en/play/1/1/1.html"}},
	})
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/play/1/1/1.html">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/play/1/1/1.html">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
}
