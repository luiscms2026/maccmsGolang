package findpassmsg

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

func phonePage() Page {
	return Page{
		SiteName: "测试站",
		Lang:     "zh-Hans",
		Langs: []Lang{
			{Code: "zh-Hans", Label: "简体中文"},
			{Code: "en", Label: "English"},
		},
		Ac: ChannelPhone,
	}
}

func emailPage() Page {
	p := phonePage()
	p.Ac = ChannelEmail
	return p
}

// TestRenderFindpassMsgNoJSFirstScreen locks the document shape: a full
// standalone document (with <!DOCTYPE html>, <html>/<head>/<body>), the
// noindex,nofollow robots meta, no <script> dependency and no third-party
// analytics iframe.
func TestRenderFindpassMsgNoJSFirstScreen(t *testing.T) {
	got := render(t, phonePage())

	if !strings.Contains(strings.ToLower(got), "<!doctype html>") {
		t.Errorf("findpass_msg is a full page, must emit a document doctype:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-enabled="zh-Hans,en">`) {
		t.Errorf("html lang/data-lang-enabled attributes missing:\n%s", got)
	}
	if !strings.Contains(got, `<body id="reg" class="auth-ui auth-ui-page">`) {
		t.Errorf("v11 body id/class missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "iframe") || strings.Contains(got, "cdn.data-2919.com") {
		t.Errorf("third-party analytics iframe must not be emitted (无外发):\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots noindex,nofollow meta missing:\n%s", got)
	}
}

// TestRenderFindpassMsgPhoneBranch locks the v11 phone channel: the document
// title, the data-findpass-channel attribute, the mobile nav label, the tel
// input and the 用邮箱找回 toggle link.
func TestRenderFindpassMsgPhoneBranch(t *testing.T) {
	got := render(t, phonePage())

	for _, want := range []string{
		`<title>手机找回密码 - 测试站</title>`,
		`<form method="post" id="fm" class="auth-panel" action="" data-findpass-channel="phone">`,
		`<span data-lang="user_phone">手机</span>`,
		`<input type="tel" id="to" name="phone" class="reg-control" data-placeholder="ui_06050ba393" placeholder="请输入您绑定的手机" autocomplete="tel">`,
		`<input type="text" id="code" name="code" class="reg-control" data-placeholder="user_place_code_phone" placeholder="请输入手机收到的验证码" autocomplete="one-time-code">`,
		`<a href="/user/findpass-msg?ac=email" data-lang="user_yyxzh">用邮箱找回</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("phone branch markup missing:\n  want: %s\n%s", want, got)
		}
	}
	// The email branch must be absent.
	if strings.Contains(got, `name="email"`) || strings.Contains(got, "请输入您绑定的邮箱") {
		t.Errorf("email branch must not render in the phone channel:\n%s", got)
	}
}

// TestRenderFindpassMsgEmailBranch locks the v11 email channel (the default
// for any non-"phone" ac): the email title, the email input and the 用手机找回
// toggle link.
func TestRenderFindpassMsgEmailBranch(t *testing.T) {
	got := render(t, emailPage())

	for _, want := range []string{
		`<title>邮箱找回密码 - 测试站</title>`,
		`<form method="post" id="fm" class="auth-panel" action="" data-findpass-channel="email">`,
		`<span data-lang="user_place_email1">邮箱</span>`,
		`<input type="email" id="to" name="email" class="reg-control" data-placeholder="string_login_yx" placeholder="请输入您绑定的邮箱" autocomplete="email">`,
		`<input type="text" id="code" name="code" class="reg-control" data-placeholder="user_place_code_email" placeholder="请输入邮箱收到的验证码" autocomplete="one-time-code">`,
		`<a href="/user/findpass-msg?ac=phone" data-lang="user_ysjzh">用手机找回</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("email branch markup missing:\n  want: %s\n%s", want, got)
		}
	}
	if strings.Contains(got, `name="phone"`) || strings.Contains(got, "请输入您绑定的手机") {
		t.Errorf("phone branch must not render in the email channel:\n%s", got)
	}
}

// TestRenderFindpassMsgResetForm locks the v11 hidden reset form `#fm2`: the
// 验证码/新密码/确认密码 inputs, the hidden display:none style and the 重置密码
// button.
func TestRenderFindpassMsgResetForm(t *testing.T) {
	got := render(t, phonePage())

	for _, want := range []string{
		`<form method="post" id="fm2" class="auth-panel" action="" style="display:none">`,
		`<span data-lang="user_yanzhengma">验证码</span>`,
		`<span data-lang="user_xmm">新密码</span>`,
		`<input type="password" id="user_pwd" name="password" class="reg-control" data-placeholder="user_place_xmm" placeholder="请输入新密码" autocomplete="new-password">`,
		`<span data-lang="string_login_qrmm">确认密码</span>`,
		`<input type="password" id="user_pwd2" name="password2" class="reg-control" data-placeholder="user_place_querenmm" placeholder="请输入您的确认密码" autocomplete="new-password">`,
		`<p class="error-tip" id="error_tip_reset"></p>`,
		`<input type="button" id="btn_submit" class="btn-brand btn-sub auth-page-btn" data-value="btn_czmm" value="重置密码">`,
		`<p class="error-tip" id="error_tip_send"></p>`,
		`<input type="button" id="btn_send" class="btn-brand btn-sub auth-page-btn" data-value="btn_fsyzm" value="发送验证码">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("reset form markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderFindpassMsgLinks locks the fixed auth link row: 直接登录 →
// /user/login and 用密保找回 → /user/findpass, both with their data-lang keys.
func TestRenderFindpassMsgLinks(t *testing.T) {
	got := render(t, phonePage())

	for _, want := range []string{
		`<a href="/user/login" class="mac_user" data-lang="user_zjdengl">直接登录</a>`,
		`<a href="/user/findpass" data-lang="user_ybbzh">用密保找回</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("auth link row markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderFindpassMsgTitleFallback locks the title defaults and the always
// emitted " - " separator: an empty TitlePhone/TitleEmail/SiteName still
// yields "手机找回密码 - ".
func TestRenderFindpassMsgTitleFallback(t *testing.T) {
	got := render(t, Page{Ac: ChannelPhone})
	if !strings.Contains(got, `<title>手机找回密码 - </title>`) {
		t.Errorf("phone title default fallback missing:\n%s", got)
	}

	email := render(t, Page{})
	if !strings.Contains(email, `<title>邮箱找回密码 - </title>`) {
		t.Errorf("email title default fallback missing:\n%s", email)
	}
}

// TestRenderFindpassMsgLangSwitch locks the v11 auth language switch: rendered
// only when more than one lang is enabled, the current lang carries is-active,
// and each button carries lang/data-lang-code.
func TestRenderFindpassMsgLangSwitch(t *testing.T) {
	got := render(t, phonePage())

	if !strings.Contains(got, `<div class="auth-page-lang-switch" role="group" aria-label="Language" data-testid="auth-lang-switch">`) {
		t.Errorf("lang switch wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="lang is-active" lang="zh-Hans" data-lang-code="zh-Hans">简体中文</button>`) {
		t.Errorf("active lang button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="lang" lang="en" data-lang-code="en">English</button>`) {
		t.Errorf("inactive lang button missing:\n%s", got)
	}
}

// TestRenderFindpassMsgNoLangSwitch locks the single-lang empty state: no
// language switch renders, and data-lang-enabled still lists the single code.
func TestRenderFindpassMsgNoLangSwitch(t *testing.T) {
	got := render(t, Page{Ac: ChannelEmail, Langs: []Lang{{Code: "zh-Hans", Label: "简体中文"}}})

	if strings.Contains(got, "auth-page-lang-switch") {
		t.Errorf("lang switch must be omitted for a single enabled lang:\n%s", got)
	}
	if !strings.Contains(got, `data-lang-enabled="zh-Hans"`) {
		t.Errorf("single lang code must still appear in data-lang-enabled:\n%s", got)
	}
}

// TestRenderFindpassMsgEscaping locks the escaping contract: user-controlled
// SiteName/title text is escaped in both the <title> and attribute contexts,
// no raw markup surfaces, and no javascript: URL is emitted anywhere.
func TestRenderFindpassMsgEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:   `<script>alert("x")</script>`,
		Ac:         ChannelPhone,
		TitlePhone: `<img src=x onerror=alert(1)>`,
	})

	if strings.Contains(got, "<script>alert") {
		t.Errorf("raw markup in SiteName was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped SiteName missing:\n%s", got)
	}
	if !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("escaped TitlePhone missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
}

// TestRenderFindpassMsgNoJavascriptURL locks the back anchor divergence: the
// v11 `href="javascript:;"` is replaced by a concrete /user/findpass link.
func TestRenderFindpassMsgNoJavascriptURL(t *testing.T) {
	got := render(t, phonePage())
	if !strings.Contains(got, `<a href="/user/findpass" class="btn-left" id="auth_nav_back">`) {
		t.Errorf("back anchor must use a concrete /user/findpass href:\n%s", got)
	}
	if strings.Contains(got, "javascript:;") {
		t.Errorf("v11 javascript:; back href must not be emitted:\n%s", got)
	}
}

// TestRenderFindpassMsgLogo locks the v11 _auth_logo structure: the two logo
// anchors (white visible, black display:none) with title=SiteName and the
// lottie spans carrying the builtin default lottie URLs.
func TestRenderFindpassMsgLogo(t *testing.T) {
	got := render(t, phonePage())

	for _, want := range []string{
		`<div class="mac-logo mac-logo--head-pending">`,
		`<a title="测试站" class="logo logo_b white_logo" href="/">`,
		`<span class="mac-logo-lottie" data-mac-logo-lottie="1" data-mac-logo-lottie-url="/theme/default/asset/lottie/logo/logo.json" aria-hidden="true"></span>`,
		`<a title="测试站" class="logo logo_b black_logo" style="display:none;" href="/">`,
		`<span class="mac-logo-lottie" data-mac-logo-lottie="1" data-mac-logo-lottie-url="/theme/default/asset/lottie/logo/logo-black.json" aria-hidden="true"></span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("logo markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderFindpassMsgTemplateName locks the lookup name: ParseFS names the
// template by its base name ("findpass_msg.html"), the name the internal page
// API must dispatch to.
func TestRenderFindpassMsgTemplateName(t *testing.T) {
	if findpassTmpl.Name() != "findpass_msg.html" {
		t.Errorf("template base name = %q, want %q", findpassTmpl.Name(), "findpass_msg.html")
	}
	if findpassTmpl.Lookup("findpass_msg.html") == nil {
		t.Errorf("Lookup(%q) is nil", "findpass_msg.html")
	}
}

// TestPageHelpers locks the derived helpers and the v11 ac normalization.
func TestPageHelpers(t *testing.T) {
	if !(Page{Ac: ChannelPhone}).IsPhone() {
		t.Errorf("IsPhone() = false for Ac=phone")
	}
	if (Page{Ac: ChannelEmail}).IsPhone() || (Page{}).IsPhone() {
		t.Errorf("IsPhone() = true for non-phone Ac")
	}
	if got := (Page{}).Channel(); got != ChannelEmail {
		t.Errorf("Channel() = %q, want %q", got, ChannelEmail)
	}
	if got := (Page{Ac: ChannelPhone}).Channel(); got != ChannelPhone {
		t.Errorf("Channel() = %q, want %q", got, ChannelPhone)
	}
	if got := (Page{}).LangValue(); got != defaultLang {
		t.Errorf("LangValue() = %q, want %q", got, defaultLang)
	}
	if got := (Page{DefaultLang: "en"}).LangValue(); got != "en" {
		t.Errorf("LangValue() = %q, want %q", got, "en")
	}
	if got := (Page{Lang: "ja", DefaultLang: "en"}).LangValue(); got != "ja" {
		t.Errorf("LangValue() = %q, want %q", got, "ja")
	}
	if got := (Page{}).LangEnabled(); got != "" {
		t.Errorf("LangEnabled() = %q, want empty", got)
	}
	if got := (Page{Langs: []Lang{{Code: "zh-Hans"}, {Code: "en"}, {Code: ""}}}).LangEnabled(); got != "zh-Hans,en" {
		t.Errorf("LangEnabled() = %q, want %q", got, "zh-Hans,en")
	}
	if (Page{Langs: []Lang{{Code: "zh-Hans"}}}).HasLangSwitch() {
		t.Errorf("HasLangSwitch() = true for a single lang")
	}
	if !(Page{Langs: []Lang{{Code: "zh-Hans"}, {Code: "en"}}}).HasLangSwitch() {
		t.Errorf("HasLangSwitch() = false for two langs")
	}
	if got := (Page{}).TitlePhoneOr(); got != defaultTitlePhone {
		t.Errorf("TitlePhoneOr() = %q, want %q", got, defaultTitlePhone)
	}
	if got := (Page{TitleEmail: "x"}).TitleEmailOr(); got != "x" {
		t.Errorf("TitleEmailOr() = %q, want %q", got, "x")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		SiteName:    "测试站",
		Lang:        "zh-Hans",
		DefaultLang: "zh-Hans",
		Langs:       []Lang{{Code: "zh-Hans", Label: "简体中文"}, {Code: "en", Label: "English"}},
		Ac:          ChannelPhone,
		TitlePhone:  "手机找回密码",
		TitleEmail:  "邮箱找回密码",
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
