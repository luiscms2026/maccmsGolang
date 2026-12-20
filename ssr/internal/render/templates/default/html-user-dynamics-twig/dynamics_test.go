package userdynamics

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// failWriter returns an error on the first write, so Render must surface the
// write error instead of swallowing it (错误态 contract).
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func renderPage(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func assertNoCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func assertNoScript(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("first screen must not emit javascript: URLs:\n%s", got)
	}
}

// TestDynamicsTitle locks the v11 html/user/dynamics.twig title rule:
// 我的圈子 - site.name (dynamics.twig overrides user_title).
func TestDynamicsTitle(t *testing.T) {
	if got, want := DynamicsTitle("默认站"), "我的圈子 - 默认站"; got != want {
		t.Errorf("DynamicsTitle() = %q, want %q", got, want)
	}
}

// TestRenderNoJSFirstScreen asserts the page is a standalone HTML document whose
// hero/section/list render server-side, with the v11 data-lang/data-* attributes
// preserved, no <script> dependency and no canonical link.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Title:    DynamicsTitle("默认站"),
		Lang:     "zh-Hans",
		Nav: []NavItem{
			{Title: "我的圈子", URL: "/user/dynamics"},
			{Title: "我的资料", URL: "/user/info"},
		},
		Items: []Item{
			{ID: 42, UserID: 7, Type: "comment", MID: 1, RID: 1001, Text: "这部不错", CreatedAt: "2026-12-18 10:00:00"},
			{ID: 41, UserID: 7, Type: "fav", MID: 2, RID: 2002, Text: "", CreatedAt: "2026-12-18 09:30:00"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, got)
	assertNoCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-user-social">`) {
		t.Errorf("v11 body_attrs class missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的圈子 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 data-lang="social_circle">我的圈子</h1>`) {
		t.Errorf("hero h1 (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<p data-lang="social_hero_copy">分享近况，发现朋友的新动态</p>`) {
		t.Errorf("hero copy (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2 data-lang="social_my_dynamics" data-social-section-title>我的动态</h2>`) {
		t.Errorf("section h2 (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `<main class="co-right co-right-bg mac-social" data-page="dynamics">`) {
		t.Errorf("main container (data-page=dynamics) missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mb-title" data-social-mobile-title data-lang="social_circle">我的圈子</span>`) {
		t.Errorf("mobile nav title (with data-lang) missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-social__list" data-social-list data-mac-user-dynamics="1"`) {
		t.Errorf("dynamics list (data-social-list) missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="mac-social__item mac-moments__item" data-id="42" data-user-id="7" data-type="comment">`) {
		t.Errorf("first item (with data-id/data-user-id/data-type) missing:\n%s", got)
	}
	if !strings.Contains(got, "这部不错") {
		t.Errorf("item body text missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_a5befcc790">收藏了</span> <span data-lang="ui_c75625dccf">文章</span>`) {
		t.Errorf("fav action text missing:\n%s", got)
	}
	if !strings.Contains(got, "评论") {
		t.Errorf("comment type label missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-18 10:00:00") {
		t.Errorf("created_at time missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/dynamics"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/index"`) {
		t.Errorf("mobile back-to-member-center link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-moments__content-link" href="/vod/1001.html"`) {
		t.Errorf("mid=1 content link (查看内容) missing:\n%s", got)
	}
}

// TestRenderTabsAndComposer asserts the v11 tab rail (dynamics/following/fans/
// messages) and the hidden private-message composer render faithfully with
// their data-social-view/data-lang attributes.
func TestRenderTabsAndComposer(t *testing.T) {
	got := renderPage(t, Page{SiteName: "默认站", Items: []Item{{ID: 1, Type: "comment", Text: "x"}}})

	for _, view := range []string{"dynamics", "following", "fans", "messages"} {
		if !strings.Contains(got, `data-social-view="`+view+`"`) {
			t.Errorf("tab %q (data-social-view) missing:\n%s", view, got)
		}
	}
	if !strings.Contains(got, `data-social-view="dynamics"`) {
		t.Errorf("dynamics tab missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="social_following">我的关注</small>`) {
		t.Errorf("following tab label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="social_fans">我的粉丝</small>`) {
		t.Errorf("fans tab label missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="social_messages">私信</strong>`) {
		t.Errorf("messages tab label missing:\n%s", got)
	}
	if !strings.Contains(got, `<section class="mac-social__conversation" data-social-conversation hidden>`) {
		t.Errorf("conversation composer missing:\n%s", got)
	}
	if !strings.Contains(got, `<textarea maxlength="500" data-social-message-input data-placeholder="social_message_placeholder" placeholder="输入私信内容"></textarea>`) {
		t.Errorf("composer textarea missing:\n%s", got)
	}
	if !strings.Contains(got, `data-social-send data-lang="social_send">发送</button>`) {
		t.Errorf("composer send button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="social_friend_dynamics" type="button" data-social-subview="dynamics">好友动态</button>`) {
		t.Errorf("subtabs friend-dynamics button missing:\n%s", got)
	}
}

// TestRenderEscapesContent is the XSS counterexample: body text, title, nav
// labels, unregistered type labels and content URLs are escaped once by
// html/template (no raw markup), and unsafe URL schemes are neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Title:    `合成 <圈子> "标题" & 详情`,
		Nav: []NavItem{
			{Title: "我的 <b>圈子</b>", URL: "/user/dynamics?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Items: []Item{
			{ID: 1, Type: "comment", Text: `<script>alert("xss")</script> & 正文`, CreatedAt: `2026-12-18 <b>10:00</b>`},
			{ID: 2, Type: "<b>x</b>", MID: 1, RID: 100, ContentURL: "javascript:alert(2)"},
		},
	})

	const escapedTitle = "合成 &lt;圈子&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<script>alert") {
		t.Errorf("body text markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt; &amp; 正文") {
		t.Errorf("escaped body text missing:\n%s", got)
	}
	if strings.Contains(got, `<b>10:00</b>`) {
		t.Errorf("created_at markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<b>圈子</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;圈子&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/dynamics?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	// An unregistered dynamic type renders its raw value as an escaped label.
	if !strings.Contains(got, "&lt;b&gt;x&lt;/b&gt;") {
		t.Errorf("unregistered type label not escaped:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty timeline renders the server-side
// 暂无内容/这里还没有新动态 placeholder, still without JavaScript, without item
// rows and with the pager hidden (v11 `{% if _list is empty %} hidden`).
func TestRenderEmptyState(t *testing.T) {
	got := renderPage(t, Page{SiteName: "默认站", Title: DynamicsTitle("默认站")})

	if !strings.Contains(got, `<div class="mac-social__empty" data-social-empty>`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="social_empty" data-social-empty-title>暂无内容</strong>`) {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_616a1122b4" data-social-empty-copy>这里还没有新动态</small>`) {
		t.Errorf("empty-state copy missing:\n%s", got)
	}
	if strings.Contains(got, "mac-social__item") {
		t.Errorf("empty page must not render item rows:\n%s", got)
	}
	if !strings.Contains(got, `<nav class="mac-social__pager" hidden data-next-cursor="">`) {
		t.Errorf("empty page must render a hidden pager:\n%s", got)
	}
	assertNoScript(t, got)
	assertNoCanonical(t, got)
}

// TestRenderTypeLabels asserts all seven registered dynamic types render their
// v11 zh-Hans label with the matching data-lang key (收藏/评论/回复/关注/分享/
// 弹幕/聊天).
func TestRenderTypeLabels(t *testing.T) {
	cases := map[string]string{
		"fav":     "收藏",
		"comment": "评论",
		"reply":   "回复",
		"follow":  "关注",
		"share":   "分享",
		"danmaku": "弹幕",
		"chat":    "聊天",
	}
	for typ, label := range cases {
		got := renderPage(t, Page{
			SiteName: "默认站",
			Items:    []Item{{ID: 1, Type: typ, Text: "正文", CreatedAt: "2026-12-18 10:00:00"}},
		})
		if !strings.Contains(got, label) {
			t.Errorf("type %q label %q missing:\n%s", typ, label, got)
		}
		if !strings.Contains(got, `data-type="`+typ+`"`) {
			t.Errorf("type %q data-type attribute missing:\n%s", typ, got)
		}
	}
	// The footer type label carries the v11 data-lang key.
	if !strings.Contains(renderPage(t, Page{SiteName: "默认站", Items: []Item{{ID: 1, Type: "fav", Text: "x"}}}),
		`data-lang="string_fav">收藏</span>`) {
		t.Errorf("fav type label data-lang key missing")
	}
}

// TestRenderActionText asserts the three body-less types synthesize the v11
// action text (关注了用户 / 收藏了+模块 / 分享了+模块) and that a body-less
// comment renders no body row.
func TestRenderActionText(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "follow", PID: 9},
			{ID: 2, Type: "fav", MID: 1, RID: 100},
			{ID: 3, Type: "share", MID: 12, RID: 300},
			{ID: 4, Type: "comment"},
		},
	})

	if !strings.Contains(got, `data-lang="ui_d35c4637ef">关注了用户</span>`) {
		t.Errorf("follow action text missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_a5befcc790">收藏了</span> <span data-lang="ui_f3b2dbff60">影片</span>`) {
		t.Errorf("fav action text missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_a9d83aa55a">分享了</span> <span data-lang="ui_fe14807693">漫画</span>`) {
		t.Errorf("share action text missing:\n%s", got)
	}
	// A body-less comment renders no text row (v11 _act gate leaves it empty).
	if strings.Contains(got, `mac-social__text mac-moments__text"></div>`) {
		t.Errorf("body-less comment must not render an empty text row:\n%s", got)
	}
}

// TestRenderContentLink asserts the 查看内容 link: rendered only when
// rid>0 and mid in [1,2,12], using the pre-resolved ContentURL when set, else
// the url_rule factory default per module.
func TestRenderContentLink(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "comment", MID: 1, RID: 100, Text: "a"},
			{ID: 2, Type: "comment", MID: 2, RID: 200, Text: "b"},
			{ID: 3, Type: "comment", MID: 12, RID: 300, Text: "c"},
			{ID: 4, Type: "comment", MID: 1, RID: 400, Text: "d", ContentURL: "/custom/vod/400.html"},
		},
	})

	if !strings.Contains(got, `href="/vod/100.html"`) {
		t.Errorf("mid=1 factory-default content link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/art/200.html"`) {
		t.Errorf("mid=2 factory-default content link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/manga/300.html"`) {
		t.Errorf("mid=12 factory-default content link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/custom/vod/400.html"`) {
		t.Errorf("pre-resolved content link missing:\n%s", got)
	}

	// rid=0 or mid outside [1,2,12] renders no content link.
	noLink := renderPage(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "comment", MID: 1, RID: 0, Text: "a"},
			{ID: 2, Type: "comment", MID: 3, RID: 5, Text: "b"},
			{ID: 3, Type: "comment", MID: 8, RID: 9, Text: "c"},
		},
	})
	if strings.Contains(noLink, "mac-moments__content-link") {
		t.Errorf("content link must not render for rid=0 or mid outside [1,2,12]:\n%s", noLink)
	}
}

// TestRenderPagination asserts the cursor pager: a next_cursor renders a plain
// 下一页 server-side link (JS-free navigation) with data-next-cursor, and the
// end of stream renders the 没有更多了 marker and a disabled 下一页.
func TestRenderPagination(t *testing.T) {
	next := int64(30)
	withNext := renderPage(t, Page{
		SiteName:   "默认站",
		Items:      []Item{{ID: 31, Type: "comment", Text: "x"}},
		NextCursor: &next,
	})
	if !strings.Contains(withNext, `<nav class="mac-social__pager" data-next-cursor="30">`) {
		t.Errorf("pager data-next-cursor attribute missing:\n%s", withNext)
	}
	if !strings.Contains(withNext, `<a href="/user/dynamics?cursor=30" data-social-page="next" data-lang="string_next">下一页</a>`) {
		t.Errorf("next-page link missing:\n%s", withNext)
	}
	if !strings.Contains(withNext, `<span data-social-page-label><span data-lang="ui_bec33d3149">已加载</span> 1 <span data-lang="ui_cc1bacb511">条</span></span>`) {
		t.Errorf("loaded-count label missing:\n%s", withNext)
	}
	if !strings.Contains(withNext, `data-social-page="prev" disabled data-lang="string_prev">上一页</button>`) {
		t.Errorf("disabled prev button missing:\n%s", withNext)
	}
	if strings.Contains(withNext, "没有更多了") {
		t.Errorf("end marker must not render while next_cursor is set:\n%s", withNext)
	}

	end := renderPage(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 31, Type: "comment", Text: "x"}},
	})
	if strings.Contains(end, `href="/user/dynamics?cursor=`) {
		t.Errorf("end of stream must not render a next-page link:\n%s", end)
	}
	if !strings.Contains(end, `data-social-page="next" disabled data-lang="string_next">下一页</button>`) {
		t.Errorf("end of stream must render a disabled 下一页 button:\n%s", end)
	}
	if !strings.Contains(end, "没有更多了") {
		t.Errorf("end marker missing:\n%s", end)
	}
	if !strings.Contains(end, `mac-social__infinite is-end`) {
		t.Errorf("infinite is-end marker class missing at end of stream:\n%s", end)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/dynamics — the items reuse the GET /api/feed/me wire item plus the
// optional content_url enrichment — and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	next := int64(42)
	p := Page{
		SiteName: "默认站", Title: "我的圈子 - 默认站", Lang: "zh-Hans",
		Nav: []NavItem{{Title: "我的圈子", URL: "/user/dynamics"}},
		Items: []Item{
			{ID: 42, UserID: 7, Type: "fav", MID: 1, RID: 1001, PID: 0, Text: "", CreatedAt: "2026-12-18 10:00:00"},
		},
		NextCursor: &next,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"我的圈子 - 默认站","lang":"zh-Hans","nav":[{"title":"我的圈子","url":"/user/dynamics"}],"items":[{"id":42,"user_id":7,"type":"fav","mid":1,"rid":1001,"pid":0,"text":"","created_at":"2026-12-18 10:00:00"}],"next_cursor":42}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestItemMirrorsFeedModel locks the Item field set to the D11 feed read model
// (id/user_id/type/mid/rid/pid/text/created_at) plus the SSR-only content_url
// enrichment (omitempty).
func TestItemMirrorsFeedModel(t *testing.T) {
	base := Item{ID: 7, UserID: 3, Type: "comment", MID: 1, RID: 9, PID: 0, Text: "hi", CreatedAt: "2026-12-18 10:00:00"}
	b, err := json.Marshal(base)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got, want := string(b), `{"id":7,"user_id":3,"type":"comment","mid":1,"rid":9,"pid":0,"text":"hi","created_at":"2026-12-18 10:00:00"}`; got != want {
		t.Errorf("Item marshal contract mismatch:\n got: %s\nwant: %s", got, want)
	}

	enriched := base
	enriched.ContentURL = "/vod/9.html"
	b2, err := json.Marshal(enriched)
	if err != nil {
		t.Fatalf("marshal enriched: %v", err)
	}
	if !strings.Contains(string(b2), `"content_url":"/vod/9.html"`) {
		t.Errorf("enriched Item must carry content_url:\n%s", b2)
	}
}

// TestAuthorAlwaysMe locks the v11 `_author = '我'` invariant: every row is the
// member's own dynamic, so the author label is 我 regardless of UserID.
func TestAuthorAlwaysMe(t *testing.T) {
	got := renderPage(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 1, UserID: 999, Type: "comment", Text: "x"}},
	})
	if !strings.Contains(got, `data-user-name="我">`) {
		t.Errorf("avatar author label must be 我:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_1681525453">我</button>`) {
		t.Errorf("name author label must be 我:\n%s", got)
	}
	if !strings.Contains(got, `src="/theme/default/images/member/touxiang.png" alt="我"`) {
		t.Errorf("avatar fallback image (alt=我) missing:\n%s", got)
	}
}

// TestRenderErrorPropagation asserts Render surfaces template write errors
// (错误态: the SSR handler maps a non-nil error to the controlled error page;
// this slice must not swallow it).
func TestRenderErrorPropagation(t *testing.T) {
	err := Render(failWriter{}, Page{SiteName: "默认站", Items: []Item{{ID: 1, Type: "comment", Text: "x"}}})
	if err == nil {
		t.Fatal("Render must propagate the writer error, got nil")
	}
	if !strings.Contains(err.Error(), "write boom") {
		t.Errorf("unexpected render error: %v", err)
	}
}

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if dynamicsTmpl.Lookup("dynamics.html") == nil {
		t.Errorf("Lookup(%q) is nil", "dynamics.html")
	}
}

// TestNextCursorValue locks the pager cursor stringification: nil → "" and a
// value → its decimal form (v11 `_next|default("")`).
func TestNextCursorValue(t *testing.T) {
	var p Page
	if p.NextCursorValue() != "" {
		t.Errorf("nil cursor NextCursorValue = %q, want \"\"", p.NextCursorValue())
	}
	if p.HasNext() {
		t.Errorf("nil cursor must not report HasNext")
	}
	cur := int64(30)
	p.NextCursor = &cur
	if p.NextCursorValue() != "30" {
		t.Errorf("NextCursorValue = %q, want \"30\"", p.NextCursorValue())
	}
	if p.NextHref() != "/user/dynamics?cursor=30" {
		t.Errorf("NextHref = %q, want %q", p.NextHref(), "/user/dynamics?cursor=30")
	}
	if !p.HasNext() {
		t.Errorf("set cursor must report HasNext")
	}
}

// TestPagerURLComposition locks the no-JS cursor-pager URL format.
func TestPagerURLComposition(t *testing.T) {
	cur := int64(99)
	got := renderPage(t, Page{SiteName: "默认站", Items: []Item{{ID: 100, Type: "comment", Text: "x"}}, NextCursor: &cur})
	if !strings.Contains(got, `href="/user/dynamics?cursor=`+strconv.FormatInt(cur, 10)+`"`) {
		t.Errorf("cursor page link missing:\n%s", got)
	}
}
