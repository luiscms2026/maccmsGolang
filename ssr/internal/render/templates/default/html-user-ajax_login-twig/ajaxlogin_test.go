package userajaxlogin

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

func fullPage() Page {
	return Page{
		InviteCode:     "AB1234",
		OAuthProviders: []string{"weixin", "qq"},
	}
}

// TestRenderAjaxLoginNoJSFirstScreen locks the fragment shape: a standalone
// popup fragment (no <!DOCTYPE html>, no <html>/<head>/<body>), wrapped in the
// v11 #mac-ajax-auth-root container, with no <script> dependency.
func TestRenderAjaxLoginNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if strings.Contains(strings.ToLower(got), "<!doctype") {
		t.Errorf("ajax_login is a fragment, must not emit a document doctype:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<html") || strings.Contains(strings.ToLower(got), "<head") || strings.Contains(strings.ToLower(got), "<body") {
		t.Errorf("ajax_login is a fragment, must not emit html/head/body tags:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	if !strings.Contains(got, `<div id="mac-ajax-auth-root" class="auth-ui auth-ui-popup">`) {
		t.Errorf("v11 #mac-ajax-auth-root container missing:\n%s", got)
	}
	if !strings.Contains(got, `<form class="mac_login_form auth-panel auth-panel-login" method="post" id="fm-login" action="">`) {
		t.Errorf("v11 fm-login form missing:\n%s", got)
	}
}

// TestRenderAjaxLoginFormFields locks the v11 form field markup: the account
// and password inputs (ids/names/classes/placeholders/autocomplete), the
// collapsed invite-code row, the 忘记密码 link, the hidden error tip and the
// inert 登录 / 注册 submit button.
func TestRenderAjaxLoginFormFields(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<span data-lang="user_zhanghao">账号</span>`,
		`<input type="text" name="user_name" id="ajax_user_name" class="mac_u_name reg-control" placeholder="输入手机号或登录账号" data-placeholder="user_place_zh" autocomplete="username">`,
		`<span data-lang="mall_card_pwd">密码</span>`,
		`<input type="password" name="user_pwd" id="ajax_user_pwd" class="mac_u_pwd reg-control" placeholder="输入您的登录密码" data-placeholder="user_place_mm" autocomplete="current-password">`,
		`<span class="auth-pwd-eye" data-target="#ajax_user_pwd" role="button" tabindex="0" aria-label="显示或隐藏密码" data-aria-label="auth_pwd_toggle_aria"></span>`,
		`<div class="auth-invite-collapsible">`,
		`<button type="button" class="auth-invite-toggle js-auth-invite-toggle" aria-expanded="false">`,
		`<div class="auth-invite-panel no-show">`,
		`<input type="text" class="reg-control" id="ajax_invite_code" name="invite_code" placeholder="请输入邀请码（可选）" data-placeholder="user_place_invite_code_optional" value="AB1234" autocomplete="off">`,
		`<img class="auth-invite-toggle__chev-img" src="/theme/default/images/filter-toggle-collapse.png" alt="" width="18" height="18" decoding="async">`,
		`<a data-lang="user_wjmm2" class="auth-forgot-link" href="/user/findpass">忘记密码?</a>`,
		`<p class="error-tip" id="error_tip_ajax_login" hidden></p>`,
		`<input type="button" id="btn_ajax_login" class="login_form_submit btn-brand btn-sub auth-page-btn is-active" data-value="btn_login_or_register" value="登录 / 注册">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form field markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderAjaxLoginInviteCode locks the server-resolved invite code: it is
// rendered into the input value escaped, and an empty code still emits value="".
func TestRenderAjaxLoginInviteCode(t *testing.T) {
	got := render(t, Page{InviteCode: `A"B&C<D>E`})
	if !strings.Contains(got, `value="A&#34;B&amp;C&lt;D&gt;E"`) {
		t.Errorf("invite code value not attribute-escaped:\n%s", got)
	}

	empty := render(t, Page{})
	if !strings.Contains(empty, `id="ajax_invite_code" name="invite_code" placeholder="请输入邀请码（可选）" data-placeholder="user_place_invite_code_optional" value="" autocomplete="off"`) {
		t.Errorf("empty invite code must still emit value=\"\":\n%s", empty)
	}
}

// TestRenderAjaxLoginOAuth locks the v11 third-party login block: weixin before
// qq, each with its fixed class/href/data-oauth-provider/aria-label/icon, and
// the literal iconfont entities preserved (not escaped).
func TestRenderAjaxLoginOAuth(t *testing.T) {
	got := render(t, fullPage())

	if !strings.Contains(got, `<div class="reg-ts">`) {
		t.Errorf("oauth block wrapper missing:\n%s", got)
	}
	if !strings.Contains(got, `<h5 data-lang="user_bdfsdl">您还可以用以下方式登录</h5>`) {
		t.Errorf("oauth heading missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="reg-wx" href="/api/oauth/weixin/authorize" data-oauth-provider="weixin" aria-label="微信登录" data-aria-label="ui_d1f56abd6f"><i class="iconfont lishi">&#xe639;</i></a>`) {
		t.Errorf("weixin provider markup missing:\n%s", got)
	}
	if !strings.Contains(got, `<a class="reg-qq" href="/api/oauth/qq/authorize" data-oauth-provider="qq" aria-label="QQ 登录" data-aria-label="ui_9b31c71a80"><i class="iconfont yonghu">&#xe637;</i></a>`) {
		t.Errorf("qq provider markup missing:\n%s", got)
	}

	wxIdx := strings.Index(got, `class="reg-wx"`)
	qqIdx := strings.Index(got, `class="reg-qq"`)
	if wxIdx < 0 || qqIdx < 0 || wxIdx >= qqIdx {
		t.Errorf("provider order must be weixin before qq (wx=%d qq=%d):\n%s", wxIdx, qqIdx, got)
	}
}

// TestRenderAjaxLoginOAuthEmpty locks the empty state: no enabled provider omits
// the whole 第三方登录 block.
func TestRenderAjaxLoginOAuthEmpty(t *testing.T) {
	got := render(t, Page{})

	if strings.Contains(got, `class="reg-ts"`) || strings.Contains(got, "您还可以用以下方式登录") {
		t.Errorf("oauth block must be omitted when no provider is enabled:\n%s", got)
	}
}

// TestRenderAjaxLoginOAuthUnknownSkipped locks the v11 provider whitelist: an
// unknown provider value does not emit a list item, while the block still
// renders because the provider list itself is non-empty (v11
// `oauth_providers is not empty`).
func TestRenderAjaxLoginOAuthUnknownSkipped(t *testing.T) {
	got := render(t, Page{OAuthProviders: []string{"unknown", "weixin"}})

	if !strings.Contains(got, `<div class="reg-ts">`) {
		t.Errorf("block must render when the provider list is non-empty:\n%s", got)
	}
	if strings.Contains(got, `data-oauth-provider="unknown"`) {
		t.Errorf("unknown provider must not render a link:\n%s", got)
	}
	if !strings.Contains(got, `data-oauth-provider="weixin"`) {
		t.Errorf("known provider must still render:\n%s", got)
	}
}

// TestRenderAjaxLoginEscaping locks the escaping contract: the invite code is
// escaped in attribute context, no raw markup surfaces, and no javascript: URL
// is emitted anywhere.
func TestRenderAjaxLoginEscaping(t *testing.T) {
	got := render(t, Page{InviteCode: `<script>alert("x")</script>`, OAuthProviders: []string{"weixin"}})

	if strings.Contains(got, `<script>alert`) {
		t.Errorf("raw markup in invite code was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("escaped invite code missing:\n%s", got)
	}
}

// TestRenderAjaxLoginTemplateName locks the lookup name: ParseFS names the
// template by its base name ("ajaxlogin.html"), the name the internal page API
// must dispatch to.
func TestRenderAjaxLoginTemplateName(t *testing.T) {
	if templates.Name() != "ajaxlogin.html" {
		t.Errorf("template base name = %q, want %q", templates.Name(), "ajaxlogin.html")
	}
	if templates.Lookup("ajaxlogin.html") == nil {
		t.Errorf("Lookup(%q) is nil", "ajaxlogin.html")
	}
}

// TestPageHelpers locks the derived helpers.
func TestPageHelpers(t *testing.T) {
	if !(Page{OAuthProviders: []string{"weixin"}}).HasOAuth() {
		t.Errorf("HasOAuth() = false for a non-empty provider list")
	}
	if (Page{}).HasOAuth() {
		t.Errorf("HasOAuth() = true for an empty provider list")
	}
	if (Page{OAuthProviders: nil}).HasOAuth() {
		t.Errorf("HasOAuth() = true for a nil provider list")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := Page{
		InviteCode:     "AB1234",
		OAuthProviders: []string{"weixin", "qq"},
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
