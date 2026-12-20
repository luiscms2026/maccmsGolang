package userbindpanel

import (
	"bytes"
	"strings"
	"testing"
)

// helpers ---------------------------------------------------------------------

func renderCfg(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	return renderCfg(t, cfg)
}

// schema / metadata -----------------------------------------------------------

func TestSchemaEmpty(t *testing.T) {
	if s := Schema(); len(s) != 0 {
		t.Fatalf("Schema() = %v, want empty (component.json props = {})", s)
	}
	p := DefaultProps()
	if p != (Props{}) {
		t.Fatalf("DefaultProps() = %+v, want empty Props", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if got := p.Normalize(); got != p {
		t.Fatalf("Normalize() = %+v, want identity", got)
	}
}

func TestComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_bind_panel" {
		t.Fatalf("ID = %q, want user_bind_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_bind_panel" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" {
		t.Fatalf("category/kind = %q/%q, want member/member", m.Category, m.Kind)
	}
	if m.Palette {
		t.Fatalf("palette = true, want false")
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if m.Assets["css"] != "style.css" || m.Assets["js"] != "script.js" {
		t.Fatalf("assets = %v, want style.css/script.js", m.Assets)
	}
	if len(m.PageTypes) != 1 || m.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.PageTypes)
	}
	if len(m.Requires) != 0 {
		t.Fatalf("requires = %v, want empty", m.Requires)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0", len(m.Props))
	}
}

// helpers unit -----------------------------------------------------------------

