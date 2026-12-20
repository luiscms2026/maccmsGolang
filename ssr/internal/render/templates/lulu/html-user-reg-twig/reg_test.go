package reg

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

// TestRenderGuestGate asserts the guest first screen: a standalone HTML
// document with the "注册 - {site}" title, the body data-k-auth-gate="register"
// marker and the guest fallback (hint + 打开登录 button), without any
// <script> dependency or canonical link, and — crucially — WITHOUT any
// registration form fields (the lulu reg gate never renders 账号/密码/验证码
// inputs; the actual form is a JS-opened dialog in widget/overlays.twig).
func TestRenderGuestGate(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "canonical") {
		t.Errorf("member page emitted a canonical reference:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>注册 - 噜噜视频</title>") {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body data-boost data-k-auth-gate="register">`) {
		t.Errorf("body data-k-auth-gate marker missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-gate" data-k-auth-gate="register">`) {
		t.Errorf("k-auth-gate wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-gate__hint">在弹层中登录或注册；关闭后返回首页。</p>`) {
		t.Errorf("guest hint missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-login data-k-auth-open="register"`) {
		t.Errorf("guest 打开登录 button marker missing:\n%s", got)
	}
	if !strings.Contains(got, `>打开登录</button>`) {
		t.Errorf("guest button label missing:\n%s", got)
	}

	// Negative faithfulness: lulu reg is the gate, not the form. The actual
	// 账号/密码/验证码 form lives in widget/overlays.twig and is opened by JS.
	for _, absent := range []string{"<form", "type=\"text\"", "type=\"password\"", "name=\"user_name\"", "name=\"user_pwd\"", "验证码", "邀请码", "注册并登录"} {
		if strings.Contains(got, absent) {
			t.Errorf("registration form leaked into the gate (%q):\n%s", absent, got)
		}
	}
}

// TestRenderSignedInPanel asserts the signed-in branch: user.user_id > 0
// renders the already-signed-in status panel (账号登录 / 账号使用中 / 首页 link)
// and no fallback/button.
func TestRenderSignedInPanel(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", User: &User{UserID: 42}})

	if !strings.Contains(got, `<div class="k-auth-panel" role="status">`) {
		t.Errorf("signed-in panel missing:\n%s", got)
	}
	if !strings.Contains(got, `<h1 class="k-auth-panel__title">账号登录</h1>`) {
		t.Errorf("signed-in heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<p class="k-auth-panel__desc">账号使用中</p>`) {
		t.Errorf("signed-in description missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/">首页</a>`) {
		t.Errorf("signed-in home link missing:\n%s", got)
	}
	if strings.Contains(got, "k-auth-gate__fallback") {
		t.Errorf("guest fallback must not render for a signed-in member:\n%s", got)
	}
	if strings.Contains(got, "data-k-login") {
		t.Errorf("打开登录 button must not render for a signed-in member:\n%s", got)
	}
}

// TestRenderUserIDZeroIsGuest asserts user_id = 0 (v11 ThemeRenderer guest
// `['user_id' => 0]`) renders the guest branch, not the signed-in panel.
func TestRenderUserIDZeroIsGuest(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", User: &User{UserID: 0}})

	if strings.Contains(got, "k-auth-panel") {
		t.Errorf("user_id=0 must render the guest branch:\n%s", got)
	}
	if !strings.Contains(got, "k-auth-gate__fallback") {
		t.Errorf("guest fallback missing for user_id=0:\n%s", got)
	}
}

// TestRenderEmptyState locks the zero-value empty state: an empty Page still
// renders the default zh-Hans guest gate without panicking.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, "<title>注册</title>") {
		t.Errorf("no-site document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-gate" data-k-auth-gate="register">`) {
		t.Errorf("default gate missing:\n%s", got)
	}
	if !strings.Contains(got, "在弹层中登录或注册；关闭后返回首页。") {
		t.Errorf("default hint missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("empty state must not depend on JavaScript:\n%s", got)
	}
}

// TestRenderEscapesContent asserts every model field that reaches the browser
// is escaped contextually — no raw markup, no inline script, unsafe URL
// schemes neutralized.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜<script>alert(1)</script>视频",
		PageTitle:     `<img src=x onerror=alert(1)>`,
		Description:   `描述 & "值"`,
		LoginTitle:    `<b>账号</b>`,
		RailAccActive: `<i>使用中</i>`,
		NavHome:       `<span>首页</span>`,
		AuthGateHint:  `<em>提示</em> & "x"`,
		AuthOpenLogin: `<u>打开</u>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("site name with <script> must be escaped, not emitted:\n%s", got)
	}
	if strings.Contains(got, "<img") || strings.Contains(got, "<b>") ||
		strings.Contains(got, "<i>") || strings.Contains(got, "<span>") ||
		strings.Contains(got, "<em>") || strings.Contains(got, "<u>") {
		t.Errorf("markup in model fields must be escaped, not emitted:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt; - `) {
		t.Errorf("escaped page title missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `content="描述 &amp; &#34;值&#34;"`) {
		t.Errorf("escaped description missing:\n%s", got)
	}
}

// TestRenderSignedInEscapes asserts the signed-in branch escapes the login
// title / description / home link label too.
func TestRenderSignedInEscapes(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		LoginTitle:    `<img src=x onerror=alert(1)>`,
		RailAccActive: `<b>使用中</b>`,
		NavHome:       `<a href="javascript:alert(1)">首页</a>`,
		User:          &User{UserID: 1},
	})

	if strings.Contains(got, "<img") || strings.Contains(got, "<b>") {
		t.Errorf("signed-in labels must be escaped, not emitted:\n%s", got)
	}
	// The injected <a href="javascript:..."> is escaped as text content; the
	// real safety guarantee is that no href attribute ever carries a
	// javascript: scheme (the href stays the literal "/").
	if strings.Contains(got, `href="javascript:`) {
		t.Errorf("href attribute must never carry a javascript: scheme:\n%s", got)
	}
	if !strings.Contains(got, `&lt;img src=x onerror=alert(1)&gt;`) {
		t.Errorf("escaped login title missing:\n%s", got)
	}
	// The home link href stays the literal "/" (never model data).
	if !strings.Contains(got, `<a class="k-btn k-btn--primary" href="/">`) {
		t.Errorf("home link href must stay literal /:\n%s", got)
	}
}

// TestRenderLangFallback locks the <html lang> default and explicit override.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}

	en := render(t, Page{SiteName: "Lulu", Lang: "en", PageTitle: "Sign up", AuthGateHint: "Hint", AuthOpenLogin: "Open"})
	if !strings.Contains(en, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", en)
	}
}

