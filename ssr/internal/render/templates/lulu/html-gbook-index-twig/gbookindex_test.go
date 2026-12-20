package gbookindex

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

// TestRenderGbookNoJSFirstScreen locks the lulu theme public guestbook
// document shell: a standalone HTML document whose title/keywords/description/
// canonical/robots/hreflang alternates are all served server-side, escaped,
// with no <script>.
func TestRenderGbookNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName:    "噜噜站",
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
	if !strings.Contains(got, `<div class="k-page k-gbook">`) {
		t.Errorf("lulu k-page k-gbook shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="theme-color" content="#efe6ed">`) {
		t.Errorf("lulu theme-color meta missing:\n%s", got)
	}
	if strings.Contains(got, "<留言>") {
		t.Errorf("raw title markup was not escaped:\n%s", got)
	}
}

// TestRenderGbookTitleFallback asserts the v11 title formula `_title - _doc_site`
// when no resolved Title is supplied, and the DefaultGbookTitle ("留言本")
// fallback when GbookTitle is empty.
func TestRenderGbookTitleFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜站"})
	if !strings.Contains(got, "<title>留言本 - 噜噜站</title>") {
		t.Errorf("computed title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">留言本</span>`) {
		t.Errorf("board title missing from back bar:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-formcard__title">留言本</h1>`) {
		t.Errorf("board title missing from compose head:\n%s", got)
	}

	got = render(t, Page{SiteName: "噜噜站", GbookTitle: "给我留言"})
	if !strings.Contains(got, "<title>给我留言 - 噜噜站</title>") {
		t.Errorf("custom gbook title missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">给我留言</span>`) {
		t.Errorf("custom gbook title missing from back bar:\n%s", got)
	}
}

// TestRenderGbookItemEscaping is the core escaping contract: content and admin
// reply are the read model's already-restored single-escaped text and must be
// rendered raw (no double-escaping); a member's plain-text display name is
// auto-escaped; a guest's stored already-escaped name is rendered raw.
func TestRenderGbookItemEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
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
	if !strings.Contains(got, `<strong>游客&lt;b&gt;</strong>`) {
		t.Errorf("raw guest name missing from the name position:\n%s", got)
	}
	if strings.Contains(got, `<strong>游客&amp;lt;b&amp;gt;</strong>`) {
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
	if !strings.Contains(got, "管理员回复") {
		t.Errorf("admin reply author label missing:\n%s", got)
	}

	// Item anchor (v11 `id="gbook-{{ item.id }}"`) and times.
	if !strings.Contains(got, `id="gbook-1"`) || !strings.Contains(got, `id="gbook-2"`) {
		t.Errorf("item #gbook-<id> anchors missing:\n%s", got)
	}
	if !strings.Contains(got, `<time datetime="2026-01-01 00:00:01">2026-01-01 00:00:01</time>`) {
		t.Errorf("item created_at time missing:\n%s", got)
	}
	// No raw <b>/<i> tag may survive (the lulu template has no legitimate
	// <b>/<i> element; the admin reply's <em> is already covered by the
	// double-escape assertion above and the form's <em class="gbook_remaining">
	// counter is a legitimate element, not user content).
	if strings.Contains(got, "<b>") || strings.Contains(got, "<i>") {
		t.Errorf("raw HTML tag survived rendering:\n%s", got)
	}
}

// TestRenderGbookNoReply asserts the admin reply block is omitted when the row
// has no reply, matching v11 `if item.reply`.
func TestRenderGbookNoReply(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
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

// TestRenderGbookErrorState asserts the error state (错误态) takes precedence
// over the compose form, the message meta and the message list: when Page.Error
// is set the page renders a controlled role=alert block and never renders the
// form, item rows or the empty placeholder, still without JavaScript.
func TestRenderGbookErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
		Error:    "留言列表加载失败，请稍后重试",
		Items:    []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "正文", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
		Total:    45,
	})

	if !strings.Contains(got, `<div class="k-errbox" role="alert">`) {
		t.Errorf("error-state block missing:\n%s", got)
	}
	if !strings.Contains(got, "留言列表加载失败，请稍后重试") {
		t.Errorf("error message missing:\n%s", got)
	}
	if strings.Contains(got, `class="k-form gbook_form"`) {
		t.Errorf("error page must not render the compose form:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__item") {
		t.Errorf("error page must not render item rows:\n%s", got)
	}
	if strings.Contains(got, "还没有人留言") {
		t.Errorf("error page must not render the empty placeholder:\n%s", got)
	}
	if strings.Contains(got, `name="gbook_content"`) {
		t.Errorf("error page must not render the textarea:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("error first screen must not depend on JavaScript:\n%s", got)
	}
	// The document shell (title, back bar heading) must stay readable in the
	// error state.
	if !strings.Contains(got, "<title>留言本 - 噜噜站</title>") {
		t.Errorf("error page must keep the document title:\n%s", got)
	}
	if !strings.Contains(got, `<span class="k-page__bar-title">留言本</span>`) {
		t.Errorf("error page must keep the back bar heading:\n%s", got)
	}
}

// TestRenderEscapesErrorState is the error-state counter-example: a hostile
// error message must be escaped, never injected as markup.
func TestRenderEscapesErrorState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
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
// appears when there are no items, no item rows render, and rendering does not
// fail (empty list must not error).
func TestRenderGbookEmptyState(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
		Total:    0,
		Items:    []Item{},
	})

	if !strings.Contains(got, `<div class="k-rail-empty">还没有人留言</div>`) {
		t.Errorf("empty placeholder missing:\n%s", got)
	}
	if strings.Contains(got, "k-gbook__item") {
		t.Errorf("no items must render no item rows:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<em>共 0</em>`) {
		t.Errorf("zero total count missing from meta:\n%s", got)
	}
	// The compose form must still render when the board is empty.
	if !strings.Contains(got, `class="k-form gbook_form"`) {
		t.Errorf("compose form must still render (v11 keeps the form):\n%s", got)
	}
}

// TestRenderGbookMetaCount asserts the "共 N" meta renders the total
// server-side, falling back to the item count when Total is unset (v11
// `pagination.total|default(items|length)`).
func TestRenderGbookMetaCount(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
		Total:    45,
		Items:    []Item{{ID: 1, UserID: 0, UserName: "游客", Content: "c", Status: 1, CreatedAt: "2026-01-01 00:00:01"}},
	})
	if !strings.Contains(got, `<em>共 45</em>`) {
		t.Errorf("total count missing:\n%s", got)
	}

	// Total unset but items present -> fall back to len(items), matching Twig
	// `pagination.total|default(items|length)` (0 is empty in Twig).
	got = render(t, Page{
		SiteName: "噜噜站",
		Items: []Item{
			{ID: 1, UserID: 0, UserName: "游客", Content: "a", Status: 1, CreatedAt: "2026-01-01 00:00:01"},
			{ID: 2, UserID: 0, UserName: "游客", Content: "b", Status: 1, CreatedAt: "2026-01-01 00:00:02"},
		},
	})
	if !strings.Contains(got, `<em>共 2</em>`) {
		t.Errorf("total must fall back to item count:\n%s", got)
	}
}

