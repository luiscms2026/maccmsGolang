package userreg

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

func assertNoScript(t *testing.T, name, html string) {
	t.Helper()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("%s first screen must not depend on JavaScript:\n%s", name, html)
	}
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

// TestRenderNoJSFirstScreen locks the default theme register first screen: a
// standalone document whose <html lang>+data-lang-enabled, noindex,nofollow
// robots meta, document <title>, mobile nav, register form fields, hidden
// find-pass form and bottom row are server-rendered, with the phone 验证码 and
// 图形验证码 blocks present (msg_channel=phone + verify), and no <script>.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{
		Lang:       "zh-Hans",
		SiteName:   "默认站",
		InviteCode: "INVITE1",
		InviterUID: 7,
		RegConfig:  RegConfig{MsgChannel: "phone", Verify: true},
	})

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	assertNoScript(t, "reg", got)
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-enabled="zh-Hans">`) {
		t.Errorf("html lang/data-lang-enabled attribute missing:\n%s", got)
	}
	if !strings.Contains(got, `<meta name="robots" content="noindex,nofollow">`) {
		t.Errorf("noindex,nofollow robots meta missing (v11 hard-codes it):\n%s", got)
	}
	if !strings.Contains(got, `<title>用户注册 - 默认站</title>`) {
		t.Errorf("document title (title_user_reg - site.name) missing:\n%s", got)
	}
	if !strings.Contains(got, `<body id="reg" class="auth-ui auth-ui-page">`) {
		t.Errorf("body id/class missing:\n%s", got)
	}

	// Register form shell and fields.
	if !strings.Contains(got, `<form method="post" id="fm-reg" class="auth-panel auth-panel-reg" action="">`) {
		t.Errorf("register form shell missing:\n%s", got)
	}
	for _, want := range []string{
		`id="reg_user_name" name="user_name"`,
		`id="reg_user_pwd" name="user_pwd"`,
		`id="reg_user_pwd2" name="user_pwd2"`,
		`id="invite_code" name="invite_code"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("register field missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `value="INVITE1"`) {
		t.Errorf("invite code value missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="hidden" id="reg_inviter_uid" value="7">`) {
		t.Errorf("hidden inviter uid missing:\n%s", got)
	}

	// phone channel block.
	if !strings.Contains(got, `data-channel="phone"`) {
		t.Errorf("msg_channel phone data-channel missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="user_sjhm"`) || !strings.Contains(got, "手机号码") {
		t.Errorf("phone channel label missing:\n%s", got)
	}
	if !strings.Contains(got, `id="btn_send_sms"`) || !strings.Contains(got, "发送验证码") {
		t.Errorf("send-code button missing:\n%s", got)
	}
	if !strings.Contains(got, `data-lang="ui_eb76c0623e"`) || !strings.Contains(got, "短信验证码") {
		t.Errorf("sms code label missing:\n%s", got)
	}

	// 图形验证码 block (verify=true).
	if !strings.Contains(got, `id="verify_reg" name="verify"`) {
		t.Errorf("register verify input missing:\n%s", got)
	}
	if !strings.Contains(got, `id="verify_img_reg"`) {
		t.Errorf("register verify img missing:\n%s", got)
	}

	// Submit button + bottom row.
	if !strings.Contains(got, `data-value="btn_lijizhuce"`) || !strings.Contains(got, "立即注册") {
		t.Errorf("register submit button missing:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/login" id="switch_to_login"`) {
		t.Errorf("switch-to-login link missing:\n%s", got)
	}

	// Hidden find-pass form is part of the shared shell (v11 reg.twig), kept
	// server-rendered but no-show.
	if !strings.Contains(got, `<form method="post" id="fm-findpass" class="auth-panel auth-panel-findpass no-show" action="">`) {
		t.Errorf("find-pass form shell missing:\n%s", got)
	}
	if !strings.Contains(got, `id="verify_img_findpass"`) {
		t.Errorf("find-pass verify img missing:\n%s", got)
	}
}

// TestRenderMsgChannelVariants locks the 手机/邮箱验证码 block: phone renders
// 手机号码/短信验证码 with autocomplete=tel, email renders 邮箱地址/邮件验证码
// with autocomplete=email, and an empty channel omits the whole block.
func TestRenderMsgChannelVariants(t *testing.T) {
	phone := render(t, Page{RegConfig: RegConfig{MsgChannel: "phone"}})
	if !strings.Contains(phone, `data-lang="user_sjhm"`) || !strings.Contains(phone, "手机号码") {
		t.Errorf("phone channel must render 手机号码:\n%s", phone)
	}
	if !strings.Contains(phone, `autocomplete="tel"`) {
		t.Errorf("phone channel autocomplete must be tel:\n%s", phone)
	}
	if !strings.Contains(phone, `data-lang="ui_eb76c0623e"`) || !strings.Contains(phone, "短信验证码") {
		t.Errorf("phone channel must render 短信验证码:\n%s", phone)
	}
	if strings.Contains(phone, "邮箱地址") || strings.Contains(phone, "user_yxdz") {
		t.Errorf("phone channel must not render email labels:\n%s", phone)
	}

	email := render(t, Page{RegConfig: RegConfig{MsgChannel: "email"}})
	if !strings.Contains(email, `data-lang="user_yxdz"`) || !strings.Contains(email, "邮箱地址") {
		t.Errorf("email channel must render 邮箱地址:\n%s", email)
	}
	if !strings.Contains(email, `autocomplete="email"`) {
		t.Errorf("email channel autocomplete must be email:\n%s", email)
	}
	if !strings.Contains(email, `data-lang="ui_fc97c258ee"`) || !strings.Contains(email, "邮件验证码") {
		t.Errorf("email channel must render 邮件验证码:\n%s", email)
	}
	if strings.Contains(email, "手机号码") || strings.Contains(email, "user_sjhm") {
		t.Errorf("email channel must not render phone labels:\n%s", email)
	}

	none := render(t, Page{})
	if strings.Contains(none, "reg_to") || strings.Contains(none, "reg_code") || strings.Contains(none, "btn_send_sms") {
		t.Errorf("empty msg_channel must omit the 手机/邮箱验证码 block:\n%s", none)
	}
}

// TestRenderVerifyBlock locks the 图形验证码 block: verify=true renders the
// register captcha input+img, verify=false (default) omits them; the find-pass
// captcha (verify_img_findpass) is always present.
func TestRenderVerifyBlock(t *testing.T) {
	on := render(t, Page{RegConfig: RegConfig{Verify: true}})
	if !strings.Contains(on, `id="verify_reg"`) || !strings.Contains(on, `id="verify_img_reg"`) {
		t.Errorf("verify=true must render the register captcha:\n%s", on)
	}

	off := render(t, Page{})
	if strings.Contains(off, "verify_reg") {
		t.Errorf("verify=false must omit the register captcha:\n%s", off)
	}
	// The find-pass captcha is unconditional (v11 findpass always needs it).
	if !strings.Contains(off, `id="verify_img_findpass"`) {
		t.Errorf("find-pass captcha must always render:\n%s", off)
	}
}

// TestRenderEscapesContent locks that site name, invite code, inviter uid and
// the per-language texts are escaped contextually, and that a malicious text or
// attribute value can never inject a <script>.
func TestRenderEscapesContent(t *testing.T) {
	got := render(t, Page{
		SiteName:   `合成<站点> & "名字"`,
		InviteCode: `a<b>&"c"`,
		InviterUID: 42,
		Texts: map[string]string{
			"title_user_reg": `注册<标题> & "x"`,
			"user_zhanghao":  `账号<script>alert(1)</script>`,
		},
	})

	assertNoScript(t, "escaped reg", got)

	if !strings.Contains(got, `<title>注册&lt;标题&gt; &amp; &#34;x&#34; - 合成&lt;站点&gt; &amp; &#34;名字&#34;</title>`) {
		t.Errorf("escaped document title missing:\n%s", got)
	}
	if !strings.Contains(got, `value="a&lt;b&gt;&amp;&#34;c&#34;"`) {
		t.Errorf("escaped invite code value missing:\n%s", got)
	}
	if !strings.Contains(got, `value="42"`) {
		t.Errorf("inviter uid value missing:\n%s", got)
	}
	if !strings.Contains(got, `>账号&lt;script&gt;alert(1)&lt;/script&gt;</span>`) {
		t.Errorf("escaped account label missing:\n%s", got)
	}

	// Raw markup must never leak through.
	if strings.Contains(got, "<b>") || strings.Contains(got, "账号<script>") || strings.Contains(got, "合成<站点>") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
}

// TestRenderLangSwitch locks the language switch: more than one enabled
// language renders the buttons with the active language marked is-active and
// the codes joined in data-lang-enabled; zero or one language omits the block.
func TestRenderLangSwitch(t *testing.T) {
	got := render(t, Page{
		Lang: "en",
		Langs: []Lang{
			{Code: "zh-Hans", Label: "简体中文"},
			{Code: "en", Label: "English"},
		},
	})

	if !strings.Contains(got, `data-lang-enabled="zh-Hans,en"`) {
		t.Errorf("data-lang-enabled must join enabled codes:\n%s", got)
	}
	if !strings.Contains(got, `data-testid="auth-lang-switch"`) {
		t.Errorf("language switch block missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="lang is-active" lang="en" data-lang-code="en">English</button>`) {
		t.Errorf("active language button missing:\n%s", got)
	}
	if !strings.Contains(got, `<button type="button" class="lang" lang="zh-Hans" data-lang-code="zh-Hans">简体中文</button>`) {
		t.Errorf("inactive language button missing:\n%s", got)
	}

	single := render(t, Page{Lang: "zh-Hans", Langs: []Lang{{Code: "zh-Hans", Label: "简体中文"}}})
	if strings.Contains(single, "auth-lang-switch") {
		t.Errorf("a single enabled language must omit the switch block:\n%s", single)
	}
	if !strings.Contains(single, `data-lang-enabled="zh-Hans"`) {
		t.Errorf("single language data-lang-enabled missing:\n%s", single)
	}

	empty := render(t, Page{})
	if strings.Contains(empty, "auth-lang-switch") {
		t.Errorf("no languages must omit the switch block:\n%s", empty)
	}
	if !strings.Contains(empty, `data-lang-enabled="zh-Hans"`) {
		t.Errorf("empty page must default data-lang-enabled to zh-Hans:\n%s", empty)
	}
}

// TestRenderEmptyState locks the server-rendered empty register page: a
// zero-valued Page renders the zh-Hans defaults, no msg_channel/verify blocks,
// the default <html lang>="zh-Hans" and title "用户注册 - ", still without JS.
func TestRenderEmptyState(t *testing.T) {
	got := render(t, Page{})

	if !strings.Contains(got, `<html lang="zh-Hans" data-lang-enabled="zh-Hans">`) {
		t.Errorf("empty page must default html lang and data-lang-enabled:\n%s", got)
	}
	if !strings.Contains(got, `<title>用户注册 - </title>`) {
		t.Errorf("empty page must render the title_user_reg - site.name shape:\n%s", got)
	}
	if !strings.Contains(got, `>账号</span>`) {
		t.Errorf("empty page must default the account label:\n%s", got)
	}
	if !strings.Contains(got, `placeholder="输入您的登录账号"`) {
		t.Errorf("empty page must default the account placeholder:\n%s", got)
	}
	if !strings.Contains(got, `>立即注册</span>`) && !strings.Contains(got, `value="立即注册"`) {
		t.Errorf("empty page must default the submit button:\n%s", got)
	}
	if !strings.Contains(got, `>立即找回</span>`) && !strings.Contains(got, `value="立即找回"`) {
		t.Errorf("empty page must default the find-pass submit button:\n%s", got)
	}
	if !strings.Contains(got, `alt="单击刷新"`) {
		t.Errorf("empty page must default the captcha alt:\n%s", got)
	}
	if strings.Contains(got, "reg_to") || strings.Contains(got, "verify_reg") {
		t.Errorf("empty page must omit msg_channel and verify blocks:\n%s", got)
	}
	assertNoScript(t, "empty reg", got)
	noCanonical(t, got)
}

// TestRenderNoExternalBeacon locks the 差异单列 divergence: the v11
// global_iframe.twig third-party analytics iframe is intentionally not
// reproduced, so the first screen emits no iframe and no external URL.
func TestRenderNoExternalBeacon(t *testing.T) {
	got := render(t, Page{})
	if strings.Contains(strings.ToLower(got), "<iframe") {
		t.Errorf("third-party analytics iframe must not be emitted:\n%s", got)
	}
	if strings.Contains(got, "data-2919") || strings.Contains(got, "cdn.") || strings.Contains(got, "http://") || strings.Contains(got, "https://") {
		t.Errorf("external URL must not be emitted:\n%s", got)
	}
}

// TestFallbackMethods lock the render-side helpers: LangValue defaults to
// zh-Hans, DocTitle derives from title_user_reg (never the mobile title),
// HasMsgChannel/IsPhone/HasVerify reflect reg_config.
func TestFallbackMethods(t *testing.T) {
	if got := (Page{}).LangValue(); got != "zh-Hans" {
		t.Errorf("LangValue() = %q, want zh-Hans", got)
	}
	if got := (Page{Lang: "en"}).LangValue(); got != "en" {
		t.Errorf("LangValue(en) = %q, want en", got)
	}
	if got := (Page{}).LangsEnabled(); got != "zh-Hans" {
		t.Errorf("LangsEnabled() = %q, want zh-Hans", got)
	}
	if got := (Page{Langs: []Lang{{Code: "zh-Hans"}, {Code: "en"}}}).LangsEnabled(); got != "zh-Hans,en" {
		t.Errorf("LangsEnabled() = %q, want zh-Hans,en", got)
	}
	if got := (Page{}).DocTitle(); got != "用户注册 - " {
		t.Errorf("DocTitle() = %q, want 用户注册 - ", got)
	}
	if got := (Page{SiteName: "站点", Texts: map[string]string{"title_user_reg": "T"}}).DocTitle(); got != "T - 站点" {
		t.Errorf("DocTitle() = %q, want T - 站点", got)
	}
	if (Page{}).HasLangSwitch() {
		t.Errorf("HasLangSwitch() with no langs = true, want false")
	}
	if !(Page{Langs: []Lang{{}, {}}}).HasLangSwitch() {
		t.Errorf("HasLangSwitch() with two langs = false, want true")
	}
	if (Page{}).HasMsgChannel() {
		t.Errorf("HasMsgChannel() with empty channel = true, want false")
	}
	if !(Page{RegConfig: RegConfig{MsgChannel: "phone"}}).HasMsgChannel() {
		t.Errorf("HasMsgChannel(phone) = false, want true")
	}
	if !(Page{RegConfig: RegConfig{MsgChannel: "phone"}}).IsPhone() {
		t.Errorf("IsPhone(phone) = false, want true")
	}
	if (Page{RegConfig: RegConfig{MsgChannel: "email"}}).IsPhone() {
		t.Errorf("IsPhone(email) = true, want false")
	}
	if (Page{}).HasVerify() {
		t.Errorf("HasVerify() = true, want false")
	}
	if !(Page{RegConfig: RegConfig{Verify: true}}).HasVerify() {
		t.Errorf("HasVerify(true) = false, want true")
	}
}

// TestTextFunc locks the theme_lang(key, default) fallback: an explicit
// non-empty override wins, an empty/missing key falls back to the default.
func TestTextFunc(t *testing.T) {
	if got := text(nil, "k", "默认"); got != "默认" {
		t.Errorf("text(nil) = %q, want 默认", got)
	}
	if got := text(map[string]string{}, "k", "默认"); got != "默认" {
		t.Errorf("text(empty map) = %q, want 默认", got)
	}
	if got := text(map[string]string{"k": "覆盖"}, "k", "默认"); got != "覆盖" {
		t.Errorf("text(override) = %q, want 覆盖", got)
	}
	if got := text(map[string]string{"k": ""}, "k", "默认"); got != "默认" {
		t.Errorf("text(empty value) = %q, want 默认", got)
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce
// for /user/reg, and proves the model has no canonical field.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:   "默认站",
		Lang:       "zh-Hans",
		InviteCode: "INVITE1",
		InviterUID: 7,
		RegConfig:  RegConfig{MsgChannel: "phone", Verify: true},
		Texts:      map[string]string{"user_zhanghao": "账号"},
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","lang":"zh-Hans","invite_code":"INVITE1","inviter_uid":7,"reg_config":{"msg_channel":"phone","verify":true},"texts":{"user_zhanghao":"账号"}}`
	if string(b) != want {
		t.Errorf("marshal contract mismatch:\n got: %s\nwant: %s", b, want)
	}

	var back Page
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal legal payload: %v", err)
	}
	if !reflect.DeepEqual(back, p) {
		t.Errorf("round-trip mismatch:\n got: %+v\nwant: %+v", back, p)
	}
}

// TestPageJSONContractLangs locks the langs slice shape (code+label) on the wire.
func TestPageJSONContractLangs(t *testing.T) {
	p := Page{
		Langs: []Lang{{Code: "zh-Hans", Label: "简体中文"}, {Code: "en", Label: "English"}},
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"langs":[{"code":"zh-Hans","label":"简体中文"},{"code":"en","label":"English"}]`) {
		t.Errorf("langs wire shape mismatch:\n%s", b)
	}
}

// TestTemplateNames locks the lookup name: ParseFS names the template by its
// base name ("reg.html"), the value the shared renderer must dispatch to once
// the embed glob includes templates/default/html-user-reg-twig/*.
func TestTemplateNames(t *testing.T) {
	if regTmpl.Lookup("reg.html") == nil {
		t.Errorf("Lookup(reg.html) is nil")
	}
}

// TestRenderNoJSURLs locks the no-JS shell: it never emits a javascript: URL
// (v11 uses javascript:; + handlers; the no-JS shell substitutes real hrefs).
func TestRenderNoJSURLs(t *testing.T) {
	got := render(t, Page{})
	if strings.Contains(got, "javascript:") {
		t.Errorf("no-JS shell must not emit javascript: URLs:\n%s", got)
	}
	if !strings.Contains(got, `href="/user/login"`) {
		t.Errorf("switch-to-login real href missing:\n%s", got)
	}
}
