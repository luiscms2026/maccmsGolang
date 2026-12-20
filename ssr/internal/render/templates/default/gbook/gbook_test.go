package gbook

import (
	"encoding/json"
	"reflect"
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

// TestRenderGbookNoJSFirstScreen locks the default theme public guestbook
// document shell: a standalone HTML document whose title/keywords/description/
// canonical/robots/hreflang alternates are all served server-side, escaped,
// with no <script>.
func TestRenderGbookNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		Title:       `合成 <留言> "标题" & 详情`,
		Keywords:    "留言板,交流",
		Description: "合成描述 <meta>",
		Canonical:   "https://example.test/gbook",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		Alternates: []Alternate{
			{Lang: "zh-Hans", Href: "https://example.test/gbook"},
			{Lang: "en", Href: "https://example.test/en/gbook"},
		},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	const escapedTitle = "合成 &lt;留言&gt; &#34;标题&#34; &amp; 详情"
	if !strings.Contains(got, "<title>"+escapedTitle+"</title>") {
		t.Errorf("escaped title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="keywords" content="留言板,交流">`) {
		t.Errorf("keywords meta missing:\n%s", got)
	}
	if !strings.Contains(got, `content="合成描述 &lt;meta&gt;"`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if !strings.Contains(got, `href="https://example.test/gbook"`) {
		t.Errorf("canonical link missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="index,follow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="zh-Hans" href="https://example.test/gbook">`) {
		t.Errorf("zh-Hans alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<link rel="alternate" hreflang="en" href="https://example.test/en/gbook">`) {
		t.Errorf("en alternate missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `class="gbook-page"`) {
		t.Errorf("gbook page body class missing:\n%s", got)
	}
	if !strings.Contains(got, "默认站") {
		t.Errorf("site name missing from brand link:\n%s", got)
	}
	if strings.Contains(got, "<留言>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderGbookTitleFallback asserts the v11 title formula
// `_gbook_title - site.name` when no resolved Title is supplied, and the
// DefaultGbookTitle fallback when GbookTitle is empty.
func TestRenderGbookTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})
	if !strings.Contains(got, "<title>我要留言 - 默认站</title>") {
		t.Errorf("computed title missing:\n%s", got)
	}
	if !strings.Contains(got, "我要留言") {
		t.Errorf("board heading missing:\n%s", got)
	}

	got = render(t, Page{SiteName: "默认站", GbookTitle: "给我留言"})
	if !strings.Contains(got, "<title>给我留言 - 默认站</title>") {
		t.Errorf("custom gbook title missing:\n%s", got)
	}
}

// TestRenderGbookItemEscaping is the core escaping contract: content and admin
// reply are the read model's already-restored single-escaped text and must be
// rendered raw (no double-escaping); a member's plain-text display name is
// auto-escaped; a guest's stored already-escaped name is rendered raw.
func TestRenderGbookItemEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{
				ID:        1,
				RID:       0,
				UserID:    7,
				UserName:  "爱丽丝 <b>作者</b>",
				Content:   "我的留言 &lt;b&gt; &amp; 内容",
				Status:    1,
				Reply:     "回复 &lt;em&gt;已读&lt;/em&gt;",
				RepliedAt: "2026-01-02 10:00:00",
				CreatedAt: "2026-01-01 00:00:01",
			},
			{
				ID:        2,
				RID:       0,
				UserID:    0,
				UserName:  "游客&lt;b&gt;",
				Content:   "游客留言 &lt;i&gt;hi&lt;/i&gt;",
				Status:    1,
				CreatedAt: "2026-01-01 00:00:02",
			},
		},
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}

	// Member name is plain text -> auto-escaped, never emitted raw.
	if !strings.Contains(got, "爱丽丝 &lt;b&gt;作者&lt;/b&gt;") {
		t.Errorf("escaped member name missing:\n%s", got)
	}
	if strings.Contains(got, "爱丽丝 <b>作者</b>") {
		t.Errorf("raw member name markup was not escaped:\n%s", got)
	}

	// Guest name is the stored already-escaped snapshot -> raw in the name
	// position, never re-escaped (v11 `item.user_name|raw` for guests).
	if !strings.Contains(got, `<strong class="cmt-name text_line">游客&lt;b&gt;</strong>`) {
		t.Errorf("raw guest name missing from the name position:\n%s", got)
	}
	if strings.Contains(got, `<strong class="cmt-name text_line">游客&amp;lt;b&amp;gt;</strong>`) {
		t.Errorf("guest name was double-escaped:\n%s", got)
	}

	// Content is already restored (single-escaped) -> raw, no double-escape.
	if !strings.Contains(got, "我的留言 &lt;b&gt; &amp; 内容") {
		t.Errorf("raw single-escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "我的留言 &amp;lt;b&amp;gt;") {
		t.Errorf("content was double-escaped:\n%s", got)
	}

	// Admin reply is already restored -> raw, no double-escape.
	if !strings.Contains(got, "回复 &lt;em&gt;已读&lt;/em&gt;") {
		t.Errorf("raw single-escaped admin reply missing:\n%s", got)
	}
	if strings.Contains(got, "管理员") == false {
		t.Errorf("admin reply author label missing:\n%s", got)
	}

	// Item anchor (v11 reply-notification deep link target) and times.
	if !strings.Contains(got, `id="gbook-1"`) || !strings.Contains(got, `id="gbook-2"`) {
		t.Errorf("item #gbook-<id> anchors missing:\n%s", got)
	}
	if !strings.Contains(got, `datetime="2026-01-01 00:00:01"`) {
		t.Errorf("item created_at time missing:\n%s", got)
	}
	if !strings.Contains(got, `datetime="2026-01-02 10:00:00"`) {
		t.Errorf("admin reply time missing:\n%s", got)
	}
	if strings.Contains(got, "<b>") || strings.Contains(got, "<i>") || strings.Contains(got, "<em>") {
		t.Errorf("raw HTML tag survived rendering:\n%s", got)
	}
}

// TestRenderGbookNoReply asserts the admin reply block is omitted when the row
// has no reply, matching v11 gbook_item's `if item.reply`.
func TestRenderGbookNoReply(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: "游客", Content: "无回复", Status: 1, CreatedAt: "2026-01-01 00:00:01"},
		},
	})

	if strings.Contains(got, "cmt-gbook-admin") {
		t.Errorf("admin reply block must be absent without a reply:\n%s", got)
	}
	if strings.Contains(got, "管理员") {
		t.Errorf("admin label must be absent without a reply:\n%s", got)
	}
}

