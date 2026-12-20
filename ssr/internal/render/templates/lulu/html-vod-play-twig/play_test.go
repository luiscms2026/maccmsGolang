package vodplay

import (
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

// TestRenderNoJSFirstScreen asserts the lulu play page is a standalone HTML
// document whose top bar, h1, player/gate shell and metadata are server-side,
// escaped, with no <script> dependency at all.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜站",
		PlayName:  "在线播放",
		Vod:       Vod{ID: 1, Name: "合成 <影片> \"标题\" & 详情", Pic: "/a.jpg"},
		SID:       1,
		NID:       2,
		Gate:      Gate{State: GateOK},
		Episodes:  []Episode{{NID: 1, Name: "第1集"}, {NID: 2, Name: "第2集"}},
		Canonical: "https://example.test/play/1/1/2",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	if !strings.Contains(got, `<div class="lulu-play" data-lulu-play>`) {
		t.Errorf("lulu play shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="lulu-play__bar-title">正在播放</strong>`) {
		t.Errorf("top-bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/1.html"`) {
		t.Errorf("back-to-detail link missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="lulu-play__title">合成 &lt;影片&gt; &#34;标题&#34; &amp; 详情</h1>`) {
		t.Errorf("escaped h1 title missing:\n%s", got)
	}
	if strings.Contains(got, "<影片>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<section class="lulu-play__player k-apt vv-video-player"`) {
		t.Errorf("player section missing for ok gate:\n%s", got)
	}
}

// TestRenderDocumentTitleFallback asserts the v11 title fallback chain
// (seo_ai.title wins, else name+play_name+" - "+site) and the empty-site
// divergence (no trailing " - ").
func TestRenderDocumentTitleFallback(t *testing.T) {
	t.Run("seo title wins", func(t *testing.T) {
		got := render(t, Page{Title: "SEO 标题", Vod: Vod{Name: "片名"}, PlayName: "在线播放", SiteName: "站"})
		if !strings.Contains(got, `<title>SEO 标题</title>`) {
			t.Errorf("seo title not used:\n%s", got)
		}
	})
	t.Run("fallback name+play_name+site", func(t *testing.T) {
		got := render(t, Page{Vod: Vod{Name: "片名"}, PlayName: "在线播放", SiteName: "站"})
		if !strings.Contains(got, `<title>片名在线播放 - 站</title>`) {
			t.Errorf("fallback title wrong:\n%s", got)
		}
	})
	t.Run("empty name falls back to 视频播放", func(t *testing.T) {
		got := render(t, Page{SiteName: "站"})
		if !strings.Contains(got, `<title>视频播放 - 站</title>`) {
			t.Errorf("empty-name fallback title wrong:\n%s", got)
		}
	})
	t.Run("empty site omits separator", func(t *testing.T) {
		got := render(t, Page{Vod: Vod{Name: "片名"}, PlayName: "在线播放"})
		if !strings.Contains(got, `<title>片名在线播放</title>`) {
			t.Errorf("empty-site title wrong:\n%s", got)
		}
	})
}

// TestRenderMetadata asserts description/keywords/canonical/alternates/robots/
// favicon and the og/twitter social meta render as static server-side markup.
func TestRenderMetadata(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜站",
		Title:       "片名在线播放 - 噜噜站",
		Description: "片名的剧情简介",
		Keywords:    "片名,电影",
		Canonical:   "https://example.test/play/1/1/2",
		Robots:      "index,follow",
		Favicon:     "/favicon.ico",
		Alternates:  []Alternate{{Lang: "zh-Hans", Href: "/play/1/1/2"}, {Lang: "en", Href: "/en/play/1/1/2"}},
		Vod:         Vod{ID: 1, Name: "片名", Pic: "https://img.test/a.jpg"},
		Gate:        Gate{State: GateOK},
	})

	if !strings.Contains(got, `<meta name="description" content="片名的剧情简介">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="片名,电影">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="canonical" href="https://example.test/play/1/1/2">`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/play/1/1/2">`) {
		t.Errorf("alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="icon" href="/favicon.ico">`) {
		t.Errorf("favicon link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:type" content="video.other">`) {
		t.Errorf("og:type missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:title" content="片名">`) {
		t.Errorf("og:title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta property="og:image" content="https://img.test/a.jpg">`) {
		t.Errorf("og:image missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="twitter:card" content="summary_large_image">`) {
		t.Errorf("twitter:card missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/player-art.css?v=1797695000">`) {
		t.Errorf("player-art.css missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="stylesheet" href="/theme/lulu/asset/css/lulu-play.css?v=1797694000">`) {
		t.Errorf("lulu-play.css missing:\n%s", got)
	}
}

// TestRenderNoSocialMetaWithoutVod asserts og/twitter are omitted when there is
// no vod name (v11 seo_meta.twig only emits social meta for a non-null item).
func TestRenderNoSocialMetaWithoutVod(t *testing.T) {
	got := render(t, Page{SiteName: "站", Gate: Gate{State: GateOK}})
	if strings.Contains(got, "og:type") || strings.Contains(got, "twitter:card") {
		t.Errorf("social meta should be omitted without a vod name:\n%s", got)
	}
}

// TestRenderGateClosed asserts the copyright-closed gate renders the 版权内容
// notice with a tv icon and no player panel.
func TestRenderGateClosed(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateClosed, Reason: "copyright"},
	})

	if !strings.Contains(got, `<div class="lulu-gate lulu-play__gate"`) {
		t.Errorf("gate widget missing:\n%s", got)
	}
	if !strings.Contains(got, `<strong class="lulu-gate__title">版权内容</strong>`) {
		t.Errorf("copyright gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">该内容已下线或受版权保护，暂不可播放。</p>`) {
		t.Errorf("copyright gate hint missing:\n%s", got)
	}
	if !strings.Contains(got, `lulu-gate__icon--notice`) {
		t.Errorf("notice icon tone missing:\n%s", got)
	}
	if strings.Contains(got, `class="lulu-play__player`) {
		t.Errorf("player panel must not render for a closed gate:\n%s", got)
	}
}

// TestRenderGateLockedPoints asserts the locked+points gate renders the
// 积分购买 action with the points hint.
func TestRenderGateLockedPoints(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateLocked, Reason: "points", Code: 3003, Points: 500},
	})

	if !strings.Contains(got, `<strong class="lulu-gate__title">解锁后即可观看完整内容</strong>`) {
		t.Errorf("locked gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-gate__hint">单次购买需 500 积分</p>`) {
		t.Errorf("points hint missing:\n%s", got)
	}
	if !strings.Contains(got, `>积分购买</button>`) {
		t.Errorf("points buy action missing:\n%s", got)
	}
	if !strings.Contains(got, `lulu-gate__icon--points`) {
		t.Errorf("points icon tone missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/buy">去充值</a>`) {
		t.Errorf("recharge action missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/upgrade">升级会员</a>`) {
		t.Errorf("upgrade action missing:\n%s", got)
	}
}

// TestRenderGateLockedGroup asserts the locked+group gate renders the vip
// icon and the 升级会员/去充值/请先登录 actions.
func TestRenderGateLockedGroup(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateLocked, Reason: "group", Code: 3001},
	})

	if !strings.Contains(got, `<p class="lulu-gate__hint">会员专享</p>`) {
		t.Errorf("vip hint missing:\n%s", got)
	}
	if !strings.Contains(got, `lulu-gate__icon--vip`) {
		t.Errorf("vip icon tone missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/upgrade">升级会员</a>`) {
		t.Errorf("upgrade action missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/buy">去充值</a>`) {
		t.Errorf("recharge action missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/login">请先登录</a>`) {
		t.Errorf("login action missing:\n%s", got)
	}
	if strings.Contains(got, "积分购买") {
		t.Errorf("points buy must not render for a group gate:\n%s", got)
	}
}

// TestRenderGateLockedNoPay asserts the locked gate without pay renders only
// the 请先登录 action (v11 `_gate_state == 'locked'` branch with pay disabled).
func TestRenderGateLockedNoPay(t *testing.T) {
	off := false
	got := render(t, Page{
		Vod:        Vod{ID: 1, Name: "片名"},
		Gate:       Gate{State: GateLocked, Reason: "mpt", Code: 3001},
		PayEnabled: &off,
	})

	if !strings.Contains(got, `href="/user/login">请先登录</a>`) {
		t.Errorf("login action missing:\n%s", got)
	}
	if strings.Contains(got, "去充值") || strings.Contains(got, "升级会员") {
		t.Errorf("pay actions must not render when pay is disabled:\n%s", got)
	}
}

// TestRenderGateEmbedPassword asserts the embed+play_password gate renders the
// password form.
func TestRenderGateEmbedPassword(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateEmbed, Reason: "play_password", Code: 1001},
	})

	if !strings.Contains(got, `<strong class="lulu-gate__title">需要密码</strong>`) {
		t.Errorf("password gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="lulu-gate__form" data-k-pwd-form>`) {
		t.Errorf("password form missing:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="请输入访问密码"`) {
		t.Errorf("password input placeholder missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-pwd-unlock>解锁</button>`) {
		t.Errorf("password unlock button missing:\n%s", got)
	}
}

// TestRenderGateEmbedCopyrightPlayer asserts the embed+copyright gate with a
// player_url renders the 前往播放器 link.
func TestRenderGateEmbedCopyrightPlayer(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateEmbed, Reason: "copyright", PlayerURL: "/vod/player/1/1/1"},
	})

	if !strings.Contains(got, `<strong class="lulu-gate__title">版权内容</strong>`) {
		t.Errorf("copyright gate title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/vod/player/1/1/1">前往播放器</a>`) {
		t.Errorf("open-player link missing:\n%s", got)
	}
}

// TestRenderEmbedTrysee asserts the embed+trysee gate renders the player with
// the trysee overlay (not the gate widget).
func TestRenderEmbedTrysee(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateEmbed, Reason: "trysee", Code: 3002, Trysee: 5},
	})

	if strings.Contains(got, `<div class="lulu-gate lulu-play__gate"`) {
		t.Errorf("gate widget must not render for trysee:\n%s", got)
	}
	if !strings.Contains(got, `<section class="lulu-play__player k-apt vv-video-player"`) {
		t.Errorf("player section missing for trysee:\n%s", got)
	}
	if !strings.Contains(got, `data-k-trysee="5"`) {
		t.Errorf("trysee data attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `>试看内容</strong>`) {
		t.Errorf("trysee-live title missing:\n%s", got)
	}
	if !strings.Contains(got, `试看 5 分钟，到时暂停。`) {
		t.Errorf("trysee hint missing:\n%s", got)
	}
	if !strings.Contains(got, `id="lulu-trysee-end-title">试看结束，完整内容请解锁后观看。</strong>`) {
		t.Errorf("trysee-end panel title missing:\n%s", got)
	}
}

// TestRenderMemberTryseeHint asserts the ok-state member trysee notice renders
// only when vod.try_see > 0.
func TestRenderMemberTryseeHint(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名", Trysee: 3},
		Gate: Gate{State: GateOK},
	})
	if !strings.Contains(got, `lulu-play__trysee--member`) {
		t.Errorf("member trysee hint missing:\n%s", got)
	}

	got = render(t, Page{Vod: Vod{ID: 1, Name: "片名"}, Gate: Gate{State: GateOK}})
	if strings.Contains(got, `lulu-play__trysee--member`) {
		t.Errorf("member trysee hint must not render without try_see:\n%s", got)
	}
}

// TestRenderEpisodeNav asserts the episode nav renders with the current episode
// marked aria-current, and is omitted when there are 0 or 1 episodes.
func TestRenderEpisodeNav(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 9, Name: "片名"},
		SID:      2,
		NID:      3,
		Gate:     Gate{State: GateOK},
		Episodes: []Episode{{NID: 1, Name: "第1集"}, {NID: 2, Name: "第2集"}, {NID: 3, Name: "第3集"}},
	})

	if !strings.Contains(got, `<nav class="lulu-play__eps" aria-label="选集"`) {
		t.Errorf("episode nav missing:\n%s", got)
	}
	if !strings.Contains(got, `class="lulu-play__ep is-current"`) {
		t.Errorf("current episode marker missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-current="page"`) {
		t.Errorf("aria-current missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/9/2/1.html"`) {
		t.Errorf("episode link fallback wrong:\n%s", got)
	}

	got = render(t, Page{Vod: Vod{ID: 1, Name: "片名"}, Gate: Gate{State: GateOK}, Episodes: []Episode{{NID: 1, Name: "第1集"}}})
	if strings.Contains(got, `lulu-play__eps`) {
		t.Errorf("episode nav must not render for a single episode:\n%s", got)
	}
}

// TestRenderEpisodeNameFallback asserts an episode without a name renders
// "第{nid}集".
func TestRenderEpisodeNameFallback(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 1, Name: "片名"},
		NID:      2,
		Gate:     Gate{State: GateOK},
		Episodes: []Episode{{NID: 1}, {NID: 2}},
	})
	if !strings.Contains(got, "第1集") || !strings.Contains(got, "第2集") {
		t.Errorf("episode name fallback missing:\n%s", got)
	}
}

// TestRenderRelatedGrid asserts the related grid renders cards and is hidden
// when empty.
func TestRenderRelatedGrid(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 1, Name: "片名", TypeID: 5},
		TypeName: "电影",
		Gate:     Gate{State: GateOK},
		Related:  []RelatedCard{{ID: 2, Name: "相关片", Pic: "/p.jpg", TypeName: "动作"}},
	})

	if !strings.Contains(got, `<section class="lulu-play__related vv-section-layout"`) {
		t.Errorf("related section missing:\n%s", got)
	}
	if !strings.Contains(got, `data-type-id="5"`) {
		t.Errorf("related data-type-id missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="lulu-play__related-title vv-section-layout__title" id="lulu-play-related-title">接着看</h2>`) {
		t.Errorf("related title missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/play/2/1/1.html"`) {
		t.Errorf("related card href fallback wrong:\n%s", got)
	}
	if !strings.Contains(got, `>动作</span>`) {
		t.Errorf("related card category missing:\n%s", got)
	}

	got = render(t, Page{Vod: Vod{ID: 1, Name: "片名"}, Gate: Gate{State: GateOK}})
	if !strings.Contains(got, `data-endpoint="/api/vods"`) {
		t.Errorf("empty related section still renders its shell:\n%s", got)
	}
	if !strings.Contains(got, "hidden>") {
		t.Errorf("empty related section must carry the hidden attribute:\n%s", got)
	}
	if strings.Contains(got, "lulu-vcard") {
		t.Errorf("empty related section must not render cards:\n%s", got)
	}
}

// TestRenderIconAds asserts the icon-ad strip filters image-less rows and
// applies the v11 推广位/横幅 label filtering.
func TestRenderIconAds(t *testing.T) {
	got := render(t, Page{
		Vod:  Vod{ID: 1, Name: "片名"},
		Gate: Gate{State: GateOK},
		Icons: []IconAd{
			{URL: "https://ad.test/x", Text: "限时活动", Image: "/ad1.jpg"},
			{URL: "", Text: "推广位广告", Image: "/ad2.jpg"},
			{Text: "无图不渲染"},
		},
	})

	if !strings.Contains(got, `data-lulu-play-icons`) {
		t.Errorf("icon ad strip missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://ad.test/x" target="_blank" rel="noopener noreferrer sponsored"`) {
		t.Errorf("external ad link missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="限时活动"`) {
		t.Errorf("ad label missing:\n%s", got)
	}
	if !strings.Contains(got, `aria-label="广告"`) {
		t.Errorf("推广位 label should fall back to 广告:\n%s", got)
	}
	if strings.Contains(got, "无图不渲染") {
		t.Errorf("image-less ad must be filtered out:\n%s", got)
	}
}

// TestRenderErrorState asserts the whole-page error state replaces the play
// shell with a role=alert notice.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{Error: "依赖服务暂不可用"})
	if !strings.Contains(got, `<main class="lulu-play lulu-play--error"`) {
		t.Errorf("error shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="lulu-play__error-msg">依赖服务暂不可用</p>`) {
		t.Errorf("error message missing:\n%s", got)
	}
	if strings.Contains(got, `data-lulu-play>\n\n  <header class="lulu-play__bar"`) {
		t.Errorf("normal shell must be suppressed on error:\n%s", got)
	}
}

// TestRenderEscapesHref asserts a javascript: URL in the episode/related links
// is neutralised by html/template (no open redirect / script injection).
func TestRenderEscapesHref(t *testing.T) {
	got := render(t, Page{
		Vod:      Vod{ID: 1, Name: "片名"},
		NID:      2,
		Gate:     Gate{State: GateOK},
		Episodes: []Episode{{NID: 1, Name: "a", Href: "javascript:alert(1)"}, {NID: 2, Name: "b"}},
	})
	if strings.Contains(got, "javascript:alert") {
		t.Errorf("javascript: href was not neutralised:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("expected neutralised href marker:\n%s", got)
	}
}

// TestRenderEscapesJSONPayload asserts the artplayer JSON payloads are emitted
// escaped so quotes/angle brackets cannot break out of the attribute.
func TestRenderEscapesJSONPayload(t *testing.T) {
	got := render(t, Page{
		Vod:          Vod{ID: 1, Name: "片名"},
		Gate:         Gate{State: GateOK},
		PlayerAAAA:   `{"sid":1,"nid":2,"url":"https://m.test/a.m3u8"}`,
		SourcesJSON:  `[{"sid":1,"urls":[{"nid":1,"url":"https://m.test/1.m3u8"}]}]`,
		PlayerConfig: `{"parse":true}`,
	})

	if !strings.Contains(got, `data-k-player-aaaa="`) {
		t.Errorf("player-aaaa attribute missing:\n%s", got)
	}
	if strings.Contains(got, `data-k-player-aaaa="{"sid"`) {
		t.Errorf("raw JSON quote not escaped:\n%s", got)
	}
	if !strings.Contains(got, `&#34;sid&#34;`) {
		t.Errorf("escaped JSON quote missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-sources="`) {
		t.Errorf("sources attribute missing:\n%s", got)
	}
}

// TestRenderJSONDefaults asserts empty JSON payloads fall back to "{}"/"[]"
// (v11 `|default({})` / `|default([])`).
func TestRenderJSONDefaults(t *testing.T) {
	got := render(t, Page{Vod: Vod{ID: 1, Name: "片名"}, Gate: Gate{State: GateOK}})
	if !strings.Contains(got, `data-k-player-aaaa="{}"`) {
		t.Errorf("player-aaaa default missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-sources="[]"`) {
		t.Errorf("sources default missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-parse-config="{}"`) {
		t.Errorf("parse-config default missing:\n%s", got)
	}
}

// TestGateHelpers exercises the gate classification helpers directly against
// the v11 play_gate.twig branch table.
func TestGateHelpers(t *testing.T) {
	cases := []struct {
		name      string
		page      Page
		showGate  bool
		trysee    int
		icon      string
		tone      string
		title     string
		hint      string
		isPoints  bool
		isPwd     bool
		hasPlayer bool
	}{
		{
			name:     "ok",
			page:     Page{Gate: Gate{State: GateOK}},
			showGate: false, icon: "lock", tone: "secure", title: gateUnlockTitle, hint: gateVipOnly,
		},
		{
			name:     "closed copyright",
			page:     Page{Gate: Gate{State: GateClosed, Reason: "copyright"}},
			showGate: true, icon: "tv", tone: "notice", title: gateCopyrightTitle, hint: gateCopyrightHint,
		},
		{
			name:     "locked group",
			page:     Page{Gate: Gate{State: GateLocked, Reason: "group", Code: 3001}},
			showGate: true, icon: "crownSolid", tone: "vip", title: gateUnlockTitle, hint: gateVipOnly,
		},
		{
			name:     "locked points",
			page:     Page{Gate: Gate{State: GateLocked, Reason: "points", Code: 3003, Points: 500}},
			showGate: true, icon: "sparkle", tone: "points", title: gateUnlockTitle, hint: "单次购买需 500 积分", isPoints: true,
		},
		{
			name:     "embed copyright",
			page:     Page{Gate: Gate{State: GateEmbed, Reason: "copyright", PlayerURL: "/vod/player/1/1/1"}},
			showGate: true, icon: "tv", tone: "notice", title: gateCopyrightTitle, hint: gateCopyrightHint, hasPlayer: true,
		},
		{
			name:     "embed detail_password",
			page:     Page{Gate: Gate{State: GateEmbed, Reason: "detail_password", Code: 1001}},
			showGate: true, icon: "key", tone: "secure", title: gatePasswordTitle, hint: gatePasswordHint, isPwd: true,
		},
		{
			name:     "embed trysee",
			page:     Page{Gate: Gate{State: GateEmbed, Reason: "trysee", Code: 3002, Trysee: 8}},
			showGate: false, trysee: 8,
		},
		{
			name:     "unknown state permissive",
			page:     Page{Gate: Gate{State: "blocked"}},
			showGate: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.page.ShowGate() != tc.showGate {
				t.Errorf("ShowGate() = %v, want %v", tc.page.ShowGate(), tc.showGate)
			}
			if tc.page.TryseeMin() != tc.trysee {
				t.Errorf("TryseeMin() = %d, want %d", tc.page.TryseeMin(), tc.trysee)
			}
			if tc.icon != "" && tc.page.GateIcon() != tc.icon {
				t.Errorf("GateIcon() = %q, want %q", tc.page.GateIcon(), tc.icon)
			}
			if tc.tone != "" && tc.page.GateIconTone() != tc.tone {
				t.Errorf("GateIconTone() = %q, want %q", tc.page.GateIconTone(), tc.tone)
			}
			if tc.title != "" && tc.page.GateTitle() != tc.title {
				t.Errorf("GateTitle() = %q, want %q", tc.page.GateTitle(), tc.title)
			}
			if tc.hint != "" && tc.page.GateHint() != tc.hint {
				t.Errorf("GateHint() = %q, want %q", tc.page.GateHint(), tc.hint)
			}
			if tc.page.GateIsPoints() != tc.isPoints {
				t.Errorf("GateIsPoints() = %v, want %v", tc.page.GateIsPoints(), tc.isPoints)
			}
			if tc.page.GateIsPassword() != tc.isPwd {
				t.Errorf("GateIsPassword() = %v, want %v", tc.page.GateIsPassword(), tc.isPwd)
			}
			if tc.page.GateHasPlayerLink() != tc.hasPlayer {
				t.Errorf("GateHasPlayerLink() = %v, want %v", tc.page.GateHasPlayerLink(), tc.hasPlayer)
			}
		})
	}
}

// TestGatePointsFallback asserts the gate price falls back to vod.purchase
// points when the gate itself carries no price (v11 play_gate.twig _pts).
func TestGatePointsFallback(t *testing.T) {
	p := Page{
		Gate: Gate{State: GateLocked, Reason: "group"},
		Vod:  Vod{PlayPoints: 200},
	}
	if !p.GateIsPoints() {
		t.Errorf("locked gate with a fallback price must be treated as points")
	}
	if p.GatePoints() != 200 {
		t.Errorf("GatePoints() = %d, want 200", p.GatePoints())
	}
	if p.GateIcon() != "sparkle" {
		t.Errorf("GateIcon() = %q, want sparkle", p.GateIcon())
	}
	if p.GateHint() != "单次购买需 200 积分" {
		t.Errorf("GateHint() = %q, want points hint", p.GateHint())
	}
}

// TestIconAdLabel asserts the icon-ad label filtering logic.
func TestIconAdLabel(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"", "广告"},
		{"限时活动", "限时活动"},
		{"推广位广告", "广告"},
		{"首页横幅", "广告"},
		{"推广位", "广告"},
	}
	for _, tc := range cases {
		a := IconAd{Text: tc.text}
		if a.Label() != tc.want {
			t.Errorf("Label(%q) = %q, want %q", tc.text, a.Label(), tc.want)
		}
	}
}
