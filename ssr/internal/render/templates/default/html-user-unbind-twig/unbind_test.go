package userunbind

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

func fullPage() Page {
	return Page{
		SiteName: "默认站",
		Title:    "解绑账号 - 默认站",
		Lang:     "zh-Hans",
		Nav:      []page.Item{{Title: "我的资料", URL: "/user/info"}},
		AC:       "phone",
		Phone:    "13800000000",
		Email:    "demo@example.test",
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

// TestRenderNoJSFirstScreen locks the page shell: a standalone HTML document
// (not a fragment) with the v11 body class, no <script> dependency and no
// canonical.
func TestRenderNoJSFirstScreen(t *testing.T) {
	got := render(t, fullPage())

	if !strings.HasPrefix(got, "<!DOCTYPE html>") {
		t.Errorf("output is not a standalone HTML document:\n%s", got)
	}
	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("first screen must not depend on JavaScript:\n%s", got)
	}
	noCanonical(t, got)

	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default document lang missing:\n%s", got)
	}
	if !strings.Contains(got, `<title>解绑账号 - 默认站</title>`) {
		t.Errorf("resolved title missing:\n%s", got)
	}
	if !strings.Contains(got, `<body class="user-info-page-wrap user-bind-page-wrap">`) {
		t.Errorf("v11 body_attrs class missing:\n%s", got)
	}
	if !strings.Contains(got, `class="member-wrap member-wrap-bg"`) {
		t.Errorf("member shell wrapper missing:\n%s", got)
	}
}

// TestRenderPhoneBranch locks the 手机 branch (v11 `ac == 'phone'`): the
// mobile/desktop headings, the hidden `ac=phone`, the readonly contact input
// value from Phone, and the data-lang `user_phone` key.
func TestRenderPhoneBranch(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<span data-lang="user_unbound">解绑</span>`,
		`<span data-lang="user_phone">手机</span>`,
		`<h2 class="bind-page-title-pc">`,
		`<input type="hidden" name="ac" value="phone">`,
		`<input type="text" class="member-input wt-input" readonly="readonly" aria-readonly="true" value="13800000000">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("phone branch markup missing:\n  want: %s\n%s", want, got)
		}
	}
	// The email value must not leak into the phone branch.
	if strings.Contains(got, "demo@example.test") {
		t.Errorf("phone branch must not render the email value:\n%s", got)
	}
}

// TestRenderEmailDefault locks the 邮箱 branch for the default/empty AC and for
// an unknown AC value (v11 coerces everything except "phone" to "email").
func TestRenderEmailDefault(t *testing.T) {
	for _, ac := range []string{"", "email", "garbage"} {
		got := render(t, Page{
			SiteName: "默认站", Title: "解绑账号 - 默认站",
			AC: ac, Phone: "13800000000", Email: "demo@example.test",
		})

		for _, want := range []string{
			`<span data-lang="user_place_email1">邮箱</span>`,
			`<input type="hidden" name="ac" value="email">`,
			`<input type="text" class="member-input wt-input" readonly="readonly" aria-readonly="true" value="demo@example.test">`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("email branch (ac=%q) markup missing:\n  want: %s\n%s", ac, want, got)
			}
		}
		if strings.Contains(got, "13800000000") {
			t.Errorf("email branch (ac=%q) must not render the phone value:\n%s", ac, got)
		}
		if strings.Contains(got, `data-lang="user_phone"`) {
			t.Errorf("email branch (ac=%q) must not emit user_phone data-lang:\n%s", ac, got)
		}
	}
}

// TestRenderEmptyContact locks the empty state: an empty bound contact still
// emits value="" on the readonly input.
func TestRenderEmptyContact(t *testing.T) {
	got := render(t, Page{SiteName: "默认站", AC: "phone"})
	if !strings.Contains(got, `<input type="text" class="member-input wt-input" readonly="readonly" aria-readonly="true" value="">`) {
		t.Errorf("empty contact must still emit value=\"\":\n%s", got)
	}
}