// TestRenderAuthModeOverride locks the auth mode override flowing into both
// data-k-auth-gate attributes and data-k-auth-open (e.g. an integrator
// reusing this gate for login would pass AuthMode="login").
func TestRenderAuthModeOverride(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", AuthMode: "login"})

	if !strings.Contains(got, `<body data-boost data-k-auth-gate="login">`) {
		t.Errorf("body auth mode override missing:\n%s", got)
	}
	if !strings.Contains(got, `<div class="k-auth-gate" data-k-auth-gate="login">`) {
		t.Errorf("gate auth mode override missing:\n%s", got)
	}
	if !strings.Contains(got, `data-k-auth-open="login"`) {
		t.Errorf("button auth mode override missing:\n%s", got)
	}
}

// TestRenderDefaultAuthModeIsRegister locks the v11 reg.twig default: an empty
// AuthMode must render "register" in the body, gate and button, never "login".
func TestRenderDefaultAuthModeIsRegister(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, `data-k-auth-gate="login"`) {
		t.Errorf("reg gate must default to register, not login:\n%s", got)
	}
	if !strings.Contains(got, `data-k-auth-open="register"`) {
		t.Errorf("reg gate button must default to register:\n%s", got)
	}
}

// TestRenderGuestLabelOverrides locks the guest-branch i18n labels overriding
// the zh-Hans defaults.
func TestRenderGuestLabelOverrides(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		PageTitle:     "Sign up",
		AuthGateHint:  "Sign in or register in the dialog.",
		AuthOpenLogin: "Open sign-in",
	})

	for _, want := range []string{
		"<title>Sign up - 噜噜视频</title>",
		"<p class=\"k-auth-gate__hint\">Sign in or register in the dialog.</p>",
		">Open sign-in</button>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("guest label override %q missing:\n%s", want, got)
		}
	}
}