// TestRenderGbookForm asserts the compose form is server-rendered: the
// content-max-len counter (config value or 200 fallback), the rid/need-login/
// verify data attributes and the captcha block only when gbook.verify is on.
func TestRenderGbookForm(t *testing.T) {
	got := render(t, Page{
		SiteName: "噜噜站",
		Config:   Config{Verify: true, Login: true, ContentMaxLen: 500},
		RID:      9,
	})

	if !strings.Contains(got, `class="k-form gbook_form" data-k-gbook-form`) {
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
	if !strings.Contains(got, `<em class="gbook_remaining">500</em>`) {
		t.Errorf("content-max-len counter missing:\n%s", got)
	}
	if !strings.Contains(got, `maxlength="500"`) {
		t.Errorf("textarea maxlength missing:\n%s", got)
	}
	// Captcha block present because Verify is on.
	if !strings.Contains(got, `<input type="text" name="verify" class="k-ov__input"`) {
		t.Errorf("captcha input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="captcha_id" value="">`) {
		t.Errorf("captcha_id hidden input missing when verify is on:\n%s", got)
	}
	if !strings.Contains(got, `data-k-gbook-submit`) {
		t.Errorf("submit button data attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `>提交留言</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
}

// TestRenderGbookFormNoCaptcha asserts the captcha block is absent when
// gbook.verify is off, and the counter falls back to 200 when content_max_len
// is 0.
func TestRenderGbookFormNoCaptcha(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜站"})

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
	if !strings.Contains(got, `data-need-login="0"`) {
		t.Errorf("data-need-login must be 0 when off:\n%s", got)
	}
}

// TestRenderGbookCanonicalEscaping asserts the canonical URL is context-escaped
// (ampersand -> &amp;) and content is emitted verbatim because the read model
// hands over already-restored (single-escaped) text — html/template must not
// re-escape it (the double-escaping the task forbids).
func TestRenderGbookCanonicalEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:  "噜噜站",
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
// to once the embed glob includes templates/lulu/html-gbook-index-twig/*.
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

	// IsMember / HasReply reflect the v11 template decisions.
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
		SiteName:    "噜噜站",
		Title:       "留言本 - 噜噜站",
		Keywords:    "留言板",
		Description: "描述",
		Canonical:   "https://example.test/gbook",
		Robots:      "index,follow",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Alternates:  []Alternate{{Lang: "en", Href: "https://example.test/en/gbook"}},
		GbookTitle:  "留言本",
		Config:      Config{Login: false, Verify: true, ContentMaxLen: 500},
		RID:         1001,
		Items: []Item{
			{ID: 1, RID: 1001, UserID: 0, UserName: "游客", Content: "正文", Status: 1, Reply: "回复", RepliedAt: "2026-01-02 10:00:00", CreatedAt: "2026-01-01 00:00:01"},
		},
		Total: 45,
		Error: "加载失败",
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

// TestPageHelpers locks the title/lang/counter/total helpers against
// off-by-one and fallback errors.
func TestPageHelpers(t *testing.T) {
	p := Page{
		SiteName:   "噜噜站",
		GbookTitle: "给我留言",
		Config:     Config{ContentMaxLen: 0},
		Total:      0,
		Items:      []Item{{ID: 1}},
	}

	if p.DocTitle() != "给我留言 - 噜噜站" {
		t.Errorf("DocTitle = %q", p.DocTitle())
	}
	if p.LangOr() != "zh-Hans" {
		t.Errorf("LangOr = %q", p.LangOr())
	}
	if p.GbookTitleOr() != "给我留言" {
		t.Errorf("GbookTitleOr = %q", p.GbookTitleOr())
	}
	if p.MaxLen() != 200 {
		t.Errorf("MaxLen = %d, want 200", p.MaxLen())
	}
	if p.TotalOr() != 1 {
		t.Errorf("TotalOr = %d, want 1 (fall back to len(items))", p.TotalOr())
	}
	if p.HasError() {
		t.Errorf("HasError = true for an empty Error")
	}
	if p.BackHref() != "/" {
		t.Errorf("BackHref = %q", p.BackHref())
	}

	// Explicit values win over the defaults.
	p2 := Page{
		SiteName:    "噜噜站",
		Title:       "显式标题",
		Lang:        "en",
		DefaultLang: "zh-Hans",
		GbookTitle:  "",
		Config:      Config{ContentMaxLen: 500},
		Total:       45,
		Items:       []Item{{ID: 1}},
		Error:       "x",
	}
	if p2.DocTitle() != "显式标题" {
		t.Errorf("explicit DocTitle = %q", p2.DocTitle())
	}
	if p2.LangOr() != "en" {
		t.Errorf("explicit LangOr = %q", p2.LangOr())
	}
	if p2.GbookTitleOr() != "留言本" {
		t.Errorf("default GbookTitleOr = %q", p2.GbookTitleOr())
	}
	if p2.MaxLen() != 500 {
		t.Errorf("explicit MaxLen = %d, want 500", p2.MaxLen())
	}
	if p2.TotalOr() != 45 {
		t.Errorf("explicit TotalOr = %d, want 45", p2.TotalOr())
	}
	if !p2.HasError() {
		t.Errorf("HasError = false for a non-empty Error")
	}
}
