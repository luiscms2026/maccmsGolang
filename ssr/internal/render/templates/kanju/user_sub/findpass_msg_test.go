package usersub

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func renderMsg(t *testing.T, p FindpassMsgPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderFindpassMsg(&sb, p); err != nil {
		t.Fatalf("RenderFindpassMsg: %v", err)
	}
	return sb.String()
}

// TestRenderFindpassMsgNoJSFirstScreen asserts /user/findpass-msg is a
// standalone document whose <title> and description meta are server-rendered,
// whose first screen has no <script> dependency, and which carries no
// canonical link (G08).
func TestRenderFindpassMsgNoJSFirstScreen(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{
		Envelope:  Envelope{SiteName: "看剧站", Description: "合成站点描述"},
		PageTitle: "找回密码",
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	// G08: member pages must never carry a canonical link.
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}

	if !strings.Contains(got, "<title>找回密码 - 看剧站</title>") {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="合成站点描述">`) {
		t.Errorf("description meta missing:\n%s", got)
	}
}

// TestRenderFindpassMsgStatus asserts the status panel structure: role="status"
// (not role="dialog"), the h1 heading, the default ok message, the
// back-to-login link and the findpass-msg auth-gate hook — and that there is
// no form and no close link (v11 findpass_msg.twig has neither).
func TestRenderFindpassMsgStatus(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.Contains(got, `<div class="k-auth-panel" role="status">`) {
		t.Errorf("status panel role missing:\n%s", got)
	}
	if strings.Contains(got, `role="dialog"`) {
		t.Errorf("status page must not use role=dialog:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-auth-panel__title">找回密码</h1>`) {
		t.Errorf("panel heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-panel__desc">若账号存在，重置指引已发送或已生效。</p>`) {
		t.Errorf("default ok message missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/user/login">返回登录</a>`) {
		t.Errorf("back-to-login link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-auth-gate="findpass-msg"`) {
		t.Errorf("findpass-msg auth-gate hook missing:\n%s", got)
	}
	if strings.Contains(got, "<form") {
		t.Errorf("status page must not render a form:\n%s", got)
	}
	if strings.Contains(got, "k-auth-panel__x") {
		t.Errorf("status page must not render a close link:\n%s", got)
	}
}

// TestRenderFindpassMsgCustomMsg asserts the failure/custom branch: a non-empty
// Msg replaces the default ok message in the desc slot.
func TestRenderFindpassMsgCustomMsg(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{Envelope: Envelope{SiteName: "看剧站"}, Msg: "验证码已发送到你的邮箱"})

	if !strings.Contains(got, `<p class="k-auth-panel__desc">验证码已发送到你的邮箱</p>`) {
		t.Errorf("custom message missing:\n%s", got)
	}
	if strings.Contains(got, "若账号存在") {
		t.Errorf("custom message must replace the default ok message:\n%s", got)
	}
}

// TestRenderFindpassMsgAcNotRendered asserts the v11 fidelity that the `ac`
// channel (phone/email) is carried in the model but never emitted to the
// first-screen HTML (the v11 twig does not use it).
func TestRenderFindpassMsgAcNotRendered(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{Envelope: Envelope{SiteName: "看剧站"}, Ac: "phone"})

	if strings.Contains(got, "phone") || strings.Contains(got, "email") {
		t.Errorf("ac channel leaked into the first screen:\n%s", got)
	}
}