// TestRenderSignedInLabelOverrides locks the signed-in-branch i18n labels
// overriding the zh-Hans defaults.
func TestRenderSignedInLabelOverrides(t *testing.T) {
	got := render(t, Page{
		SiteName:      "噜噜视频",
		LoginTitle:    "Account sign in",
		RailAccActive: "Signed in",
		NavHome:       "Home",
		User:          &User{UserID: 1},
	})

	for _, want := range []string{
		"<h1 class=\"k-auth-panel__title\">Account sign in</h1>",
		"<p class=\"k-auth-panel__desc\">Signed in</p>",
		"<a class=\"k-btn k-btn--primary\" href=\"/\">Home</a>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("signed-in label override %q missing:\n%s", want, got)
		}
	}
}

// TestDocumentTitle locks the <title> composition rule (v11 title block:
// "{pt_reg} - {_doc_site}").
func TestDocumentTitle(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"explicit-title", Page{Title: "自定义标题", PageTitle: "注册", SiteName: "噜噜视频"}, "自定义标题"},
		{"composed", Page{PageTitle: "注册", SiteName: "噜噜视频"}, "注册 - 噜噜视频"},
		{"default-page-title", Page{SiteName: "噜噜视频"}, "注册 - 噜噜视频"},
		{"no-site-name", Page{PageTitle: "注册"}, "注册"},
		{"empty", Page{}, "注册"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocumentTitle(); got != c.want {
				t.Errorf("DocumentTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestRenderMetadataOmitted locks the member-page metadata shape: with no
// description the tag is absent, and a canonical link can never appear.
func TestRenderMetadataOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

	if strings.Contains(got, `name="description"`) {
		t.Errorf("description meta must be absent when empty:\n%s", got)
	}
	if strings.Contains(got, `rel="canonical"`) {
		t.Errorf("canonical link must be absent for member pages:\n%s", got)
	}
	if !strings.Contains(got, "<title>注册 - 噜噜视频</title>") {
		t.Errorf("composed title missing:\n%s", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for the lulu reg page: field names and lossless round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:      "噜噜视频",
		Title:         "注册 - 噜噜视频",
		PageTitle:     "注册",
		Description:   "示例描述",
		Lang:          "zh-Hans",
		AuthMode:      "register",
		LoginTitle:    "账号登录",
		RailAccActive: "账号使用中",
		NavHome:       "首页",
		AuthGateHint:  "在弹层中登录或注册；关闭后返回首页。",
		AuthOpenLogin: "打开登录",
		User:          &User{UserID: 42},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"注册 - 噜噜视频"`,
		`"page_title":"注册"`,
		`"description":"示例描述"`,
		`"lang":"zh-Hans"`,
		`"auth_mode":"register"`,
		`"login_title":"账号登录"`,
		`"rail_acc_active":"账号使用中"`,
		`"nav_home":"首页"`,
		`"auth_gate_hint":"在弹层中登录或注册；关闭后返回首页。"`,
		`"auth_open_login":"打开登录"`,
		`"user":{"user_id":42}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("marshal missing %s:\n%s", want, b)
		}
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}

	// A minimal model must marshal to {} (all fields omitempty).
	min, err := json.Marshal(Page{})
	if err != nil {
		t.Fatalf("marshal minimal: %v", err)
	}
	if string(min) != `{}` {
		t.Errorf("minimal Page = %s, want {}", min)
	}
}

// TestTemplateName locks the lookup name: ParseFS names the template by its
// base name, the name the shared renderer must dispatch to once the embed glob
// includes templates/lulu/html-user-reg-twig/*.
func TestTemplateName(t *testing.T) {
	if regTmpl.Lookup("reg.html") == nil {
		t.Errorf("Lookup(reg.html) is nil")
	}
}