// TestRenderGbookErrorState asserts the error state (错误态) takes precedence
// over the submit form, the message list and the pager: when Page.Error is set
// the page renders a controlled role=alert block and never renders the form,
// item rows, the empty placeholder or a pager, still without JavaScript.
func TestRenderGbookErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Error:      "留言列表加载失败，请稍后重试",
		Items:      []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "正文", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 45, TotalPages: 3},
	})

	if !strings.Contains(got, `<div class="gbook-error" role="alert">留言列表加载失败，请稍后重试</div>`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if strings.Contains(got, `class="gbook_form gbook_font"`) {
		t.Errorf("error page must not render the submit form:\n%s", got)
	}
	if strings.Contains(got, "cmt_each") {
		t.Errorf("error page must not render item rows:\n%s", got)
	}
	if strings.Contains(got, "还没有人留言哎！") {
		t.Errorf("error page must not render the empty placeholder:\n%s", got)
	}
	if strings.Contains(got, `class="mac-paging"`) {
		t.Errorf("error page must not render a pager:\n%s", got)
	}
	if strings.Contains(got, `name="gbook_content"`) {
		t.Errorf("error page must not render the textarea:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	// The document shell (title, heading) must stay readable in the error state.
	if !strings.Contains(got, "<title>我要留言 - 默认站</title>") {
		t.Errorf("error page must keep the document title:\n%s", got)
	}
	if !strings.Contains(got, `<h2 class="title"><span data-lang="message">留言</span></h2>`) {
		t.Errorf("error page must keep the board heading:\n%s", got)
	}
}

// TestRenderEscapesErrorState is the error-state counter-example: a hostile
// error message must be escaped, never injected as markup.
func TestRenderEscapesErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Error:    `加载失败 <b>危险</b> & "重试" <script>alert(1)</script>`,
	})

	if strings.Contains(got, "<b>危险</b>") {
		t.Errorf("error-state markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<script>alert(1)</script>") {
		t.Errorf("error-state script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, `加载失败 &lt;b&gt;危险&lt;/b&gt; &amp; &#34;重试&#34; &lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Errorf("escaped error message missing:\n%s", got)
	}
}

// TestRenderGbookEmptyState asserts the server-rendered empty placeholder
// appears when there are no items, no item rows render, no pager renders, and
// rendering does not fail (empty list must not error).
func TestRenderGbookEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 0, TotalPages: 0},
		Items:      []Item{},
	})

	if !strings.Contains(got, "还没有人留言哎！") {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "cmt_each") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(got, `class="mac-paging"`) && strings.Contains(got, `class="page text_center`) {
		t.Errorf("pager must be absent when there is no pagination:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mycol">0</span>`) {
		t.Errorf("zero total count missing from heading:\n%s", got)
	}
	if !strings.Contains(got, `class="comm_list pannel clearfix"`) {
		t.Errorf("comm_list container must still render (v11 keeps the ul):\n%s", got)
	}
}

// TestRenderGbookHeadingCount asserts the "共 N 条留言，当前第 P 页" heading
// renders the total and current page server-side.
func TestRenderGbookHeadingCount(t *testing.T) {
	got := render(t, Page{
		SiteName:   "默认站",
		Pagination: Pagination{Page: 2, PerPage: 20, Total: 45, TotalPages: 3},
		Items:      []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})

	if !strings.Contains(got, "条留言") || !strings.Contains(got, "当前第") {
		t.Errorf("heading copy missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mycol">45</span>`) {
		t.Errorf("total count missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="mycol">2</span>`) {
		t.Errorf("current page missing:\n%s", got)
	}
}

// TestRenderGbookPager locks the v11 gbook_paging window: 首页/上一页/页码/
// 下一页/尾页 links (with the rid query parameter), the active page mark and
// the surrounding ellipsis gaps, all based on the pager base.
func TestRenderGbookPager(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/gbook",
		RID:         1001,
		Pagination:  Pagination{Page: 3, PerPage: 20, Total: 200, TotalPages: 10},
		Items:       []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})

	if !strings.Contains(got, `href="/gbook?rid=1001&amp;page=1"`) {
		t.Errorf("first-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/gbook?rid=1001&amp;page=2"`) {
		t.Errorf("prev-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/gbook?rid=1001&amp;page=4"`) {
		t.Errorf("next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/gbook?rid=1001&amp;page=10"`) {
		t.Errorf("last-page link missing:\n%s", got)
	}
	// Page window 1..5 with the current page (3) marked active.
	if !strings.Contains(got, `class="hidden_xs active"><a href="/gbook?rid=1001&amp;page=3">3</a>`) {
		t.Errorf("active current page missing:\n%s", got)
	}
	// Trailing gap: "... 10" since cur+2 (5) < total (10).
	if !strings.Contains(got, `<li class="hidden_xs"><span class="btns_disad">...</span></li>`) {
		t.Errorf("trailing ellipsis gap missing:\n%s", got)
	}
	if !strings.Contains(got, "共有") || !strings.Contains(got, "当前") {
		t.Errorf("page tips missing:\n%s", got)
	}
}

// TestRenderGbookPagerLangPrefix asserts the language-prefixed pager base
// (v11 `_base = '/' ~ lang ~ '/gbook'`) and the no-rid page URL shape.
func TestRenderGbookPagerLangPrefix(t *testing.T) {
	got := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/zh-Hans/gbook",
		Pagination:  Pagination{Page: 1, PerPage: 20, Total: 100, TotalPages: 5},
		Items:       []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})

	if !strings.Contains(got, `href="/zh-Hans/gbook?page=2"`) {
		t.Errorf("lang-prefixed next-page link missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/zh-Hans/gbook?page=5"`) {
		t.Errorf("lang-prefixed last-page link missing:\n%s", got)
	}
}

// TestRenderGbookPagerDisabledEdges asserts prev is disabled on page 1 and next
// on the final page, matching v11 btns_disad.
func TestRenderGbookPagerDisabledEdges(t *testing.T) {
	first := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/gbook",
		Pagination:  Pagination{Page: 1, PerPage: 20, Total: 100, TotalPages: 5},
		Items:       []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})
	if !strings.Contains(first, `<a class="btns_disad" data-lang="string_syy">上一页</a>`) {
		t.Errorf("prev link must be disabled on page 1:\n%s", first)
	}
	if strings.Contains(first, `href="/gbook?page=0"`) {
		t.Errorf("prev link must not point below page 1:\n%s", first)
	}

	last := render(t, Page{
		SiteName:    "默认站",
		ChannelBase: "/gbook",
		Pagination:  Pagination{Page: 5, PerPage: 20, Total: 100, TotalPages: 5},
		Items:       []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})
	if !strings.Contains(last, `<a class="btns_disad"><span data-lang="string_xyy">下一页</span></a>`) {
		t.Errorf("next link must be disabled on the last page:\n%s", last)
	}
}