// TestRenderFindpassMsgXSSEscaping asserts every model field that reaches the
// browser is contextually escaped — title, site name, description, heading and
// the message never emit raw markup (negative: XSS).
func TestRenderFindpassMsgXSSEscaping(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{
		Envelope: Envelope{
			SiteName:    `看剧 <站> "X" & Co`,
			Title:       `找回 <密码> "A" & B`,
			Description: `描述 <meta> "D" & E`,
		},
		PageTitle: `重置 <密> "P"`,
		Msg:       `已发送 <b>指引</b> & "M"`,
	})

	if strings.Contains(got, "<b>指引</b>") {
		t.Errorf("message markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "已发送 &lt;b&gt;指引&lt;/b&gt; &amp; &#34;M&#34;") {
		t.Errorf("escaped message missing:\n%s", got)
	}
	if strings.Contains(got, `找回 <密码>`) {
		t.Errorf("raw title markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, `<title>找回 &lt;密码&gt; &#34;A&#34; &amp; B</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="description" content="描述 &lt;meta&gt; &#34;D&#34; &amp; E">`) {
		t.Errorf("escaped description meta missing:\n%s", got)
	}
	if strings.Contains(got, "重置 <密>") {
		t.Errorf("raw heading markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "重置 &lt;密&gt; &#34;P&#34;") {
		t.Errorf("escaped heading missing:\n%s", got)
	}
}

// TestRenderFindpassMsgEmptyState asserts a zero-value page (missing site
// name, title, description, heading, message) renders the fallbacks — title
// "找回密码" without a site suffix, no description meta, the default ok
// message, the login link — still without JS (negative: missing data).
func TestRenderFindpassMsgEmptyState(t *testing.T) {
	got := renderMsg(t, FindpassMsgPage{})

	if !strings.Contains(got, "<title>找回密码</title>") {
		t.Errorf("default title without site suffix missing:\n%s", got)
	}
	if strings.Contains(got, `name="description"`) {
		t.Errorf("empty description must omit the meta tag:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("empty page must not render a canonical link:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-auth-panel__title">找回密码</h1>`) {
		t.Errorf("default heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-panel__desc">若账号存在，重置指引已发送或已生效。</p>`) {
		t.Errorf("default ok message must render even with no data:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/user/login">返回登录</a>`) {
		t.Errorf("login link must render even with no data:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestFindpassMsgDocTitle locks the v11 title-block fallback: explicit Title
// wins, otherwise "{PageTitle} - {SiteName}", and a missing SiteName yields the
// bare heading.
func TestFindpassMsgDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    FindpassMsgPage
		want string
	}{
		{"explicit", FindpassMsgPage{Envelope: Envelope{Title: "显式标题", SiteName: "看剧站"}}, "显式标题"},
		{"fallback", FindpassMsgPage{Envelope: Envelope{SiteName: "看剧站"}}, "找回密码 - 看剧站"},
		{"custom-heading", FindpassMsgPage{Envelope: Envelope{SiteName: "看剧站"}, PageTitle: "重置密码"}, "重置密码 - 看剧站"},
		{"no-site", FindpassMsgPage{}, "找回密码"},
	}
	for _, c := range cases {
		if got := c.p.DocTitle(); got != c.want {
			t.Errorf("%s: DocTitle() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestFindpassMsgHeading locks the panel-heading fallback (v11
// T.t('findpass_title')).
func TestFindpassMsgHeading(t *testing.T) {
	if got := (FindpassMsgPage{}).Heading(); got != "找回密码" {
		t.Errorf("Heading() default = %q, want 找回密码", got)
	}
	if got := (FindpassMsgPage{PageTitle: "重置密码"}).Heading(); got != "重置密码" {
		t.Errorf("Heading() custom = %q, want 重置密码", got)
	}
}

// TestFindpassMsgMessage locks the status-message fallback (v11
// `msg|default(findpass_msg_ok)`).
func TestFindpassMsgMessage(t *testing.T) {
	if got := (FindpassMsgPage{}).Message(); got != "若账号存在，重置指引已发送或已生效。" {
		t.Errorf("Message() default = %q", got)
	}
	if got := (FindpassMsgPage{Msg: "验证码错误"}).Message(); got != "验证码错误" {
		t.Errorf("Message() custom = %q", got)
	}
}

// TestFindpassMsgJSONContract locks the wire shape the internal page API must
// produce for /user/findpass-msg: exact field names/order and omitempty.
func TestFindpassMsgJSONContract(t *testing.T) {
	p := FindpassMsgPage{
		Envelope:  Envelope{SiteName: "看剧站", Title: "找回密码", Description: "站点描述", Lang: "zh-Hans"},
		PageTitle: "找回密码",
		Msg:       "验证码错误",
		Ac:        "phone",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","title":"找回密码","description":"站点描述","lang":"zh-Hans","page_title":"找回密码","msg":"验证码错误","ac":"phone"}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back FindpassMsgPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestFindpassMsgJSONDefaultOmitted locks the zero-value wire shape: an empty
// findpass-msg page omits every optional field and still renders the status
// shell.
func TestFindpassMsgJSONDefaultOmitted(t *testing.T) {
	p := FindpassMsgPage{}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{}` {
		t.Errorf("zero-value page must marshal to {}: got %s", b)
	}

	got := renderMsg(t, p)
	if !strings.Contains(got, `<div class="k-auth-panel" role="status">`) {
		t.Errorf("default page must still render the status shell:\n%s", got)
	}
}

// TestFindpassMsgTemplateName locks the lookup name: ParseFS names the template
// by its base name ("findpass_msg.html"). A rename here breaks the package
// Render lookup.
func TestFindpassMsgTemplateName(t *testing.T) {
	if findpassMsgTemplates.Lookup("findpass_msg.html") == nil {
		t.Errorf("Lookup(%q) is nil", "findpass_msg.html")
	}
}
