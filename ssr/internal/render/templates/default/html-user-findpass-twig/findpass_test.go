package userfindpass

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func render(t *testing.T, p FindPassPage) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, p); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

// TestRenderFindPassNoJSFirstScreen locks the default theme find-pass first
// screen: a standalone document whose title and robots are server-rendered and
// escaped, with the v11 body id/class and no <script>, no canonical.
func TestRenderFindPassNoJSFirstScreen(t *testing.T) {
	got := render(t, FindPassPage{
		SiteName:    "默认站",
		LangEnabled: []string{"zh-Hans", "en"},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if strings.Contains(got, "rel=\"canonical\"") {
		t.Errorf("auth page must not emit canonical:\n%s", got)
	}
	if !strings.Contains(got, `<body id="reg" class="auth-ui auth-ui-page">`) {
		t.Errorf("v11 body id/class missing:\n%s", got)
	}
	if !strings.Contains(got, "<title>找回密码 - 默认站</title>") {
		t.Errorf("document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("robots meta missing:\n%s", got)
	}
	if !strings.Contains(got, `lang="zh-Hans"`) {
		t.Errorf("html lang attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang-enabled="zh-Hans,en"`) {
		t.Errorf("data-lang-enabled attribute missing:\n%s", got)
	}
}

// TestRenderFindPassQuestionForm locks the 预留问题找回密码 form: every control
// id/name/placeholder/data-placeholder is faithful to v11 and aligned to the
// POST /api/auth/find-password JSON field derivation.
func TestRenderFindPassQuestionForm(t *testing.T) {
	got := render(t, FindPassPage{SiteName: "默认站"})

	if !strings.Contains(got, `<form method="post" id="fm-findpass" class="auth-panel auth-panel-findpass" action="">`) {
		t.Errorf("question form root missing:\n%s", got)
	}
	// Account / question / answer fields.
	if !strings.Contains(got, `<input type="text" id="find_user_name" name="user_name" class="reg-control" placeholder="输入您的登录账号" data-placeholder="user_place_dlzh">`) {
		t.Errorf("user_name control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" id="find_user_question" name="user_question" class="reg-control" placeholder="请输入您的密保问题" data-placeholder="user_place_mbwentyi">`) {
		t.Errorf("user_question control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" id="find_user_answer" name="user_answer" class="reg-control" placeholder="请输入您的密保答案" data-placeholder="user_place_mbdaan">`) {
		t.Errorf("user_answer control missing:\n%s", got)
	}
	// New password + confirm (with eye toggle spans).
	if !strings.Contains(got, `<input type="password" id="find_user_pwd" name="user_pwd" class="reg-control" placeholder="请输入新密码" data-placeholder="user_place_xmm" autocomplete="new-password">`) {
		t.Errorf("user_pwd control missing:\n%s", got)
	}
	if !strings.Contains(got, `<span class="auth-pwd-eye" data-target="#find_user_pwd" role="button" tabindex="0" aria-label="显示或隐藏密码" data-aria-label="auth_pwd_toggle_aria"></span>`) {
		t.Errorf("user_pwd eye toggle missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="password" id="find_user_pwd2" name="user_pwd2" class="reg-control" placeholder="请输入您的确认密码" data-placeholder="user_place_querenmm" autocomplete="new-password">`) {
		t.Errorf("user_pwd2 control missing:\n%s", got)
	}
	// Graphic captcha (verify) + placeholder image.
	if !strings.Contains(got, `<input type="text" class="reg-control w150" id="verify_findpass" name="verify" placeholder="请输入您的验证码" data-placeholder="user_place_yanzm">`) {
		t.Errorf("verify control missing:\n%s", got)
	}
	if !strings.Contains(got, `<img class="fr m-hi" id="verify_img_findpass" src="`+DefaultCaptchaPlaceholder+`" alt="单击刷新" data-alt="string_click_refresh" title="单击刷新" data-title="string_click_refresh">`) {
		t.Errorf("captcha placeholder img missing:\n%s", got)
	}
	// Error tip + submit button (inert without JS, faithful to v11).
	if !strings.Contains(got, `<p class="error-tip" id="error_tip_findpass"></p>`) {
		t.Errorf("error tip missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" id="btn_submit_findpass" class="btn-brand btn-sub auth-page-btn" data-value="btn_ljzh" value="立即找回">`) {
		t.Errorf("submit button missing:\n%s", got)
	}
}

// TestRenderFindPassCodeForm locks the 手机/邮箱验证码找回 form: channel select,
// target + send-code button, code, password/password2 and the reset button.
func TestRenderFindPassCodeForm(t *testing.T) {
	got := render(t, FindPassPage{SiteName: "默认站"})

	if !strings.Contains(got, `<form method="post" id="fm-findpass-code" class="auth-panel auth-panel-findpass-code" action="">`) {
		t.Errorf("code form root missing:\n%s", got)
	}
	// Channel select with email/phone options.
	if !strings.Contains(got, `<select id="find_code_channel" class="reg-control" name="channel">`) {
		t.Errorf("channel select missing:\n%s", got)
	}
	if !strings.Contains(got, `<option data-lang="user_place_email1" value="email">邮箱</option>`) {
		t.Errorf("email option missing:\n%s", got)
	}
	if !strings.Contains(got, `<option data-lang="user_phone" value="phone">手机</option>`) {
		t.Errorf("phone option missing:\n%s", got)
	}
	// Target + send-code.
	if !strings.Contains(got, `<input type="text" id="find_code_target" name="target" class="reg-control" placeholder="手机号或邮箱" data-placeholder="ui_4df43e5457">`) {
		t.Errorf("target control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" id="btn_find_send_code" class="bind-send" data-value="get_verification_code" value="获取验证码" style="margin-top:8px;">`) {
		t.Errorf("send-code button missing:\n%s", got)
	}
	// Code + new password x2 (no eye toggle on the code path, faithful to v11).
	if !strings.Contains(got, `<input type="text" id="find_code_code" name="code" class="reg-control" placeholder="短信/邮箱验证码" data-placeholder="ui_4d4fef4726" autocomplete="one-time-code">`) {
		t.Errorf("code control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="password" id="find_code_pwd" name="password" class="reg-control" placeholder="请输入新密码" data-placeholder="user_place_xmm" autocomplete="new-password">`) {
		t.Errorf("code password control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="password" id="find_code_pwd2" name="password2" class="reg-control" placeholder="请再次输入新密码" data-placeholder="ui_d98a14a912" autocomplete="new-password">`) {
		t.Errorf("code password2 control missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="button" id="btn_submit_findpass_code" class="btn-brand btn-sub auth-page-btn" data-value="user_reset_pwd_by_code" value="验证码重置密码">`) {
		t.Errorf("reset button missing:\n%s", got)
	}
	// The 直接登录 link back to /user/login.
	if !strings.Contains(got, `<a data-lang="user_zjdengl" href="/user/login" class="mac_user">直接登录</a>`) {
		t.Errorf("login link missing:\n%s", got)
	}
}

// TestRenderFindPassMobileNav locks the mobile nav bar: the inert back button
// (javascript:; neutralized to #) and the 预留问题找回密码 title.
func TestRenderFindPassMobileNav(t *testing.T) {
	got := render(t, FindPassPage{SiteName: "默认站"})

	if !strings.Contains(got, `<a href="#" class="btn-left" id="auth_nav_back"><i class="iconfont ico-right">&#xe625;</i></a>`) {
		t.Errorf("back button missing or not neutralized:\n%s", got)
	}
	if !strings.Contains(got, `<span data-lang="ui_9f788c227a" class="mb-title">预留问题找回密码</span>`) {
		t.Errorf("mobile title missing:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "javascript:") {
		t.Errorf("must not emit javascript: scheme:\n%s", got)
	}
}

// TestRenderFindPassXSSEscaping is the negative case: hostile input in the site
// name and title must be escaped, never emitted as live markup or a script.
func TestRenderFindPassXSSEscaping(t *testing.T) {
	got := render(t, FindPassPage{
		SiteName: `站<script>alert(1)</script>`,
		Title:    `标题"><script>alert(2)</script>`,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("hostile input produced a live <script> tag:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("site name script was not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;alert(2)&lt;/script&gt;") {
		t.Errorf("title script was not escaped:\n%s", got)
	}
}

// TestRenderFindPassTitleFallback locks the title derivation: explicit Title
// wins, else 「找回密码 - site.name」, then 找回密码 alone.
func TestRenderFindPassTitleFallback(t *testing.T) {
	if got := (FindPassPage{SiteName: "默认站"}).TitleOr(); got != "找回密码 - 默认站" {
		t.Errorf("TitleOr(site) = %q, want 找回密码 - 默认站", got)
	}
	if got := (FindPassPage{SiteName: "默认站", Title: "自定义"}).TitleOr(); got != "自定义" {
		t.Errorf("TitleOr(explicit) = %q, want 自定义", got)
	}
	if got := (FindPassPage{}).TitleOr(); got != "找回密码" {
		t.Errorf("TitleOr(empty) = %q, want 找回密码", got)
	}
}

// TestRenderFindPassEmptySiteName locks the empty-site shell: the title falls
// back to 找回密码 alone and the logo link renders an empty text anchor.
func TestRenderFindPassEmptySiteName(t *testing.T) {
	got := render(t, FindPassPage{})

	if !strings.Contains(got, "<title>找回密码</title>") {
		t.Errorf("empty site title fallback missing:\n%s", got)
	}
	if !strings.Contains(got, `<a href="/" title="" class="mac-logo logo logo_b white_logo"></a>`) {
		t.Errorf("empty logo link missing:\n%s", got)
	}
}

// TestRenderFindPassLangEnabledFallback locks the data-lang-enabled default: an
// empty LangEnabled list renders the default zh-Hans code (single-language
// site), matching v11 front_langs() which is never empty.
func TestRenderFindPassLangEnabledFallback(t *testing.T) {
	got := render(t, FindPassPage{SiteName: "默认站"})

	if !strings.Contains(got, `data-lang-enabled="zh-Hans"`) {
		t.Errorf("data-lang-enabled default missing:\n%s", got)
	}
}

// TestRenderFindPassTemplateName locks the lookup name: ParseFS names the
// template by its base name ("findpass.html"), the name the shared renderer
// must dispatch to once the embed glob includes
// templates/default/html-user-findpass-twig/*.
func TestRenderFindPassTemplateName(t *testing.T) {
	if findpassTmpl.Name() != "findpass.html" {
		t.Errorf("template base name = %q, want %q", findpassTmpl.Name(), "findpass.html")
	}
	if findpassTmpl.Lookup("findpass.html") == nil {
		t.Errorf("Lookup(%q) is nil", "findpass.html")
	}
}

// TestFindPassDerived locks the RobotsOr/LangOr/LangEnabledCSV fallbacks.
func TestFindPassDerived(t *testing.T) {
	if got := (FindPassPage{}).RobotsOr(); got != DefaultRobots {
		t.Errorf("RobotsOr(empty) = %q, want %q", got, DefaultRobots)
	}
	if got := (FindPassPage{Robots: "index,follow"}).RobotsOr(); got != "index,follow" {
		t.Errorf("RobotsOr(explicit) = %q, want index,follow", got)
	}
	if got := (FindPassPage{}).LangOr(); got != DefaultLang {
		t.Errorf("LangOr(empty) = %q, want %q", got, DefaultLang)
	}
	if got := (FindPassPage{Lang: "en"}).LangOr(); got != "en" {
		t.Errorf("LangOr(explicit) = %q, want en", got)
	}
	if got := (FindPassPage{}).LangEnabledCSV(); got != DefaultLang {
		t.Errorf("LangEnabledCSV(empty) = %q, want %q", got, DefaultLang)
	}
	if got := (FindPassPage{LangEnabled: []string{"zh-Hans", "en"}}).LangEnabledCSV(); got != "zh-Hans,en" {
		t.Errorf("LangEnabledCSV(2) = %q, want zh-Hans,en", got)
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter for the find-pass page must populate, and that it
// round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := FindPassPage{
		SiteName:    "默认站",
		Title:       "找回密码 - 默认站",
		Robots:      "noindex,nofollow",
		Lang:        "zh-Hans",
		LangEnabled: []string{"zh-Hans", "en"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back FindPassPage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}
