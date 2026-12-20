package gbook_index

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

// TestRenderNoJSFirstScreen locks the kanju public guestbook document shell: a
// standalone HTML document whose title/keywords/description/canonical/robots/
// hreflang alternates are all served server-side, escaped, with no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "看剧站",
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
	if !strings.Contains(got, "<title>"+escapedTitle+" - 看剧站</title>") {
		t.Errorf("escaped title with site suffix missing from <title>:\n%s", got)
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
	if !strings.Contains(got, `class="k-page k-gbook"`) {
		t.Errorf("kanju gbook page shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">`+escapedTitle+`</span>`) {
		t.Errorf("escaped title missing from header bar:\n%s", got)
	}
	if strings.Contains(got, "<留言>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderTitleFallback asserts the v11 title formula
// `{{ _title }} - {{ site.name }}` with the gbook_title default ("留言本")
// when no theme title override is supplied, and the override when Title is set.
func TestRenderTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})
	if !strings.Contains(got, "<title>留言本 - 看剧站</title>") {
		t.Errorf("computed title missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-formcard__title">留言本</h1>`) {
		t.Errorf("compose-card title missing:\n%s", got)
	}

	got = render(t, Page{SiteName: "看剧站", Title: "给我留言"})
	if !strings.Contains(got, "<title>给我留言 - 看剧站</title>") {
		t.Errorf("custom gbook title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">给我留言</span>`) {
		t.Errorf("custom title missing from header bar:\n%s", got)
	}
}

// TestRenderItemEscaping is the core escaping contract: content and admin
// reply are the read model's already-restored single-escaped text and must be
// rendered raw (no double-escaping); a member's plain-text display name is
// auto-escaped; a guest's stored already-escaped name is rendered raw.
func TestRenderItemEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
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
	if !strings.Contains(got, "<strong>游客&lt;b&gt;</strong>") {
		t.Errorf("raw guest name missing from the name position:\n%s", got)
	}
	if strings.Contains(got, "<strong>游客&amp;lt;b&amp;gt;</strong>") {
		t.Errorf("guest name was double-escaped:\n%s", got)
	}

	// Content is already restored (single-escaped) -> raw, no double-escape.
	if !strings.Contains(got, "我的留言 &lt;b&gt; &amp; 内容") {
		t.Errorf("raw single-escaped content missing:\n%s", got)
	}
	if strings.Contains(got, "我的留言 &amp;lt;b&amp;gt;") {
		t.Errorf("content was double-escaped:\n%s", got)
	}

	// Admin reply is already restored -> raw, no double-escape, with the
	// kanju gbook_admin label ("管理员回复").
	if !strings.Contains(got, "回复 &lt;em&gt;已读&lt;/em&gt;") {
		t.Errorf("raw single-escaped admin reply missing:\n%s", got)
	}
	if !strings.Contains(got, "<strong>管理员回复</strong>") {
		t.Errorf("admin reply author label missing:\n%s", got)
	}

	// Item anchor (v11 reply-notification deep link target) and created time.
	if !strings.Contains(got, `id="gbook-1"`) || !strings.Contains(got, `id="gbook-2"`) {
		t.Errorf("item #gbook-<id> anchors missing:\n%s", got)
	}
	if !strings.Contains(got, `datetime="2026-01-01 00:00:01"`) {
		t.Errorf("item created_at time missing:\n%s", got)
	}
	// The member name's raw <b> markup, the guest name's raw snapshot and the
	// content/reply raw tags must all survive only as escaped text. The kanju
	// template itself never emits <b>/<i> tags, so either tag surviving means
	// user input leaked as markup.
	if strings.Contains(got, "<b>") || strings.Contains(got, "<i>") {
		t.Errorf("raw HTML tag survived rendering:\n%s", got)
	}
}

// TestRenderNoReply asserts the admin reply block is omitted when the row has
// no reply, matching v11 index.twig's `if item.reply`.
func TestRenderNoReply(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: "游客", Content: "无回复", Status: 1, CreatedAt: "2026-01-01 00:00:01"},
		},
	})

	if strings.Contains(got, "k-gbook__reply") {
		t.Errorf("admin reply block must be absent without a reply:\n%s", got)
	}
	if strings.Contains(got, "管理员回复") {
		t.Errorf("admin label must be absent without a reply:\n%s", got)
	}
}

// TestRenderEmptyState asserts the server-rendered empty placeholder appears
// when there are no items, no item rows render, and the meta line still shows
// the total (0).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 0, TotalPages: 0},
		Items:      []Item{},
	})

	if !strings.Contains(got, `<div class="k-rail-empty">还没有人留言</div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if !strings.Contains(got, `<em>共 0</em>`) {
		t.Errorf("zero total count missing from meta line:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderMetaTotal asserts the "共 N" meta line renders the pagination
// total server-side, and falls back to the item count when the total is 0.
func TestRenderMetaTotal(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Pagination: Pagination{Page: 2, PerPage: 20, Total: 45, TotalPages: 3},
		Items:      []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})
	if !strings.Contains(got, `<h2>最近留言</h2>`) {
		t.Errorf("list title missing:\n%s", got)
	}
	if !strings.Contains(got, `<em>共 45</em>`) {
		t.Errorf("total count missing:\n%s", got)
	}

	got = render(t, Page{
		SiteName: "看剧站",
		Items:    []Item{{ID: 1}, {ID: 2}},
	})
	if !strings.Contains(got, `<em>共 2</em>`) {
		t.Errorf("item-count fallback missing:\n%s", got)
	}
}

// TestRenderNoPager locks the faithful kanju divergence: kanju's
// gbook/index.twig has no server-side pager (unlike the default theme's
// gbook_paging widget), so no pager markup or page links may render.
func TestRenderNoPager(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Pagination: Pagination{Page: 3, PerPage: 20, Total: 200, TotalPages: 10},
		Items:      []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})

	for _, banned := range []string{"mac-paging", "k-pager", "上一页", "下一页", "尾页", "首页"} {
		if strings.Contains(got, banned) {
			t.Errorf("kanju gbook must not render a pager; found %q:\n%s", banned, got)
		}
	}
}

// TestRenderForm asserts the compose form is server-rendered: the
// content-max-len counter (config value or 200 fallback), the rid data
// attribute, the login/verify data flags and the captcha block only when
// gbook.verify is on.
func TestRenderForm(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
		Config:   Config{Verify: true, Login: true, ContentMaxLen: 500},
		RID:      9,
	})

	if !strings.Contains(got, `class="k-form gbook_form"`) {
		t.Errorf("gbook form missing:\n%s", got)
	}
	if !strings.Contains(got, `hx-boost="false"`) {
		t.Errorf("form hx-boost=false missing:\n%s", got)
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
	if !strings.Contains(got, `maxlength="500"`) {
		t.Errorf("textarea maxlength missing:\n%s", got)
	}
	if !strings.Contains(got, `<em class="gbook_remaining">500</em>`) {
		t.Errorf("content-max-len counter missing:\n%s", got)
	}
	// Captcha block present because Verify is on.
	if !strings.Contains(got, `<input type="text" name="verify" class="k-ov__input"`) {
		t.Errorf("captcha input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="captcha_id" value="">`) {
		t.Errorf("captcha_id hidden input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `data-gbook-captcha`) {
		t.Errorf("captcha image missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `data-k-gbook-submit`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `class="k-form__err" data-k-gbook-err`) {
		t.Errorf("inert error slot missing:\n%s", got)
	}
}

// TestRenderFormNoCaptcha asserts the captcha block is absent when gbook.verify
// is off, and the counter falls back to 200 when content_max_len is 0.
func TestRenderFormNoCaptcha(t *testing.T) {
	got := render(t, Page{SiteName: "看剧站"})

	if strings.Contains(got, `name="verify"`) {
		t.Errorf("captcha block must be absent when verify is off:\n%s", got)
	}
	if strings.Contains(got, `name="captcha_id"`) {
		t.Errorf("captcha_id must be absent when verify is off:\n%s", got)
	}
	if strings.Contains(got, `data-gbook-captcha`) {
		t.Errorf("captcha image must be absent when verify is off:\n%s", got)
	}
	if !strings.Contains(got, `data-max-len="200"`) {
		t.Errorf("counter must fall back to 200:\n%s", got)
	}
	if !strings.Contains(got, `data-verify="0"`) {
		t.Errorf("data-verify must be 0 when off:\n%s", got)
	}
	if !strings.Contains(got, `data-need-login="0"`) {
		t.Errorf("data-need-login must be 0 when off:\n%s", got)
	}
}

// TestRenderErrorState asserts the error state (错误态) takes precedence over
// the compose form, the meta line and the message list: when Page.Error is set
// the page renders a controlled role=alert block and never renders the form,
// item rows, the empty placeholder or the meta line, still without JavaScript.
func TestRenderErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName:   "看剧站",
		Error:      "留言列表加载失败，请稍后重试",
		Items:      []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "正文", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 45, TotalPages: 3},
	})

	if !strings.Contains(got, `<div class="k-errbox" role="alert">`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-errbox__title">加载失败</h1>`) {
		t.Errorf("error-state title missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-errbox__desc">留言列表加载失败，请稍后重试</p>`) {
		t.Errorf("error-state message missing:\n%s", got)
	}
	if strings.Contains(got, `class="k-form gbook_form"`) {
		t.Errorf("error page must not render the compose form:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__item") {
		t.Errorf("error page must not render item rows:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__meta") {
		t.Errorf("error page must not render the meta line:\n%s", got)
	}
	if strings.Contains(got, `name="gbook_content"`) {
		t.Errorf("error page must not render the textarea:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	// The document shell (title, back bar) must stay readable in the error state.
	if !strings.Contains(got, "<title>留言本 - 看剧站</title>") {
		t.Errorf("error page must keep the document title:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">留言本</span>`) {
		t.Errorf("error page must keep the board heading:\n%s", got)
	}
}

// TestRenderEscapesErrorState is the error-state counter-example: a hostile
// error message must be escaped, never injected as markup.
func TestRenderEscapesErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "看剧站",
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

// TestRenderCanonicalEscaping asserts the canonical URL is context-escaped
// (ampersand -> &amp;) and content is emitted verbatim because the read model
// hands over already-restored (single-escaped) text — html/template must not
// re-escape it (the double-escaping the task forbids).
func TestRenderCanonicalEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "看剧站",
		Canonical: "https://example.test/gbook?rid=1&page=2",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: "游客", Content: "安全 &lt;b&gt; 文本", Status: 1, CreatedAt: "2026-01-01 00:00:01"},
		},
	})

	if !strings.Contains(got, `href="https://example.test/gbook?rid=1&amp;page=2"`) {
		t.Errorf("ampersand in canonical href not escaped:\n%s", got)
	}
	if !strings.Contains(got, "安全 &lt;b&gt; 文本") {
		t.Errorf("raw single-escaped content not emitted verbatim:\n%s", got)
	}
	if strings.Contains(got, "安全 &amp;lt;b&amp;gt; 文本") {
		t.Errorf("content was double-escaped:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("index.html"), the name the shared renderer must dispatch to
// once the embed glob includes templates/kanju/html-gbook-index-twig/*.
func TestRenderTemplateName(t *testing.T) {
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
		SiteName:    "看剧站",
		Title:       "留言本",
		Hint:        "欢迎反馈建议与问题，我们会尽快回复。",
		Keywords:    "留言板",
		Description: "描述",
		Canonical:   "https://example.test/gbook",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates:  []Alternate{{Lang: "en", Href: "https://example.test/en/gbook"}},
		Config:      Config{Status: true, Audit: true, Login: false, Verify: true, Timespan: 60, ContentMaxLen: 500},
		RID:         1001,
		Items: []Item{
			{ID: 1, RID: 1001, UserID: 0, UserName: "游客", Content: "正文", Status: 1, Reply: "回复", RepliedAt: "2026-01-02 10:00:00", CreatedAt: "2026-01-01 00:00:01"},
		},
		Pagination: Pagination{Page: 1, PerPage: 20, Total: 45, TotalPages: 3},
		EmptyText:  "还没有人留言",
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

// TestPageHelpers locks the title/total/maxlen/lang helpers against
// off-by-one and fallback errors.
func TestPageHelpers(t *testing.T) {
	p := Page{
		SiteName:    "看剧站",
		Config:      Config{ContentMaxLen: 0},
		Pagination:  Pagination{Total: 0},
		DefaultLang: "zh-Hant",
	}

	if p.TitleOr() != "留言本" {
		t.Errorf("TitleOr = %q, want 留言本", p.TitleOr())
	}
	if p.HintOr() != "欢迎反馈建议与问题，我们会尽快回复。" {
		t.Errorf("HintOr = %q", p.HintOr())
	}
	if p.EmptyOr() != "还没有人留言" {
		t.Errorf("EmptyOr = %q", p.EmptyOr())
	}
	if p.DocumentTitle() != "留言本 - 看剧站" {
		t.Errorf("DocumentTitle = %q", p.DocumentTitle())
	}
	if p.MaxLen() != 200 {
		t.Errorf("MaxLen = %d, want 200", p.MaxLen())
	}
	if p.Total() != 0 {
		t.Errorf("Total = %d, want 0", p.Total())
	}
	if p.LangOr() != "zh-Hant" {
		t.Errorf("LangOr = %q, want zh-Hant", p.LangOr())
	}
	if p.HasError() {
		t.Errorf("HasError = true, want false")
	}
	if p.ErrorTitleOr() != "加载失败" {
		t.Errorf("ErrorTitleOr = %q", p.ErrorTitleOr())
	}
}
