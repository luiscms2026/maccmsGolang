package userbind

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

// TestRenderEmailFormNoJSFirstScreen asserts the default email bind form is a
// standalone, JS-free first screen: the document shell, the bind form fields,
// the v11 data attributes and the no-canonical guarantee (G08).
func TestRenderEmailFormNoJSFirstScreen(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})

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

	if !strings.Contains(got, `<title>绑定邮箱 - 噜噜视频</title>`) {
		t.Errorf("resolved document title missing:\n%s", got)
	}
	if !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("document lang missing:\n%s", got)
	}

	for _, want := range []string{
		`class="mine-shell-header" data-mine-compact-bar`,
		`href="/user/info"`,
		`aria-label="返回上一层"`,
		"绑定邮箱",
		`data-k-theme-toggle`,
		"请填写需要绑定的账号并完成验证。",
		`id="userBindRoot"`,
		`data-url-bindmsg="/api/user/bind/send-code"`,
		`data-url-bind="/api/user/bind"`,
		`data-url-info="/user/info"`,
		`data-readonly="0"`,
		`data-k-bind-root`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("bind shell %q missing:\n%s", want, got)
		}
	}

	for _, want := range []string{
		`<form id="fm" class="k-form" method="post" action="" data-k-bind-form>`,
		`<input type="hidden" name="ac" value="email">`,
		`<input type="text" name="to" autocomplete="off"`,
		`placeholder="请输入邮箱"`,
		`<button type="button" class="k-btn k-btn--ghost" id="btn_bind_send" data-k-bind-send>获取验证码</button>`,
		`<input type="text" name="code" autocomplete="one-time-code" placeholder="请输入验证码">`,
		`<input type="password" name="user_pwd" autocomplete="current-password" placeholder="请输入当前密码">`,
		`<button type="button" class="k-btn k-btn--primary" id="btn_submit" data-k-bind-submit>确认绑定</button>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("bind form %q missing:\n%s", want, got)
		}
	}
}

// TestRenderPhoneForm asserts the phone channel renders the phone labels,
// placeholder, hidden ac value and document title.
func TestRenderPhoneForm(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频", Ac: "phone"})

	if !strings.Contains(got, `<title>绑定手机 - 噜噜视频</title>`) {
		t.Errorf("phone document title missing:\n%s", got)
	}
	for _, want := range []string{
		`<input type="hidden" name="ac" value="phone">`,
		`<label class="k-form__label">手机</label>`,
		`placeholder="请输入手机号码"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("phone form %q missing:\n%s", want, got)
		}
	}
	if strings.Contains(got, "绑定邮箱") || strings.Contains(got, "请输入邮箱") {
		t.Errorf("phone channel leaked email copy:\n%s", got)
	}
}

