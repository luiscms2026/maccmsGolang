package usernotify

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

// TestRenderNoJSFirstScreen locks the /user/notify first screen: a standalone
// document with the 消息中心 title, the type tab bar, the server-rendered item
// list (type label, created_at, title, unread dot, body) and no <script>, no
// canonical — matching 12-notify.md E (GET /user/notify renders the message
// center first screen, data same-source as GET /api/notifications).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    "消息中心 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "消息中心", URL: "/user/notify"}, {Title: "我的资料", URL: "/user/info"}},
		Items: []Item{
			{ID: 7, Type: "system.broadcast", Title: "停机维护公告", Content: "今晚 22:00 例行维护", Link: "/vod/1", IsRead: false, IsBroadcast: true, CreatedAt: "2026-12-18 10:00:00"},
			{ID: 6, Type: "comment.reply", Title: "你的评论有回复", Content: "写得不错", IsRead: true, CreatedAt: "2026-12-18 09:30:00"},
		},
		Total:   2,
		Page:    1,
		PerPage: 20,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>消息中心 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="page-user-notify">`) {
		t.Errorf("body class missing:\n%s", got)
	}
	if !strings.Contains(got, `data-mac-notify-page`) {
		t.Errorf("notify page marker missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="notify_title">消息中心</span>`) {
		t.Errorf("sub-page bar title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-notify-list"`) {
		t.Errorf("notify list missing:\n%s", got)
	}
	if !strings.Contains(got, "停机维护公告") {
		t.Errorf("item title missing:\n%s", got)
	}
	if !strings.Contains(got, "公告") {
		t.Errorf("broadcast type label missing:\n%s", got)
	}
	if !strings.Contains(got, "回复") {
		t.Errorf("reply type label missing:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-18 10:00:00") {
		t.Errorf("created_at time missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="notify_unread">未读</span>`) {
		t.Errorf("unread dot missing on unread item:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/notify"`) {
		t.Errorf("left-nav notify link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderEmptyState asserts an empty timeline renders a readable
// server-side placeholder (暂无消息 + data-hint) without JavaScript and with
// the pager hidden (data-pagecount=0) — the "无消息时空态可读" acceptance.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", Title: "消息中心 - 默认站", PerPage: 20})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	noJS(t, got)
	noCanonical(t, got)

	if !strings.Contains(got, "暂无消息") {
		t.Errorf("empty-state text missing:\n%s", got)
	}
	if !strings.Contains(got, "公告、订单和系统提醒都会出现在这里") {
		t.Errorf("empty-state hint missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-notify-empty"`) {
		t.Errorf("empty-state container missing:\n%s", got)
	}
	if strings.Contains(got, "mac-notify-list") {
		t.Errorf("empty timeline must not render the item list:\n%s", got)
	}
	if !strings.Contains(got, `data-pagecount="0"`) {
		t.Errorf("empty timeline pager must report zero pages:\n%s", got)
	}
}

// TestRenderTypeLabels asserts every registered notify type renders its v11
// zh-Hans label (公告/系统/订单/VIP/活动/回复/私信/关注/积分) and the
// data-lang i18n key.
func TestRenderTypeLabels(t *testing.T) {
	cases := map[string]struct{ label, lang string }{
		"announce":          {"公告", "notify_type_announce"},
		"system":            {"系统", "notify_type_system"},
		"system.broadcast":  {"公告", "notify_type_announce"},
		"order":             {"订单", "notify_type_order"},
		"vip":               {"VIP", "notify_type_vip"},
		"user.vip_expiring": {"VIP", "notify_type_vip"},
		"trade.vip":         {"VIP", "notify_type_vip"},
		"trade.order":       {"订单", "notify_type_order"},
		"activity":          {"活动", "notify_type_activity"},
		"system.activity":   {"活动", "notify_type_activity"},
		"reply":             {"回复", "notify_type_reply"},
		"comment.reply":     {"回复", "notify_type_reply"},
		"comment.approved":  {"回复", "notify_type_reply"},
		"gbook.reply":       {"回复", "notify_type_reply"},
		"pm":                {"私信", "notify_type_pm"},
		"pm.new":            {"私信", "notify_type_pm"},
		"follow":            {"关注", "notify_type_follow"},
		"follow.new":        {"关注", "notify_type_follow"},
		"points.register":   {"积分", "notify_type_points"},
	}
	for typ, want := range cases {
		got := render(t, Page{
			SiteName: "默认站",
			Items:    []Item{{ID: 1, Type: typ, Title: "标题", IsRead: true}},
		})
		if !strings.Contains(got, ">"+want.label+"</span>") {
			t.Errorf("type %q label %q missing:\n%s", typ, want.label, got)
		}
		if !strings.Contains(got, `data-lang="`+want.lang+`"`) {
			t.Errorf("type %q data-lang %q missing:\n%s", typ, want.lang, got)
		}
	}
}

// TestRenderUnknownTypeFallback asserts an unregistered type renders its raw
// value with an empty data-lang (v11 `_type_text[...]|default(item.type)` and
// `_type_lang[...]` defaulting to the empty string).
func TestRenderUnknownTypeFallback(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 1, Type: "mystery_type", Title: "标题", IsRead: true}},
	})
	if !strings.Contains(got, `>mystery_type</span>`) {
		t.Errorf("unknown type must render its raw value:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="">mystery_type</span>`) {
		t.Errorf("unknown type must render an empty data-lang:\n%s", got)
	}
}