// TestRenderFormHooks locks the v11 card data hooks, form attributes, the
// description line, the password field and the inert submit button.
func TestRenderFormHooks(t *testing.T) {
	got := render(t, fullPage())

	for _, want := range []string{
		`<div class="cur bind-page-card" id="userUnbindRoot"`,
		`data-url-unbind="/api/user/unbind"`,
		`data-url-bindmsg="/api/user/bind/send-code"`,
		`data-url-info="/user/info"`,
		`<p data-lang="ui_6725aff8e1" class="bind-page-desc">解绑后该渠道将不再用于登录与找回，请输入当前密码确认</p>`,
		`<form id="fm" name="fm" method="post" action="">`,
		`<span class="xiang" data-lang="user_current_pwd">当前密码</span>`,
		`<input type="password" name="user_pwd" class="member-input" autocomplete="current-password" placeholder="请输入当前密码" data-placeholder="user_place_current_pwd" value="">`,
		`<input type="button" id="btn_submit" class="search-button" data-value="user_confirm_unbind" value="确认解绑">`,
		`<a href="/user/index" class="btn-left"><i class="iconfont ico-right">&#xe625;</i></a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("form hook markup missing:\n  want: %s\n%s", want, got)
		}
	}
}

// TestRenderNavAndLogout locks the simplified member shell: the left-nav items
// and the logout link are rendered, escaped, and no javascript: URL is emitted.
func TestRenderNavAndLogout(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Nav: []page.Item{
			{Title: "我的资料", URL: "/user/info"},
			{Title: "危险协议", URL: "javascript:alert(1)"},
		},
	})

	if !strings.Contains(got, `<ul class="show-pc">`) {
		t.Errorf("desktop left-nav missing:\n%s", got)
	}
	if !strings.Contains(got, `<li><a href="/user/info">我的资料</a></li>`) {
		t.Errorf("nav item missing:\n%s", got)
	}
	if !strings.Contains(got, `<li class="logout-item"><a class="logout-link" href="/user/logout">退出账号</a></li>`) {
		t.Errorf("logout link missing:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe nav URL emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe nav URL not neutralized:\n%s", got)
	}
}

// TestRenderEscaping locks the escaping contract: the contact value is escaped
// in attribute context, no raw markup surfaces, and no javascript: URL is
// emitted anywhere.
func TestRenderEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName: "默认站",
		Title:    `合成 <解绑> "标题" & 详情`,
		AC:       "phone",
		Phone:    `A"B&C<D>E`,
	})

	if !strings.Contains(got, "<title>合成 &lt;解绑&gt; &#34;标题&#34; &amp; 详情</title>") {
		t.Errorf("escaped title missing:\n%s", got)
	}
	if !strings.Contains(got, `value="A&#34;B&amp;C&lt;D&gt;E"`) {
		t.Errorf("contact value not attribute-escaped:\n%s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("raw markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: URL must never be emitted:\n%s", got)
	}
}

// TestRenderTemplateName locks the lookup name: ParseFS names the template by
// its base name ("unbind.html"), the value the internal page API must
// dispatch to.
func TestRenderTemplateName(t *testing.T) {
	if templates.Name() != "unbind.html" {
		t.Errorf("template base name = %q, want %q", templates.Name(), "unbind.html")
	}
	if templates.Lookup("unbind.html") == nil {
		t.Errorf("Lookup(%q) is nil", "unbind.html")
	}
}

// TestPageHelpers locks the derived helpers.
func TestPageHelpers(t *testing.T) {
	if !(Page{AC: "phone"}).IsPhone() {
		t.Errorf("IsPhone() = false for ac=phone")
	}
	if (Page{}).IsPhone() {
		t.Errorf("IsPhone() = true for empty ac (default email)")
	}
	if (Page{AC: "email"}).IsPhone() {
		t.Errorf("IsPhone() = true for ac=email")
	}
	if (Page{AC: "Phone"}).IsPhone() {
		t.Errorf("IsPhone() = true for ac=Phone (case-sensitive, v11 literal)")
	}
}

// TestPageJSONRoundTripContract locks the render-side typed model shape the
// internal page API adapter must populate, and that it round trips losslessly
// with no canonical field.
func TestPageJSONRoundTripContract(t *testing.T) {
	p := fullPage()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "canonical") {
		t.Errorf("Page must not expose a canonical field: %s", b)
	}
	want := `{"site_name":"默认站","title":"解绑账号 - 默认站","lang":"zh-Hans","nav":[{"title":"我的资料","url":"/user/info"}],"ac":"phone","phone":"13800000000","email":"demo@example.test"}`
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
