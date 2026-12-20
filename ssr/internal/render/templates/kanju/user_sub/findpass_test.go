package usersub

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p FindpassPage) string {
	t.Helper()
	var sb strings.Builder
	if err := RenderFindpass(&sb, p); err != nil {
		t.Fatalf("RenderFindpass: %v", err)
	}
	return sb.String()
}

// TestRenderNoJSFirstScreen asserts /user/findpass is a standalone document
// whose <title> and description meta are server-rendered, whose first screen
// has no <script> dependency, and which carries no canonical link (G08).
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, FindpassPage{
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

// TestRenderForm asserts the find-password form renders server-side as a plain
// POST form (works without JS) with the five fields, required/minlength/auto-
// complete attributes, the hidden error slot, the submit button and the
// switch-to-login button hook.
func TestRenderForm(t *testing.T) {
	got := render(t, FindpassPage{Envelope: Envelope{SiteName: "看剧站"}})

	if !strings.Contains(got, `<form class="k-login" method="post" action="/user/findpass" data-k-findpass-form>`) {
		t.Errorf("findpass form missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `name="user_name"`) || !strings.Contains(got, `autocomplete="username"`) {
		t.Errorf("account field missing:\n%s", got)
	}
	if !strings.Contains(got, `name="user_question"`) {
		t.Errorf("question field missing:\n%s", got)
	}
	if !strings.Contains(got, `name="user_answer"`) {
		t.Errorf("answer field missing:\n%s", got)
	}
	if !strings.Contains(got, `name="user_pwd"`) || !strings.Contains(got, `minlength="8"`) || !strings.Contains(got, `autocomplete="new-password"`) {
		t.Errorf("new-password field missing or wrong:\n%s", got)
	}
	if !strings.Contains(got, `name="user_pwd2"`) {
		t.Errorf("confirm-password field missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-login__err" data-k-findpass-err hidden></p>`) {
		t.Errorf("hidden error slot missing:\n%s", got)
	}
	if !strings.Contains(got, `>立即找回</button>`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-login`) || !strings.Contains(got, "返回登录") {
		t.Errorf("switch-to-login button hook missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/"`) || !strings.Contains(got, `aria-label="关闭"`) {
		t.Errorf("close link missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-auth-gate="findpass"`) {
		t.Errorf("auth-gate hook missing:\n%s", got)
	}
}

// TestRenderXSSEscaping asserts every model field that reaches the browser is
// contextually escaped — title, site name, description, heading and the error
// message never emit raw markup (negative: XSS).
func TestRenderXSSEscaping(t *testing.T) {
	got := render(t, FindpassPage{
		Envelope: Envelope{
			SiteName:    `看剧 <站> "X" & Co`,
			Title:       `找回 <密码> "A" & B`,
			Description: `描述 <meta> "D" & E`,
		},
		PageTitle: `重置 <密> "P"`,
		Error:     `答案 <b>错误</b> & "E"`,
	})

	if strings.Contains(got, "<b>错误</b>") {
		t.Errorf("error markup not escaped:\n%s", got)
	}
	if !strings.Contains(got, "答案 &lt;b&gt;错误&lt;/b&gt; &amp; &#34;E&#34;") {
		t.Errorf("escaped error message missing:\n%s", got)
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

// TestRenderEmptyState asserts a zero-value page (missing site name, title,
// description, heading) renders the fallbacks — title "找回密码" without a site
// suffix, no description meta, the fully rendered form, and the hidden empty
// error slot — still without JS (negative: missing data).
func TestRenderEmptyState(t *testing.T) {
	got := render(t, FindpassPage{})

	if !strings.Contains(got, "<title>找回密码</title>") {
		t.Errorf("default title without site suffix missing:\n%s", got)
	}
	if strings.Contains(got, `name="description"`) {
		t.Errorf("empty description must omit the meta tag:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("empty page must not render a canonical link:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-auth-panel__title" id="k-findpass-t">找回密码</h1>`) {
		t.Errorf("default heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="k-login" method="post" action="/user/findpass" data-k-findpass-form>`) {
		t.Errorf("form must render even with no data:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-login__err" data-k-findpass-err hidden></p>`) {
		t.Errorf("empty error slot must render hidden:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderErrorState asserts the server-rendered error shows in the
// data-k-findpass-err slot (unhidden) when Error is set, and stays hidden when
// empty — the two error-state branches.
func TestRenderErrorState(t *testing.T) {
	withErr := render(t, FindpassPage{Envelope: Envelope{SiteName: "看剧站"}, Error: "密保答案不匹配"})

	if !strings.Contains(withErr, `<p class="k-login__err" data-k-findpass-err>密保答案不匹配</p>`) {
		t.Errorf("error slot must render the message without hidden:\n%s", withErr)
	}
	if strings.Contains(withErr, `data-k-findpass-err hidden`) {
		t.Errorf("error slot must not be hidden when Error is set:\n%s", withErr)
	}

	empty := render(t, FindpassPage{Envelope: Envelope{SiteName: "看剧站"}})
	if !strings.Contains(empty, `<p class="k-login__err" data-k-findpass-err hidden></p>`) {
		t.Errorf("error slot must be hidden and empty by default:\n%s", empty)
	}
}

// TestDocTitle locks the v11 title-block fallback: explicit Title wins,
// otherwise "{PageTitle} - {SiteName}", and a missing SiteName yields the bare
// heading.
func TestDocTitle(t *testing.T) {
	cases := []struct {
		name string
		p    FindpassPage
		want string
	}{
		{"explicit", FindpassPage{Envelope: Envelope{Title: "显式标题", SiteName: "看剧站"}}, "显式标题"},
		{"fallback", FindpassPage{Envelope: Envelope{SiteName: "看剧站"}}, "找回密码 - 看剧站"},
		{"custom-heading", FindpassPage{Envelope: Envelope{SiteName: "看剧站"}, PageTitle: "重置密码"}, "重置密码 - 看剧站"},
		{"no-site", FindpassPage{}, "找回密码"},
	}
	for _, c := range cases {
		if got := c.p.DocTitle(); got != c.want {
			t.Errorf("%s: DocTitle() = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestHeading locks the panel-heading fallback (v11 T.t('findpass_title')).
func TestHeading(t *testing.T) {
	if got := (FindpassPage{}).Heading(); got != "找回密码" {
		t.Errorf("Heading() default = %q, want 找回密码", got)
	}
	if got := (FindpassPage{PageTitle: "重置密码"}).Heading(); got != "重置密码" {
		t.Errorf("Heading() custom = %q, want 重置密码", got)
	}
}

// TestFindpassPageJSONContract locks the wire shape the internal page API must
// produce for /user/findpass: exact field names/order and omitempty.
func TestFindpassPageJSONContract(t *testing.T) {
	p := FindpassPage{
		Envelope:  Envelope{SiteName: "看剧站", Title: "找回密码", Description: "站点描述", Lang: "zh-Hans"},
		PageTitle: "找回密码",
		Error:     "答案错误",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"site_name":"看剧站","title":"找回密码","description":"站点描述","lang":"zh-Hans","page_title":"找回密码","error":"答案错误"}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back FindpassPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal response: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestFindpassPageJSONDefaultOmitted locks the zero-value wire shape: an empty
// findpass page omits every optional field and still renders the full form.
func TestFindpassPageJSONDefaultOmitted(t *testing.T) {
	p := FindpassPage{}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{}` {
		t.Errorf("zero-value page must marshal to {}: got %s", b)
	}

	got := render(t, p)
	if !strings.Contains(got, `<form class="k-login" method="post" action="/user/findpass" data-k-findpass-form>`) {
		t.Errorf("default page must still render the form:\n%s", got)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name ("findpass.html"). A rename here breaks the package Render lookup.
func TestTemplateName(t *testing.T) {
	if templates.Lookup("findpass.html") == nil {
		t.Errorf("Lookup(%q) is nil", "findpass.html")
	}
}