// TestRenderTabs asserts the seven type tabs render with the v11 hrefs and that
// the active tab carries is-active + aria-selected="true".
func TestRenderTabs(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", NotifyType: "system"})

	for _, want := range []string{
		`href="/user/notify"`,
		`href="/user/notify?type=announce"`,
		`href="/user/notify?type=system"`,
		`href="/user/notify?type=order"`,
		`href="/user/notify?type=vip"`,
		`href="/user/notify?type=activity"`,
		`href="/user/notify?type=reply"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("tab link %q missing:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `data-notify-type="system" role="tab" aria-selected="true"`) {
		t.Errorf("active tab must be aria-selected=true:\n%s", got)
	}
	if !strings.Contains(got, `class="is-active"`) {
		t.Errorf("active tab must carry is-active:\n%s", got)
	}
	if !strings.Contains(got, `data-notify-type="announce" role="tab" aria-selected="false"`) {
		t.Errorf("inactive tab must be aria-selected=false:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="notify_mark_all_read">全部已读</button>`) {
		t.Errorf("mark-all-read action missing:\n%s", got)
	}
}

// TestRenderUnreadDot asserts the is-unread class and 未读 dot appear only on
// unread items.
func TestRenderUnreadDot(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "announce", Title: "未读", IsRead: false},
			{ID: 2, Type: "announce", Title: "已读", IsRead: true},
		},
	})

	if !strings.Contains(got, `data-id="1" data-link="" role="button"`) {
		t.Errorf("unread item shell missing:\n%s", got)
	}
	if !strings.Contains(got, `class="mac-notify-item is-unread"`) {
		t.Errorf("unread item must carry is-unread:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="notify_unread">未读</span>`) {
		t.Errorf("unread dot missing:\n%s", got)
	}
	// The read item must not emit an unread dot adjacent to its title 已读.
	if strings.Contains(got, `已读<span class="mac-notify-item__dot"`) {
		t.Errorf("read item must not render an unread dot:\n%s", got)
	}
}

// TestRenderBodyTruncation asserts bodies over 120 runes render a collapsed
// preview (120 runes + …) with the full content in data-full, short bodies
// render whole, and empty bodies render no body block.
func TestRenderBodyTruncation(t *testing.T) {
	long := strings.Repeat("好", 150)
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, Type: "announce", Title: "长正文", Content: long, IsRead: true},
			{ID: 2, Type: "announce", Title: "短正文", Content: "就一句话", IsRead: true},
			{ID: 3, Type: "announce", Title: "无正文", Content: "", IsRead: true},
		},
	})

	if !strings.Contains(got, `class="mac-notify-item__body is-collapsed" data-notify-body`) {
		t.Errorf("long body must render the collapsed container:\n%s", got)
	}
	if !strings.Contains(got, `data-notify-expand`) {
		t.Errorf("long body must render the expand toggle:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="notify_expand">展开</span>`) {
		t.Errorf("expand toggle label missing:\n%s", got)
	}
	if !strings.Contains(got, strings.Repeat("好", 120)+"…</p>") {
		t.Errorf("long body must be truncated to 120 runes + ellipsis:\n%s", got)
	}
	if !strings.Contains(got, `data-full="`+long+`"`) {
		t.Errorf("long body must carry the full content in data-full:\n%s", got)
	}
	if !strings.Contains(got, `>就一句话</p>`) {
		t.Errorf("short body must render whole:\n%s", got)
	}
	// The body-less item renders no body block: its title 无正文 is not
	// followed by a body div.
	if strings.Contains(got, `无正文</div>
            <div class="mac-notify-item__body"`) {
		t.Errorf("body-less item must not render a body block:\n%s", got)
	}
}

