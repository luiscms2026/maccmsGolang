package userdynamics

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p Page) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func noCanonical(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, "canonical") {
		t.Errorf("member-center page must not emit page.canonical:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("member-center page must not emit a canonical link:\n%s", got)
	}
}

func noJS(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("first screen must not emit javascript: URLs:\n%s", got)
	}
}

// TestRenderNoJSFirstScreen locks the /user/dynamics first screen: a standalone
// document with the 我的圈子 title, the 我的动态 section, the server-rendered
// item list (author 我, body text, type label, created_at) and no <script>, no
// canonical — matching 11-social.md E (GET /user/dynamics renders 我的动态
// first screen, data same-source as GET /api/feed/me).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "我的圈子 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的圈子", URL: "/user/dynamics"}, {Title: "我的资料", URL: "/user/info"}},
		Items: []Item{
			{ID: 42, UserID: 7, Type: "comment", MID: 1, RID: 1001, Text: "这部不错", CreatedAt: "2026-12-18 10:00:00"},
			{ID: 41, UserID: 7, Type: "fav", MID: 2, RID: 2002, Text: "", CreatedAt: "2026-12-18 09:30:00"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的圈子 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1>我的圈子</h1>`) {
		t.Errorf("hero h1 missing:\n%s", got)
	}
	if !strings.Contains(got, `<h2>我的动态</h2>`) {
		t.Errorf("section h2 missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-social__list"`) {
		t.Errorf("dynamics list missing:\n%s", got)
	}
	if !strings.Contains(got, "这部不错") {
		t.Errorf("item body text missing:\n%s", got)
	}
	if !strings.Contains(got, "收藏了文章") {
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
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty timeline renders a readable server-side
// placeholder (暂无内容 / 这里还没有新动态) without JavaScript — the "无动态时
// 空态可读" acceptance.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Title: "我的圈子 - 默认站"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, "暂无内容") {
		t.Errorf("empty-state title missing:\n%s", got)
	}
	if !strings.Contains(got, "这里还没有新动态") {
		t.Errorf("empty-state copy missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-social__empty"`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if strings.Contains(got, "mac-social__list") {
		t.Errorf("empty timeline must not render the item list:\n%s", got)
	}
	if strings.Contains(got, "mac-social__pager") {
		t.Errorf("empty timeline must not render the pager:\n%s", got)
	}
}

// TestRenderTypeLabels asserts all seven registered dynamic types render their
// v11 zh-Hans label (收藏/评论/回复/关注/分享/弹幕/聊天).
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
		got := render(t, Page{
			SiteName: "默认站",
			Items:    []Item{{ID: 1, Type: typ, Text: "正文", CreatedAt: "2026-12-18 10:00:00"}},
		})
		if !strings.Contains(got, label) {
			t.Errorf("type %q label %q missing:\n%s", typ, label, got)
		}
	}
}

// TestRenderActionText asserts the three body-less types synthesize the v11
// action text and that a body-less comment renders no body row.
func TestRenderActionText(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "follow", PID: 9},
			{ID: 2, Type: "fav", MID: 1, RID: 100},
			{ID: 3, Type: "share", MID: 12, RID: 300},
			{ID: 4, Type: "comment"},
		},
	})

	if !strings.Contains(got, "关注了用户") {
		t.Errorf("follow action text missing:\n%s", got)
	}
	if !strings.Contains(got, "收藏了影片") {
		t.Errorf("fav action text missing:\n%s", got)
	}
	if !strings.Contains(got, "分享了漫画") {
		t.Errorf("share action text missing:\n%s", got)
	}
	// A body-less comment renders no text row (v11 _act gate leaves it empty).
	if strings.Contains(got, `class="mac-social__text mac-moments__text"></div>`) {
		t.Errorf("body-less comment must not render an empty text row:\n%s", got)
	}
}

// TestRenderEscapesContent asserts titles, nav labels and item text are escaped
// and unsafe URL schemes are neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <圈子> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>圈子</b>", URL: "/user/dynamics?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Items: []Item{
			{ID: 1, Type: "comment", Text: `带 <b>标签</b> & "引号"`, CreatedAt: "2026-12-18 10:00:00"},
		},
	})

	const escaped = "合成 &lt;圈子&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escaped+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if strings.Contains(got, "<b>圈子</b>") || strings.Contains(got, "<b>标签</b>") {
		t.Errorf("embedded markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;圈子&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, "带 &lt;b&gt;标签&lt;/b&gt; &amp; &#34;引号&#34;") {
		t.Errorf("escaped item text missing:\n%s", got)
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
}

// TestRenderPagination asserts the cursor pager: a next_cursor renders a plain
// 下一页 link (JS-free navigation), and the end of stream renders 没有更多了.
func TestRenderPagination(t *testing.T) {
	next := int64(30)
	withNext := render(t, Page{
		SiteName:   "默认站",
		Items:      []Item{{ID: 31, Type: "comment", Text: "x"}},
		NextCursor: &next,
	})
	if !strings.Contains(withNext, `href="/user/dynamics?cursor=30"`) {
		t.Errorf("next-page link missing:\n%s", withNext)
	}
	if !strings.Contains(withNext, "已加载 1 条") {
		t.Errorf("loaded-count label missing:\n%s", withNext)
	}
	if strings.Contains(withNext, "没有更多了") {
		t.Errorf("end marker must not render while next_cursor is set:\n%s", withNext)
	}

	end := render(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 31, Type: "comment", Text: "x"}},
	})
	if strings.Contains(end, `href="/user/dynamics?cursor=`) {
		t.Errorf("end of stream must not render a next-page link:\n%s", end)
	}
	if !strings.Contains(end, "没有更多了") {
		t.Errorf("end marker missing:\n%s", end)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/dynamics — the items reuse the GET /api/feed/me wire item exactly
// — and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	next := int64(42)
	p := Page{
		SiteName: "默认站", Title: "我的圈子 - 默认站", Lang: "zh-Hans",
		Nav: []page.Item{{Title: "我的圈子", URL: "/user/dynamics"}},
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

// TestTemplateNames locks the lookup name the render entrypoint uses.
func TestTemplateNames(t *testing.T) {
	if templates.Lookup("user_dynamics.html") == nil {
		t.Error(`Lookup("user_dynamics.html") is nil`)
	}
}