// TestRenderGbookForm asserts the submit form is server-rendered: the
// content-max-len counter (config value or 200 fallback), the rid data
// attribute and the captcha block only when gbook.verify is on.
func TestRenderGbookForm(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Config:   Config{Verify: true, Login: true, ContentMaxLen: 500},
		RID:      9,
	})

	if !strings.Contains(got, `class="gbook_form gbook_font"`) {
		t.Errorf("gbook form missing:\n%s", got)
	}
	if !strings.Contains(got, `data-max-len="500"`) {
		t.Errorf("form data-max-len missing:\n%s", got)
	}
	if !strings.Contains(got, `data-rid="9"`) {
		t.Errorf("form data-rid missing:\n%s", got)
	}
	if !strings.Contains(got, `data-need-login="1"`) {
		t.Errorf("form data-need-login missing:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="1"`) {
		t.Errorf("form data-verify missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="gbook_remaining remaining">500</span>`) {
		t.Errorf("content-max-len counter missing:\n%s", got)
	}
	// Captcha block present because Verify is on.
	if !strings.Contains(got, `<input type="text" name="verify"`) {
		t.Errorf("captcha input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="captcha_id" value="">`) {
		t.Errorf("captcha_id hidden input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `value="提交留言"`) {
		t.Errorf("submit button missing:\n%s", got)
	}
}

// TestRenderGbookFormNoCaptcha asserts the captcha block is absent when
// gbook.verify is off, and the counter falls back to 200 when content_max_len
// is 0.
func TestRenderGbookFormNoCaptcha(t *testing.T) {
	got := render(t, Page{SiteName: "默认站"})

	if strings.Contains(got, `name="verify"`) {
		t.Errorf("captcha block must be absent when verify is off:\n%s", got)
	}
	if strings.Contains(got, `name="captcha_id"`) {
		t.Errorf("captcha_id must be absent when verify is off:\n%s", got)
	}
	if !strings.Contains(got, `data-max-len="200"`) {
		t.Errorf("counter must fall back to 200:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="0"`) {
		t.Errorf("data-verify must be 0 when off:\n%s", got)
	}
}

// TestRenderGbookCanonicalEscaping asserts the canonical URL is context-escaped
// (ampersand -> &amp;) and content is emitted verbatim because the read model
// hands over already-restored (single-escaped) text — html/template must not
// re-escape it (the double-escaping the task forbids).
func TestRenderGbookCanonicalEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "默认站",
		Canonical: "https://example.test/gbook?rid=1&page=2",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: "游客", Content: "安全 &lt;b&gt; 文本", Status: 1, CreatedAt: "2026-01-01 00:00:01"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/gbook?rid=1&amp;page=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	// Content is already single-escaped: emitted raw, verbatim, not re-escaped.
	if !strings.Contains(got, "安全 &lt;b&gt; 文本") {
		t.Errorf("raw single-escaped content not emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "安全 &amp;lt;b&amp;gt; 文本") {
		t.Errorf("content was double-escaped:\n%s", got)
	}
}

// TestRenderGbookTemplateName locks the lookup name: ParseFS names the template
// by its base name ("index.html"), the name the shared renderer must dispatch
// to once the embed glob includes templates/default/gbook/*.
func TestRenderGbookTemplateName(t *testing.T) {
	if indexTmpl.Name() != "index.html" {
		t.Errorf("template base name = %q, want %q", indexTmpl.Name(), "index.html")
	}
	if indexTmpl.Lookup("index.html") == nil {
		t.Errorf("Lookup(%q) is nil", "index.html")
	}
}

// TestItemReusesListItemShape locks the read-model reuse requirement: Item
// mirrors server/service/social/gbook.ListItem field names and types (id/rid/
// user_id/user_name/content/status/reply/replied_at/created_at).
func TestItemReusesListItemShape(t *testing.T) {
	it := Item{
		ID:        7,
		RID:       3,
		UserID:    42,
		UserName:  "昵称",
		Content:   "正文",
		Status:    1,
		Reply:     "回复",
		RepliedAt: "2026-01-02 10:00:00",
		CreatedAt: "2026-01-01 00:00:01",
	}

	b, err := json.Marshal(it)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":7,"rid":3,"user_id":42,"user_name":"昵称","content":"正文","status":1,"reply":"回复","replied_at":"2026-01-02 10:00:00","created_at":"2026-01-01 00:00:01"}`
	if string(b) != want {
		t.Errorf("Item JSON keys diverge from gbook.ListItem:\n got: %s\nwant: %s", b, want)
	}

	// IsMember / HasReply reflect the v11 gbook_item decisions.
	if !it.IsMember() {
		t.Errorf("IsMember() = false for user_id 42, want true")
	}
	if !it.HasReply() {
		t.Errorf("HasReply() = false for a non-empty reply, want true")
	}
	if (Item{UserID: 0}).IsMember() {
		t.Errorf("IsMember() = true for a guest, want false")
	}
	if (Item{}).HasReply() {
		t.Errorf("HasReply() = true for an empty reply, want false")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the guestbook page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "默认站",
		Title:       "我要留言 - 默认站",
		Keywords:    "留言板",
		Description: "描述",
		Canonical:   "https://example.test/gbook",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates:  []Alternate{{Lang: "en", Href: "https://example.test/en/gbook"}},
		GbookTitle:  "我要留言",
		Config:      Config{Status: true, Audit: true, Login: false, Verify: true, Timespan: 60, ContentMaxLen: 500},
		RID:         1001,
		ChannelBase: "/gbook",
		Items: []Item{
			{ID: 1, RID: 1001, UserID: 0, UserName: "游客", Content: "正文", Status: 1, Reply: "回复", RepliedAt: "2026-01-02 10:00:00", CreatedAt: "2026-01-01 00:00:01"},
		},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 45, TotalPages: 3},
		Error:      "加载失败",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageHelpers locks the pager/title helpers against off-by-one errors.
func TestPageHelpers(t *testing.T) {
	p := Page{
		ChannelBase: "/gbook",
		RID:         5,
		Pagination:  Pagination{Page: 3, PerPage: 20, Total: 100, TotalPages: 5},
	}

	if p.CurrentPage() != 3 || p.TotalPages() != 5 {
		t.Errorf("CurrentPage/TotalPages = %d/%d, want 3/5", p.CurrentPage(), p.TotalPages())
	}
	if !p.HasPager() {
		t.Errorf("HasPager() = false, want true")
	}
	if p.FirstURL() != "/gbook?rid=5&page=1" {
		t.Errorf("FirstURL = %q", p.FirstURL())
	}
	if p.LastURL() != "/gbook?rid=5&page=5" {
		t.Errorf("LastURL = %q", p.LastURL())
	}
	if p.PrevURL() != "/gbook?rid=5&page=2" || p.NextURL() != "/gbook?rid=5&page=4" {
		t.Errorf("PrevURL/NextURL = %q/%q", p.PrevURL(), p.NextURL())
	}
	nums := p.PageNumbers()
	if !reflect.DeepEqual(nums, []int{1, 2, 3, 4, 5}) {
		t.Errorf("PageNumbers = %v, want [1 2 3 4 5]", nums)
	}
	if p.ShowLeadingEllipsis() || p.ShowTrailingEllipsis() {
		t.Errorf("ellipsis must be false for a full window")
	}
}