// TestRenderReadonlyBranch asserts the already-bound branch: the notice, the
// read-only bound value and the back link, with no form fields.
func TestRenderReadonlyBranch(t *testing.T) {
	got := render(t, Page{
		SiteName:     "噜噜视频",
		Ac:           "email",
		BindReadonly: true,
		Email:        "member@example.com",
	})

	if !strings.Contains(got, `data-readonly="1"`) {
		t.Errorf("readonly flag missing:\n%s", got)
	}
	for _, want := range []string{
		"当前账号已绑定邮箱。如需更换，请先解绑。",
		`<input type="text" readonly value="member@example.com">`,
		`<a class="k-btn k-btn--primary" href="/user/info">返回我的资料</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("readonly branch %q missing:\n%s", want, got)
		}
	}
	// The readonly branch must not render the bind form.
	for _, absent := range []string{"name=\"to\"", "name=\"code\"", "name=\"user_pwd\"", "确认绑定"} {
		if strings.Contains(got, absent) {
			t.Errorf("readonly branch leaked form field %q:\n%s", absent, got)
		}
	}
}

// TestRenderReadonlyPhoneBranch asserts the phone read-only branch echoes the
// phone value and the phone-specific notice.
func TestRenderReadonlyPhoneBranch(t *testing.T) {
	got := render(t, Page{
		SiteName:     "噜噜视频",
		Ac:           "phone",
		BindReadonly: true,
		Phone:        "13800138000",
	})

	if !strings.Contains(got, "当前账号已绑定手机。如需更换，请先解绑。") {
		t.Errorf("phone already-bound notice missing:\n%s", got)
	}
	if !strings.Contains(got, `<input type="text" readonly value="13800138000">`) {
		t.Errorf("phone read-only value missing:\n%s", got)
	}
	if strings.Contains(got, "当前账号已绑定邮箱") {
		t.Errorf("phone readonly branch leaked email copy:\n%s", got)
	}
}

// TestEscaping asserts member/site-controlled strings are escaped contextually
// and cannot inject markup or scripts.
func TestEscaping(t *testing.T) {
	got := render(t, Page{
		SiteName:     `噜噜<script>alert(1)</script>视频`,
		Phone:        `138<script>alert(2)</script>`,
		Email:        `a&b"c"@example.com`,
		Ac:           "phone",
		BindReadonly: true,
	})

	if strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("content injected a script tag:\n%s", got)
	}
	if !strings.Contains(got, "噜噜&lt;script&gt;alert(1)&lt;/script&gt;视频") {
		t.Errorf("escaped site name missing from <title>:\n%s", got)
	}
	if !strings.Contains(got, `value="138&lt;script&gt;alert(2)&lt;/script&gt;"`) {
		t.Errorf("escaped phone value missing:\n%s", got)
	}

	// The email is only rendered in the readonly branch of the email channel;
	// exercise it separately.
	emailGot := render(t, Page{SiteName: "噜噜视频", Ac: "email", BindReadonly: true, Email: `a&b"c"@example.com`})
	if !strings.Contains(emailGot, `value="a&amp;b&#34;c&#34;@example.com"`) {
		t.Errorf("escaped email value missing:\n%s", emailGot)
	}
}

// TestDefaultEmailChannel asserts an empty Ac renders the email channel, like
// v11's `(ac|default('email'))`.
func TestDefaultEmailChannel(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if !strings.Contains(got, `<input type="hidden" name="ac" value="email">`) {
		t.Errorf("default channel must be email:\n%s", got)
	}
	if !strings.Contains(got, `<title>绑定邮箱 - 噜噜视频</title>`) {
		t.Errorf("default email title missing:\n%s", got)
	}
}

// TestDocTitleFallback locks the document-title composition: an explicit Title
// wins, otherwise "{PageTitle} - {SiteName}".
func TestDocTitleFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Page
		want string
	}{
		{"email-composed", Page{SiteName: "噜噜视频"}, "绑定邮箱 - 噜噜视频"},
		{"phone-composed", Page{SiteName: "噜噜视频", Ac: "phone"}, "绑定手机 - 噜噜视频"},
		{"explicit-title", Page{SiteName: "噜噜视频", Title: "显式标题"}, "显式标题"},
		{"no-site", Page{}, "绑定邮箱"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.p.DocTitle(); got != c.want {
				t.Errorf("DocTitle() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLangFallback locks the <html lang> default and explicit override.
func TestLangFallback(t *testing.T) {
	if got := render(t, Page{SiteName: "噜噜视频"}); !strings.Contains(got, `<html lang="zh-Hans">`) {
		t.Errorf("default lang missing:\n%s", got)
	}
	if got := render(t, Page{SiteName: "Lulu", Lang: "en"}); !strings.Contains(got, `<html lang="en">`) {
		t.Errorf("explicit lang missing:\n%s", got)
	}
}

// TestDescriptionOmitted asserts no description meta is emitted when empty.
func TestDescriptionOmitted(t *testing.T) {
	got := render(t, Page{SiteName: "噜噜视频"})
	if strings.Contains(got, `name="description"`) {
		t.Errorf("description meta must be absent when empty:\n%s", got)
	}
	if got := render(t, Page{SiteName: "噜噜视频", Description: "合成描述"}); !strings.Contains(got, `<meta name="description" content="合成描述">`) {
		t.Errorf("explicit description missing:\n%s", got)
	}
}

// TestNoCanonicalAcrossBranches asserts every render branch is structurally
// unable to emit a canonical link (G08).
func TestNoCanonicalAcrossBranches(t *testing.T) {
	renders := map[string]string{
		"email-form":     render(t, Page{SiteName: "噜噜视频"}),
		"phone-form":     render(t, Page{SiteName: "噜噜视频", Ac: "phone"}),
		"email-readonly": render(t, Page{SiteName: "噜噜视频", BindReadonly: true, Email: "a@b.com"}),
		"phone-readonly": render(t, Page{SiteName: "噜噜视频", Ac: "phone", BindReadonly: true, Phone: "13800138000"}),
	}
	for name, got := range renders {
		if strings.Contains(got, "canonical") {
			t.Errorf("%s emitted a canonical reference:\n%s", name, got)
		}
	}
}

// TestPageJSONContract locks the wire shape the internal page API must produce:
// field names and lossless round-trip.
func TestPageJSONContract(t *testing.T) {
	p := Page{
		SiteName:     "噜噜视频",
		Title:        "绑定邮箱 - 噜噜视频",
		Description:  "示例描述",
		Lang:         "zh-Hans",
		Ac:           "email",
		BindReadonly: true,
		Phone:        "",
		Email:        "member@example.com",
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"site_name":"噜噜视频"`,
		`"title":"绑定邮箱 - 噜噜视频"`,
		`"description":"示例描述"`,
		`"lang":"zh-Hans"`,
		`"ac":"email"`,
		`"bind_readonly":true`,
		`"email":"member@example.com"`,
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
// includes templates/lulu/html-user-bind-twig/*.
func TestTemplateName(t *testing.T) {
	if bindTmpl.Lookup("bind.html") == nil {
		t.Errorf("Lookup(bind.html) is nil")
	}
}
