package userbind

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

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
}

func assertNoCanonical(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(html, "canonical") {
		t.Errorf("%s member-center page must not emit page.canonical:\n%s", name, html)
	}
	if strings.Contains(html, `rel="canonical"`) {
		t.Errorf("%s member-center page must not emit a canonical link:\n%s", name, html)
	}
}

// TestRenderEmailFormNoJSFirstScreen locks the default theme 绑定邮箱 form
// branch (v11 default ac=email): a standalone document whose <title>,
// the #userBindRoot data-* attributes, the #fm form (hidden ac / to / code /
// user_pwd / submit) and the channel data-lang/data-placeholder keys are
// server-rendered and escaped, with no <script>, no canonical and no external
// beacon.
func TestRenderEmailFormNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Lang:     "zh-Hans",
		AC:       ChannelEmail,
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "bind", got)
	assertNoCanonical(t, "bind", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>绑定邮箱 - 会员中心 - 默认站</title>`) {
		t.Errorf("resolved email title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="user-info-page-wrap user-bind-page-wrap">`) {
		t.Errorf("bind body class missing (v11 body_attrs):\n%s", got)
	}

	// v11 #userBindRoot data-* contract (data-url-bindmsg/bind/info + readonly).
	if !strings.Contains(got, `data-url-bindmsg="/api/user/bind/send-code"`) {
		t.Errorf("data-url-bindmsg attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-url-bind="/api/user/bind"`) {
		t.Errorf("data-url-bind attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-url-info="/user/info"`) {
		t.Errorf("data-url-info attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-readonly="0"`) {
		t.Errorf("form branch data-readonly must be 0:\n%s", got)
	}

	// The channel renders 邮箱 with data-lang="user_place_email1".
	if !strings.Contains(got, `data-lang="user_place_email1">邮箱</span>`) {
		t.Errorf("email channel label with data-lang missing:\n%s", got)
	}

	// The #fm form with the hidden ac field and the three inputs.
	if !strings.Contains(got, `<form id="fm" name="fm" method="post" action="">`) {
		t.Errorf("bind form shell missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="ac" value="email">`) {
		t.Errorf("hidden ac=email field missing:\n%s", got)
	}
	if !strings.Contains(got, `name="to"`) {
		t.Errorf("target input missing:\n%s", got)
	}
	if !strings.Contains(got, `data-placeholder="user_place_email"`) || !strings.Contains(got, `placeholder="请输入邮箱"`) {
		t.Errorf("email target placeholder keys missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" class="bind-send" id="btn_bind_send" data-value="string_login_yzm" value="获取验证码">`) {
		t.Errorf("send-code button missing:\n%s", got)
	}
	if !strings.Contains(got, `name="code"`) || !strings.Contains(got, `autocomplete="one-time-code"`) {
		t.Errorf("code input missing:\n%s", got)
	}
	if !strings.Contains(got, `name="user_pwd"`) || !strings.Contains(got, `autocomplete="current-password"`) {
		t.Errorf("password input missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" id="btn_submit" class="search-button" data-value="confirm_binding" value="确认绑定">`) {
		t.Errorf("submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/logout"`) {
		t.Errorf("logout link missing:\n%s", got)
	}
}

// TestRenderPhoneFormNoJSFirstScreen locks the ac=phone branch: the document
// title, the channel label data-lang="user_phone", the hidden ac=phone field
// and the 手机 placeholder keys all switch to the phone channel.
func TestRenderPhoneFormNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", AC: ChannelPhone})

	assertNoScript(t, "bind-phone", got)
	assertNoCanonical(t, "bind-phone", got)

	if !strings.Contains(got, `<title>绑定手机 - 会员中心 - 默认站</title>`) {
		t.Errorf("resolved phone title missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_phone">手机</span>`) {
		t.Errorf("phone channel label with data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="ac" value="phone">`) {
		t.Errorf("hidden ac=phone field missing:\n%s", got)
	}
	if !strings.Contains(got, `data-placeholder="user_place_shouji"`) || !strings.Contains(got, `placeholder="请输入手机号码"`) {
		t.Errorf("phone target placeholder keys missing:\n%s", got)
	}
}

// TestRenderReadonlyBranch locks the bind_readonly=true branch (already bound):
// the 已绑定 tip, the read-only input echoing the bound value and the
// 返回我的资料 back link render, and the #fm form is absent.
func TestRenderReadonlyBranch(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		AC:       ChannelEmail,
		Readonly: true,
		Email:    "demo@example.test",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
	})

	assertNoScript(t, "bind-readonly", got)
	assertNoCanonical(t, "bind-readonly", got)

	if !strings.Contains(got, `data-readonly="1"`) {
		t.Errorf("readonly branch data-readonly must be 1:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_bind_already_email"`) {
		t.Errorf("readonly tip data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, "当前账号已绑定邮箱") {
		t.Errorf("readonly tip text missing:\n%s", got)
	}
	if !strings.Contains(got, `readonly="readonly" aria-readonly="true" value="demo@example.test"`) {
		t.Errorf("read-only bound value input missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/user/info" class="bind-back-btn" data-lang="user_bind_go_info">返回我的资料</a>`) {
		t.Errorf("back-to-info link missing:\n%s", got)
	}

	// The read-only branch must not render the form fields.
	if strings.Contains(got, `name="to"`) || strings.Contains(got, `name="user_pwd"`) || strings.Contains(got, `name="code"`) {
		t.Errorf("readonly branch must not render the bind form:\n%s", got)
	}
}

// TestRenderPhoneReadonlyBranch locks the ac=phone readonly tip/data-lang and
// the bound phone value.
func TestRenderPhoneReadonlyBranch(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		AC:       ChannelPhone,
		Readonly: true,
		Phone:    "13800000000",
	})

	if !strings.Contains(got, `data-lang="user_bind_already_phone"`) {
		t.Errorf("phone readonly tip data-lang missing:\n%s", got)
	}
	if !strings.Contains(got, "当前账号已绑定手机") {
		t.Errorf("phone readonly tip text missing:\n%s", got)
	}
	if !strings.Contains(got, `value="13800000000"`) {
		t.Errorf("bound phone value missing:\n%s", got)
	}
}

// TestRenderEscapesContent locks that the site name, bound phone/email values
// and nav items are escaped contextually and unsafe URL schemes are
// neutralized by html/template.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName: `测试<站点> & "名字"`,
		AC:       ChannelEmail,
		Readonly: true,
		Email:    `a<b>&"c"`,
		Nav: []page.Item{
			{Title: "我的 <b>资料</b>", URL: "/user/info?x=1&y=2"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	// Document title escapes the site name in text context.
	if !strings.Contains(got, `<title>绑定邮箱 - 会员中心 - 测试&lt;站点&gt; &amp; &#34;名字&#34;</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	// Read-only bound value escapes in attribute context.
	if !strings.Contains(got, `value="a&lt;b&gt;&amp;&#34;c&#34;"`) {
		t.Errorf("escaped bound email value missing:\n%s", got)
	}
	// Nav labels escape and ampersands in href are escaped.
	if strings.Contains(got, "<b>资料</b>") {
		t.Errorf("embedded nav markup was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "我的 &lt;b&gt;资料&lt;/b&gt;") {
		t.Errorf("escaped nav label missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/info?x=1&amp;y=2"`) {
		t.Errorf("ampersand in nav href not escaped:\n%s", got)
	}
	// Unsafe URL scheme neutralized.
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe URL scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", got)
	}
}

// TestRenderACNormalization locks that a non-phone AC value renders the email
// channel (v11 `ac|default('email')` and `ac === 'phone' ? 'phone' : 'email'`),
// so a malicious ac can never inject markup or flip the channel unexpectedly.
func TestRenderACNormalization(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", AC: `"><script>alert(1)</script>`})

	assertNoScript(t, "normalized ac", got)
	if strings.Contains(got, `<script>alert`) {
		t.Errorf("malicious ac leaked raw <script>:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="ac" value="email">`) {
		t.Errorf("non-phone ac must normalize to email:\n%s", got)
	}
	if !strings.Contains(got, `<title>绑定邮箱 - 会员中心 - 默认站</title>`) {
		t.Errorf("non-phone ac must render the email title:\n%s", got)
	}
}

// TestRenderEmptyState locks the server-rendered empty bind page: a zero-valued
// Page defaults to the email channel and <html lang="zh-Hans">, still without
// JavaScript and without canonical.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	assertNoScript(t, "empty bind", got)
	assertNoCanonical(t, "empty bind", got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("empty page must default html lang to zh-Hans:\n%s", got)
	}
	if !strings.Contains(got, `<title>绑定邮箱 - 会员中心 - </title>`) {
		t.Errorf("empty page must render the 绑定邮箱 - 会员中心 - site.name shape:\n%s", got)
	}
	if !strings.Contains(got, `data-readonly="0"`) {
		t.Errorf("empty page must render the form branch:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="ac" value="email">`) {
		t.Errorf("empty page must default ac to email:\n%s", got)
	}
}

// TestRenderLangFallback locks the LangValue fallback: an explicit Lang wins,
// otherwise zh-Hans.
func TestRenderLangFallback(t *testing.T) {
	got := render(t, Page{Lang: "en"})
	if !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("explicit lang must be honoured:\n%s", got)
	}
}

// TestHelperMethods locks the render-side channel helpers: IsPhone/ACValue/
// DocTitle/ChannelLabel/ChannelLangKey/ChannelPlaceholder/ChannelValue and the
// readonly tip helpers all follow the v11 ac switch.
func TestHelperMethods(t *testing.T) {
	email := Page{}
	if email.IsPhone() {
		t.Errorf("zero AC must be email, IsPhone() = true")
	}
	if email.ACValue() != ChannelEmail {
		t.Errorf("ACValue() = %q, want email", email.ACValue())
	}
	if email.DocTitle() != "绑定邮箱 - 会员中心 - " {
		t.Errorf("DocTitle() = %q, want 绑定邮箱 - 会员中心 - ", email.DocTitle())
	}
	if email.ChannelLabel() != "邮箱" {
		t.Errorf("ChannelLabel() = %q, want 邮箱", email.ChannelLabel())
	}
	if email.ChannelLangKey() != "user_place_email1" {
		t.Errorf("ChannelLangKey() = %q, want user_place_email1", email.ChannelLangKey())
	}
	if email.ChannelPlaceholder() != "请输入邮箱" {
		t.Errorf("ChannelPlaceholder() = %q, want 请输入邮箱", email.ChannelPlaceholder())
	}
	if email.ChannelPlaceholderKey() != "user_place_email" {
		t.Errorf("ChannelPlaceholderKey() = %q, want user_place_email", email.ChannelPlaceholderKey())
	}
	if email.ChannelValue() != "" {
		t.Errorf("ChannelValue() = %q, want empty email", email.ChannelValue())
	}
	if email.AlreadyBoundLangKey() != "user_bind_already_email" {
		t.Errorf("AlreadyBoundLangKey() = %q, want user_bind_already_email", email.AlreadyBoundLangKey())
	}
	if !strings.Contains(email.AlreadyBoundTip(), "当前账号已绑定邮箱") {
		t.Errorf("AlreadyBoundTip() = %q, want email tip", email.AlreadyBoundTip())
	}

	phone := Page{AC: ChannelPhone, SiteName: "站点", Phone: "138", Email: "a@b"}
	if !phone.IsPhone() {
		t.Errorf("ac=phone must be phone, IsPhone() = false")
	}
	if phone.ACValue() != ChannelPhone {
		t.Errorf("ACValue() = %q, want phone", phone.ACValue())
	}
	if phone.DocTitle() != "绑定手机 - 会员中心 - 站点" {
		t.Errorf("DocTitle() = %q, want 绑定手机 - 会员中心 - 站点", phone.DocTitle())
	}
	if phone.ChannelLabel() != "手机" {
		t.Errorf("ChannelLabel() = %q, want 手机", phone.ChannelLabel())
	}
	if phone.ChannelLangKey() != "user_phone" {
		t.Errorf("ChannelLangKey() = %q, want user_phone", phone.ChannelLangKey())
	}
	if phone.ChannelPlaceholder() != "请输入手机号码" {
		t.Errorf("ChannelPlaceholder() = %q, want 请输入手机号码", phone.ChannelPlaceholder())
	}
	if phone.ChannelPlaceholderKey() != "user_place_shouji" {
		t.Errorf("ChannelPlaceholderKey() = %q, want user_place_shouji", phone.ChannelPlaceholderKey())
	}
	if phone.ChannelValue() != "138" {
		t.Errorf("ChannelValue() = %q, want 138", phone.ChannelValue())
	}
	if phone.AlreadyBoundLangKey() != "user_bind_already_phone" {
		t.Errorf("AlreadyBoundLangKey() = %q, want user_bind_already_phone", phone.AlreadyBoundLangKey())
	}
	if !strings.Contains(phone.AlreadyBoundTip(), "当前账号已绑定手机") {
		t.Errorf("AlreadyBoundTip() = %q, want phone tip", phone.AlreadyBoundTip())
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, proves it has no canonical field and
// that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName: "站点",
		Lang:     "zh-Hans",
		Robots:   "",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		AC:       ChannelEmail,
		Readonly: false,
		Phone:    "",
		Email:    "a@b.test",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("bind.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-user-bind-twig/*.
func TestTemplateNames(t *testing.T) {
	if bindTmpl.Lookup("bind.html") == nil {
		t.Errorf("Lookup(bind.html) is nil")
	}
}