// TestRenderEscapesContent asserts titles, nav labels, item text and attribute
// values are escaped and unsafe URL schemes in href are neutralized by
// html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <圈子> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Items: []Item{
			{ID: 1, Type: "comment.reply", Title: `带 <b>标签</b> & "引号"`, Content: `正文 <script>alert("x")</script>`, Link: `"/vod/1?a=1&b=2"`, IsRead: true, CreatedAt: "2026-12-18 10:00:00"},
		},
	})

	const escapedTitle = "合成 &lt;圈子&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
	if !strings.Contains(got, "带 &lt;b&gt;标签&lt;/b&gt; &amp; &#34;引号&#34;") {
		t.Errorf("escaped item title missing:\n%s", got)
	}
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("embedded script in content was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert") {
		t.Errorf("escaped content missing:\n%s", got)
	}
	if !strings.Contains(got, `data-link="&#34;/vod/1?a=1&amp;b=2&#34;"`) {
		t.Errorf("attribute-escaped data-link missing:\n%s", got)
	}
}

// TestRenderPagination asserts the no-JS pager: prev/next render as plain links
// when available, the page label matches v11 `_page / _pages`, the active type
// filter is preserved, and a single-page list hides the pager.
func TestRenderPagination(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 1, Type: "announce", Title: "x", IsRead: true}},
		Total:    45, Page: 2, PerPage: 20,
	})
	if !strings.Contains(got, `href="/user/notify?page=1"`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/notify?page=3"`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-page="2" data-pagecount="3"`) {
		t.Errorf("pager page metadata missing:\n%s", got)
	}
	if !strings.Contains(got, "2 / 3") {
		t.Errorf("page label missing:\n%s", got)
	}
	if strings.Contains(got, `data-notify-page="prev" disabled`) {
		t.Errorf("prev must not be disabled on page 2:\n%s", got)
	}

	typed := render(t, Page{
		SiteName:   "默认站",
		Items:      []Item{{ID: 1, Type: "announce", Title: "x", IsRead: true}},
		NotifyType: "system",
		Total:      45, Page: 2, PerPage: 20,
	})
	if !strings.Contains(typed, `href="/user/notify?type=system&amp;page=1"`) {
		t.Errorf("typed prev-page link must preserve the type filter:\n%s", typed)
	}

	first := render(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 1, Type: "announce", Title: "x", IsRead: true}},
		Total:    45, Page: 1, PerPage: 20,
	})
	if !strings.Contains(first, `data-notify-page="prev" disabled`) {
		t.Errorf("prev must be disabled on page 1:\n%s", first)
	}

	single := render(t, Page{
		SiteName: "默认站",
		Items:    []Item{{ID: 1, Type: "announce", Title: "x", IsRead: true}},
		Total:    1, Page: 1, PerPage: 20,
	})
	if !strings.Contains(single, `class="mac-notify-pager" aria-label="消息分页" data-aria-label="ui_0bb311363a" hidden`) {
		t.Errorf("single-page list must hide the pager:\n%s", single)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/notify — the items reuse the GET /api/notifications wire item
// exactly — and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName: "默认站", Title: "消息中心 - 默认站", Lang: "zh-Hans",
		Nav:        []page.Item{{Title: "消息中心", URL: "/user/notify"}},
		NotifyType: "system",
		Items: []Item{
			{ID: 7, Type: "system.broadcast", Title: "标题", Content: "正文", Link: "/vod/1", IsRead: false, IsBroadcast: true, CreatedAt: "2026-12-18 10:00:00"},
		},
		Total: 25, Page: 2, PerPage: 20,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"消息中心 - 默认站","lang":"zh-Hans","nav":[{"title":"消息中心","url":"/user/notify"}],"notify_type":"system","items":[{"id":7,"type":"system.broadcast","title":"标题","content":"正文","link":"/vod/1","is_read":false,"is_broadcast":true,"created_at":"2026-12-18 10:00:00"}],"total":25,"page":2,"per_page":20}`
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
	if templates.Lookup("notify.html") == nil {
		t.Error(`Lookup("notify.html") is nil`)
	}
}