func TestNormalizeAC(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "email"},
		{"email", "email"},
		{"phone", "phone"},
		// Non-empty, non-phone values are kept verbatim by the template
		// (`ac|default('email')`), then take the email branch.
		{"wechat", "wechat"},
	}
	for _, c := range cases {
		if got := normalizeAC(c.in); got != c.want {
			t.Errorf("normalizeAC(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestChannelOff(t *testing.T) {
	cases := []struct {
		name    string
		ac      string
		ch      Channels
		wantOff bool
	}{
		{"email off", "email", Channels{Email: false, Phone: true}, true},
		{"email on", "email", Channels{Email: true, Phone: false}, false},
		{"phone off", "phone", Channels{Email: true, Phone: false}, true},
		{"phone on", "phone", Channels{Email: false, Phone: true}, false},
		{"default both off email", "email", Channels{}, true},
		{"default both off phone", "phone", Channels{}, true},
		{"non-phone uses email channel off", "wechat", Channels{Email: false, Phone: true}, true},
		{"non-phone uses email channel on", "wechat", Channels{Email: true, Phone: false}, false},
	}
	for _, c := range cases {
		if got := channelOff(c.ac, c.ch); got != c.wantOff {
			t.Errorf("channelOff(%q, %+v) = %v, want %v", c.ac, c.ch, got, c.wantOff)
		}
	}
}

func TestDefaultURL(t *testing.T) {
	if got := DefaultURL("user/info"); got != "/user/info" {
		t.Errorf("DefaultURL(user/info) = %q, want /user/info", got)
	}
	if got := DefaultURL("/user/bind"); got != "/user/bind" {
		t.Errorf("DefaultURL(/user/bind) = %q, want /user/bind", got)
	}
	if got := DefaultURL("user/bind/"); got != "/user/bind" {
		t.Errorf("DefaultURL(user/bind/) = %q, want /user/bind", got)
	}
}

// render: form (positive) -------------------------------------------------------

func TestRenderFormEmailDefault(t *testing.T) {
	out := render(t, Config{Channels: Channels{Email: true}})
	for _, want := range []string{
		`<header class="member-card__head">`,
		`data-lang="user_zhbd">账号绑定</h2>`,
		`class="bind-page-card" data-component="user_bind_panel" id="userBindRoot"`,
		`data-url-info="/user/info"`,
		`data-readonly="0"`,
		`data-lang="user_bind_intro">请填写需要绑定的账号并完成验证</p>`,
		`<form class="member-form member-form--bind" id="fm" method="post" action="/user/bind">`,
		`<input type="hidden" name="ac" value="email">`,
		`name="to" autocomplete="off" placeholder="请输入邮箱" data-lang-placeholder="user_place_email">`,
		`<button type="button" class="bind-send" id="btn_bind_send" data-lang="string_login_yzm">获取验证码</button>`,
		`<input type="text" name="code" placeholder="请输入您的验证码" data-placeholder="user_place_yanzm" autocomplete="one-time-code">`,
		`<input type="password" name="user_pwd" placeholder="请输入当前密码" data-placeholder="user_place_current_pwd" autocomplete="current-password">`,
		`<button type="button" id="btn_submit" class="member-form__submit" data-lang="confirm_binding">确认绑定</button>`,
		`<span class="member-form__label"><span data-lang="user_place_email1">邮箱</span></span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("email form output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderFormPhone(t *testing.T) {
	out := render(t, Config{AC: "phone", Channels: Channels{Phone: true}})
	for _, want := range []string{
		`<input type="hidden" name="ac" value="phone">`,
		`name="to" autocomplete="off" placeholder="请输入手机号码" data-lang-placeholder="user_place_shouji">`,
		`<span class="member-form__label"><span data-lang="user_phone">手机</span></span>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("phone form output missing %q:\n%s", want, out)
		}
	}
	// The email placeholder must not appear.
	if strings.Contains(out, "user_place_email") {
		t.Errorf("phone form must not render the email placeholder:\n%s", out)
	}
}

func TestRenderFormCSRFToken(t *testing.T) {
	out := render(t, Config{Channels: Channels{Email: true}, CSRFToken: "tok123"})
	if !strings.Contains(out, `<input type="hidden" name="__token__" value="tok123">`) {
		t.Errorf("csrf hidden field missing:\n%s", out)
	}
}

func TestRenderCustomURLResolver(t *testing.T) {
	out := render(t, Config{
		Channels: Channels{Email: true},
		Resolvers: &Resolvers{URL: func(model string) string {
			return "https://cdn.example/x/" + model
		}},
	})
	if !strings.Contains(out, `data-url-info="https://cdn.example/x/user/info"`) {
		t.Errorf("custom data-url-info not honored:\n%s", out)
	}
	if !strings.Contains(out, `action="https://cdn.example/x/user/bind"`) {
		t.Errorf("custom form action not honored:\n%s", out)
	}
}

// render: readonly (positive) ---------------------------------------------------

func TestRenderReadonlyEmail(t *testing.T) {
	out := render(t, Config{
		AC:           "email",
		Channels:     Channels{Email: true},
		BindReadonly: true,
		User:         User{Email: "a@b.com"},
	})
	for _, want := range []string{
		`data-readonly="1"`,
		`data-lang="user_bind_already_email">当前账号已绑定邮箱。如需更换，请先在「我的资料」中解绑后再绑定新邮箱。</span>`,
		`class="bind-readonly-row__label"><span data-lang="user_place_email1">邮箱</span></span>`,
		`<input type="text" class="member-form__static" readonly aria-readonly="true" value="a@b.com">`,
		`href="/user/info" class="member-form__submit bind-back-btn" data-lang="user_bind_go_info">返回我的资料</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("readonly email output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<form") || strings.Contains(out, "btn_bind_send") {
		t.Errorf("readonly branch must not render the form:\n%s", out)
	}
}

func TestRenderReadonlyPhone(t *testing.T) {
	out := render(t, Config{
		AC:           "phone",
		Channels:     Channels{Phone: true},
		BindReadonly: true,
		User:         User{Phone: "13800000000"},
	})
	for _, want := range []string{
		`data-lang="user_bind_already_phone">当前账号已绑定手机。如需更换，请先在「我的资料」中解绑后再绑定新手机号。</span>`,
		`class="bind-readonly-row__label"><span data-lang="user_phone">手机</span></span>`,
		`<input type="text" class="member-form__static" readonly aria-readonly="true" value="13800000000">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("readonly phone output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "user_bind_already_email") {
		t.Errorf("readonly phone must not render the email tip:\n%s", out)
	}
}

// render: channel off (positive) -------------------------------------------------

func TestRenderChannelOffEmail(t *testing.T) {
	out := render(t, Config{AC: "email", Channels: Channels{Email: false, Phone: true}})
	if !strings.Contains(out, `data-lang="user_bind_channel_off">该验证方式暂未开放</p>`) {
		t.Errorf("channel-off message missing:\n%s", out)
	}
	if strings.Contains(out, "<form") || strings.Contains(out, "bind-readonly-row") {
		t.Errorf("channel-off branch must render only the message:\n%s", out)
	}
}

func TestRenderChannelOffPhone(t *testing.T) {
	out := render(t, Config{AC: "phone", Channels: Channels{Email: true, Phone: false}})
	if !strings.Contains(out, `data-lang="user_bind_channel_off">该验证方式暂未开放</p>`) {
		t.Errorf("channel-off message missing:\n%s", out)
	}
}

// channel off takes precedence over readonly (Twig if/elseif).
func TestRenderChannelOffPrecedesReadonly(t *testing.T) {
	out := render(t, Config{
		AC:           "email",
		Channels:     Channels{Email: false},
		BindReadonly: true,
		User:         User{Email: "a@b.com"},
	})
	if !strings.Contains(out, "user_bind_channel_off") {
		t.Errorf("channel-off must win over readonly:\n%s", out)
	}
	if strings.Contains(out, "bind-readonly-row") {
		t.Errorf("readonly branch must not render when channel is off:\n%s", out)
	}
}

// render: escaping (negative) -----------------------------------------------------

func TestRenderEscapesHostileData(t *testing.T) {
	hostileEmail := `"><script>alert(1)</script>`
	hostileCSRF := `"><img src=x onerror=alert(2)>`
	hostileAC := `<script>alert(3)</script>`
	out := render(t, Config{
		AC:           hostileAC,
		Channels:     Channels{Email: true},
		BindReadonly: true,
		User:         User{Email: hostileEmail},
		CSRFToken:    hostileCSRF,
	})
	for _, hostile := range []string{hostileEmail, hostileCSRF, hostileAC} {
		if strings.Contains(out, hostile) {
			t.Errorf("hostile payload not escaped: %q:\n%s", hostile, out)
		}
	}
	if strings.Contains(out, "<script>") {
		t.Errorf("hostile data must not inject markup:\n%s", out)
	}
}

func TestRenderEscapesURLScheme(t *testing.T) {
	hostile := `javascript:alert(1)`
	out := render(t, Config{
		Channels: Channels{Email: true},
		Resolvers: &Resolvers{URL: func(model string) string {
			return hostile
		}},
	})
	if strings.Contains(out, `href="javascript:`) || strings.Contains(out, `action="javascript:`) {
		t.Errorf("unsafe URL scheme not neutralized:\n%s", out)
	}
}

// render: negative ----------------------------------------------------------------

func TestRenderNoFormWhenReadonly(t *testing.T) {
	out := render(t, Config{AC: "email", Channels: Channels{Email: true}, BindReadonly: true})
	if strings.Contains(out, "<form") {
		t.Errorf("readonly must not render a form:\n%s", out)
	}
	if strings.Contains(out, "btn_submit") || strings.Contains(out, "btn_bind_send") {
		t.Errorf("readonly must not render bind buttons:\n%s", out)
	}
}

func TestRenderNoReadonlyWhenForm(t *testing.T) {
	out := render(t, Config{AC: "email", Channels: Channels{Email: true}})
	if strings.Contains(out, "bind-readonly-row") {
		t.Errorf("form branch must not render the readonly row:\n%s", out)
	}
	if strings.Contains(out, "user_bind_already_") {
		t.Errorf("form branch must not render the already-bound tip:\n%s", out)
	}
}

func TestRenderAlwaysHasShell(t *testing.T) {
	// Every branch still renders the header + wrapper with the data contract.
	for _, cfg := range []Config{
		{Channels: Channels{Email: true}},                     // form
		{Channels: Channels{Email: true}, BindReadonly: true}, // readonly
		{AC: "phone", Channels: Channels{Phone: false}},       // channel off
	} {
		out := render(t, cfg)
		if !strings.Contains(out, `data-component="user_bind_panel"`) ||
			!strings.Contains(out, `id="userBindRoot"`) {
			t.Errorf("shell missing for cfg %+v:\n%s", cfg, out)
		}
	}
}

func TestRenderDeterministic(t *testing.T) {
	cfg := Config{AC: "phone", Channels: Channels{Phone: true}, CSRFToken: "t", User: User{Phone: "1"}}
	a := render(t, cfg)
	b := render(t, cfg)
	if a != b {
		t.Fatalf("Render is not deterministic across equal-input calls")
	}
}
