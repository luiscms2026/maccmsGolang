package usergbook

import (
	"encoding/json"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func render(t *testing.T, p GbookPage) string {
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

// TestRenderGbookNoJSFirstScreen locks the default theme 我的留言 document
// shell: a standalone HTML document with the resolved title, the member-center
// shell, the heading, item content/reply/time, no canonical and no <script>.
func TestRenderGbookNoJSFirstScreen(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Title:    "我的留言 - 默认站",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Items: []GbookItem{
			{
				ID: 41, RID: 3, Status: 1,
				Content:   template.HTML("这里有一条 <b>留言</b> 内容 &amp; 更多"),
				Reply:     template.HTML("管理员回复 &lt;已处理&gt;"),
				RepliedAt: "2026-12-18 10:00:00",
				CreatedAt: "3天前",
			},
		},
		Page: 1, PerPage: 20, Total: 1,
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>我的留言 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `class="user-gbook-body"`) {
		t.Errorf("page body class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="member-wrap member-wrap-bg"`) {
		t.Errorf("member-center shell missing:\n%s", got)
	}
	if !strings.Contains(got, "我的留言") {
		t.Errorf("heading missing:\n%s", got)
	}
	if !strings.Contains(got, `class="comment-list__item" data-id="41"`) {
		t.Errorf("message item missing:\n%s", got)
	}
	if !strings.Contains(got, "管理员") || !strings.Contains(got, "管理员回复") {
		t.Errorf("admin reply block missing:\n%s", got)
	}
	if !strings.Contains(got, "3天前") {
		t.Errorf("created_at missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info"`) {
		t.Errorf("left-nav link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	// Total=1, PerPage=20 => single page, no pager.
	if strings.Contains(got, `class="member-page"`) {
		t.Errorf("single page must not render the pager:\n%s", got)
	}
}

// TestRenderGbookEmptyState asserts the server-rendered 暂无留言 placeholder
// appears with no items, no pager, no item rows, no canonical and no <script>.
func TestRenderGbookEmptyState(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Title:    "我的留言 - 默认站",
		Page:     1, PerPage: 20, Total: 0,
	})

	if !strings.Contains(got, "暂无留言") {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, `class="comment-list__item"`) || strings.Contains(got, `class="comment-list"`) {
		t.Errorf("empty list must not render item rows:\n%s", got)
	}
	if strings.Contains(got, `class="member-page"`) {
		t.Errorf("empty list must not render the pager:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)
}

// TestRenderGbookEscapesMetadata asserts title, site name, nav labels and
// created_at are context-escaped and unsafe nav URL schemes are neutralized.
func TestRenderGbookEscapesMetadata(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Title:    `我的 <留言> "标题" & 详情`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
		Items: []GbookItem{
			{ID: 1, Content: "c", CreatedAt: `<time> & "stamp"`},
		},
		Page: 1, PerPage: 20, Total: 1,
	})

	const escapedTitle = "我的 &lt;留言&gt; &#34;标题&#34; &amp; 详情"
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
	if !strings.Contains(got, "&lt;time&gt; &amp; &#34;stamp&#34;") {
		t.Errorf("created_at not escaped:\n%s", got)
	}
	if strings.Contains(got, "<time>") {
		t.Errorf("raw created_at markup was not escaped:\n%s", got)
	}
}

// TestRenderGbookTitleFallbackEscapesSiteName locks the title fallback: when
// Title is empty the document title falls back to SiteName, still escaped.
func TestRenderGbookTitleFallbackEscapesSiteName(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: `合成 <站> "名" & 详情`,
		Page:     1, PerPage: 20, Total: 0,
	})

	if !strings.Contains(got, "<title>合成 &lt;站&gt; &#34;名&#34; &amp; 详情</title>") {
		t.Errorf("escaped site-name fallback title missing:\n%s", got)
	}
	if strings.Contains(got, "<站>") {
		t.Errorf("raw site-name markup was not escaped:\n%s", got)
	}
}

// TestRenderGbookContentNotDoubleEscaped locks the domain-11 escaping contract:
// Content/Reply are the read model's Restore() output (single-escaped) and must
// be emitted verbatim (v11 `|raw`), not re-escaped into a double-escaped form.
func TestRenderGbookContentNotDoubleEscaped(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Items: []GbookItem{
			{
				ID:      1,
				Content: template.HTML("你好 &lt;b&gt;加粗&lt;/b&gt; &amp; 引号 &#34;x&#34;"),
				Reply:   template.HTML("回复 &lt;i&gt;斜体&lt;/i&gt; &amp; 结束"),
			},
		},
		Page: 1, PerPage: 20, Total: 1,
	})

	// The already-escaped entities survive as-is (no double escape).
	if !strings.Contains(got, "你好 &lt;b&gt;加粗&lt;/b&gt; &amp; 引号 &#34;x&#34;") {
		t.Errorf("content was re-escaped (double escaping):\n%s", got)
	}
	if !strings.Contains(got, "回复 &lt;i&gt;斜体&lt;/i&gt; &amp; 结束") {
		t.Errorf("reply was re-escaped (double escaping):\n%s", got)
	}
	// No &amp;lt; (the double-escaped form) may appear.
	if strings.Contains(got, "&amp;lt;") {
		t.Errorf("double-escaped entity emitted:\n%s", got)
	}
}

// TestRenderGbookEmojiReplace locks the v10 mac_em_replace port: [em:N] codes
// become the fixed server-generated <img>, non-digit or bare codes stay text,
// and reply is not em-replaced.
func TestRenderGbookEmojiReplace(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Items: []GbookItem{
			{
				ID:      1,
				Content: template.HTML("笑一个 [em:1] 再来 [em:12] 空 [em:] 非数字 [em:ab] 已转义 &lt;b&gt;"),
			},
		},
		Page: 1, PerPage: 20, Total: 1,
	})

	if !strings.Contains(got, `<img src="/static/images/face/1.gif" border=0/>`) {
		t.Errorf("[em:1] not replaced:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/static/images/face/12.gif" border=0/>`) {
		t.Errorf("[em:12] not replaced:\n%s", got)
	}
	if !strings.Contains(got, `<img src="/static/images/face/.gif" border=0/>`) {
		t.Errorf("[em:] (empty digits) not replaced faithfully:\n%s", got)
	}
	if strings.Contains(got, "[em:ab]") == false {
		t.Errorf("[em:ab] non-digit code was replaced (must stay text):\n%s", got)
	}
	// Existing entities are not re-escaped inside the emoji pipeline.
	if !strings.Contains(got, "&lt;b&gt;") {
		t.Errorf("escaped entity corrupted by emoji replacement:\n%s", got)
	}
}

// TestRenderGbookReplyAbsent asserts the admin reply block is omitted when the
// item has no reply.
func TestRenderGbookReplyAbsent(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Items:    []GbookItem{{ID: 1, Content: "没有回复"}},
		Page:     1, PerPage: 20, Total: 1,
	})

	if strings.Contains(got, "comment-list__reply") {
		t.Errorf("reply block must be omitted without a reply:\n%s", got)
	}
	if strings.Contains(got, "管理员") {
		t.Errorf("管理员 label must be omitted without a reply:\n%s", got)
	}
	if !strings.Contains(got, "没有回复") {
		t.Errorf("content missing:\n%s", got)
	}
}

// TestRenderGbookPager asserts the server-rendered prev/next pager appears only
// for multi-page results, with no-JS hrefs.
func TestRenderGbookPager(t *testing.T) {
	got := render(t, GbookPage{
		SiteName: "默认站",
		Items:    []GbookItem{{ID: 1, Content: "a"}, {ID: 2, Content: "b"}},
		Page:     2, PerPage: 1, Total: 3,
	})

	if !strings.Contains(got, `class="member-page"`) {
		t.Errorf("multi-page pager missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="prev" href="/user/gbook?page=1"`) {
		t.Errorf("prev link missing:\n%s", got)
	}
	if !strings.Contains(got, `rel="next" href="/user/gbook?page=3"`) {
		t.Errorf("next link missing:\n%s", got)
	}
	if !strings.Contains(got, "第 2 页 / 共 3 页") {
		t.Errorf("pager status missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("pager must not depend on JavaScript:\n%s", got)
	}
}

// TestGbookPagerMethods locks the pagination arithmetic mirroring v11
// _pager.twig (pg_count = ceil(total/per_page)).
func TestGbookPagerMethods(t *testing.T) {
	cases := []struct {
		name     string
		page     GbookPage
		total    int
		hasPager bool
		hasPrev  bool
		hasNext  bool
		prev     int
		next     int
	}{
		{"zero total", GbookPage{Page: 1, PerPage: 20, Total: 0}, 0, false, false, false, 1, 0},
		{"single page", GbookPage{Page: 1, PerPage: 20, Total: 5}, 1, false, false, false, 1, 1},
		{"default per page", GbookPage{Page: 1, PerPage: 0, Total: 41}, 3, true, false, true, 1, 2},
		{"last page", GbookPage{Page: 3, PerPage: 20, Total: 41}, 3, true, true, false, 2, 3},
		{"middle page", GbookPage{Page: 2, PerPage: 20, Total: 41}, 3, true, true, true, 1, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.page.TotalPages(); got != tc.total {
				t.Errorf("TotalPages() = %d, want %d", got, tc.total)
			}
			if got := tc.page.HasPager(); got != tc.hasPager {
				t.Errorf("HasPager() = %v, want %v", got, tc.hasPager)
			}
			if got := tc.page.HasPrev(); got != tc.hasPrev {
				t.Errorf("HasPrev() = %v, want %v", got, tc.hasPrev)
			}
			if got := tc.page.HasNext(); got != tc.hasNext {
				t.Errorf("HasNext() = %v, want %v", got, tc.hasNext)
			}
			if got := tc.page.PrevPage(); got != tc.prev {
				t.Errorf("PrevPage() = %d, want %d", got, tc.prev)
			}
			if got := tc.page.NextPage(); got != tc.next {
				t.Errorf("NextPage() = %d, want %d", got, tc.next)
			}
		})
	}
}

// TestGbookItemHasReply locks the v11 gbook.twig reply gate (the reply block
// renders only for a non-empty reply).
func TestGbookItemHasReply(t *testing.T) {
	if (GbookItem{}).HasReply() {
		t.Errorf("empty reply must report no reply")
	}
	if !(GbookItem{Reply: template.HTML("回复")}).HasReply() {
		t.Errorf("non-empty reply must report a reply")
	}
}

// TestGbookPageJSONContract locks the wire shape the internal page API must
// produce for /user/gbook, proves the model has no canonical field, and that it
// round-trips losslessly.
func TestGbookPageJSONContract(t *testing.T) {
	p := GbookPage{
		SiteName: "默认站",
		Title:    "我的留言 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		Items: []GbookItem{
			{
				ID: 41, RID: 3, Status: 1,
				Content:   template.HTML("你好 &lt;b&gt;世界&lt;/b&gt;"),
				Reply:     template.HTML("回复"),
				RepliedAt: "2026-12-18 10:00:00",
				CreatedAt: "3天前",
			},
		},
		Page: 1, PerPage: 20, Total: 1,
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("GbookPage must not expose a canonical field: %s", b)
	}

	var back GbookPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestGbookItemJSONShape locks the item field names/order mirroring v11
// listMine() ({id,rid,content,status,reply,replied_at,created_at}).
func TestGbookItemJSONShape(t *testing.T) {
	it := GbookItem{
		ID: 41, RID: 3, Status: 1,
		Content:   template.HTML("内容"),
		Reply:     template.HTML("回复"),
		RepliedAt: "2026-12-18 10:00:00",
		CreatedAt: "3天前",
	}
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":41,"rid":3,"content":"内容","status":1,"reply":"回复","replied_at":"2026-12-18 10:00:00","created_at":"3天前"}`
	if string(b) != want {
		t.Errorf("item JSON contract mismatch:\n got: %s\nwant: %s", b, want)
	}
}

// TestTemplateName locks the lookup name the render entrypoint uses: ParseFS
// names the template by its base name ("gbook.html"), the name the shared
// renderer must dispatch to once the embed glob includes
// templates/default/user_gbook/*.
func TestTemplateName(t *testing.T) {
	if gbookTmpl.Name() != "gbook.html" {
		t.Errorf("template base name = %q, want %q", gbookTmpl.Name(), "gbook.html")
	}
	if gbookTmpl.Lookup("gbook.html") == nil {
		t.Errorf("Lookup(%q) is nil", "gbook.html")
	}
}
