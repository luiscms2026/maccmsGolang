package userunbindpanel

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_empty", testSchema)
	t.Run("component_meta", testComponentMeta)
	t.Run("default_props", testDefaultProps)
	t.Run("validate_no_constraints", testValidate)
	t.Run("render_positive_default", testRenderDefault)
	t.Run("render_positive_email_bound", testRenderEmailBound)
	t.Run("render_positive_phone_bound", testRenderPhoneBound)
	t.Run("render_positive_channel_enabled_not_bound", testRenderChannelEnabledNotBound)
	t.Run("render_positive_channel_disabled_still_shows_bound", testRenderChannelDisabledStillShowsBound)
	t.Run("render_positive_trim", testRenderTrim)
	t.Run("render_positive_url_resolver_override", testRenderURLResolverOverride)
	t.Run("render_negative_escapes_values", testRenderEscapeValues)
	t.Run("render_negative_escapes_url", testRenderEscapeURL)
	t.Run("render_deterministic", testRenderDeterministic)
	t.Run("render_no_template_artifacts", testRenderNoArtifacts)
	t.Run("props_json_contract", testPropsJSON)
}

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

// ---- schema fidelity -------------------------------------------------------

func testSchema(t *testing.T) {
	s := Schema()
	// user_unbind_panel declares "props": {} in component.json — empty schema.
	if len(s) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (empty props)", len(s))
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "user_unbind_panel" {
		t.Fatalf("ID = %q, want user_unbind_panel", m.ID)
	}
	if m.LabelKey != "admin/themedesign/pb_block_user_unbind_panel" {
		t.Fatalf("LabelKey = %q, want admin/themedesign/pb_block_user_unbind_panel", m.LabelKey)
	}
	if m.Category != "member" || m.Kind != "member" || m.Palette {
		t.Fatalf("category/kind/palette = %q/%q/%v, want member/member/false", m.Category, m.Kind, m.Palette)
	}
	if m.StyleMode != "component" {
		t.Fatalf("style_mode = %q, want component", m.StyleMode)
	}
	if len(m.PeerStyles) != 0 {
		t.Fatalf("peer_styles = %v, want empty", m.PeerStyles)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if got := m.Assets["js"]; got != "script.js" {
		t.Fatalf("assets.js = %q, want script.js", got)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0 (empty props)", len(m.Props))
	}
	if len(m.Context.PageTypes) != 1 || m.Context.PageTypes[0] != "member" {
		t.Fatalf("pageTypes = %v, want [member]", m.Context.PageTypes)
	}
	if len(m.Context.Requires) != 0 {
		t.Fatalf("requires = %v, want []", m.Context.Requires)
	}
}

func testDefaultProps(t *testing.T) {
	p := DefaultProps()
	if err := p.Validate(); err != nil {
		t.Fatalf("DefaultProps().Validate() = %v, want nil", err)
	}
}

func testValidate(t *testing.T) {
	// no props, no constraints — every Props value is valid.
	if err := (Props{}).Validate(); err != nil {
		t.Fatalf("Props{}.Validate() = %v, want nil", err)
	}
}

func testPropsJSON(t *testing.T) {
	b, err := json.Marshal(Props{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != "{}" {
		t.Fatalf("Props{} marshal = %s, want {}", b)
	}
}

// ---- positive renders ------------------------------------------------------

func testRenderDefault(t *testing.T) {
	// nothing bound, no channels configured: header + note + empty rows only.
	out := render(t, DefaultConfig())
	for _, want := range []string{
		`<header class="member-card__head">`,
		`<h2 class="member-card__title" data-lang="user_unbind">解除绑定</h2>`,
		`<div class="unbind-page-card" data-component="user_unbind_panel" data-url-unbind="/user/unbind">`,
		`<p class="unbind-page-desc" data-lang="user_unbind_note">解绑后将无法用于登录或找回密码，请谨慎操作。</p>`,
		`<div class="unbind-rows">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default render missing %q:\n%s", want, out)
		}
	}
	// no rows when nothing bound and no channels (only the empty unbind-rows
	// wrapper remains).
	if strings.Contains(out, `class="unbind-row"`) {
		t.Errorf("default render must not emit any unbind-row:\n%s", out)
	}
}

func testRenderEmailBound(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User.Email = "a@example.com"
	out := render(t, cfg)
	for _, want := range []string{
		`<span class="unbind-row__label" data-lang="user_place_email1">邮箱</span>`,
		`<span class="unbind-row__value">a@example.com</span>`,
		`<button type="button" class="member-form__linkbtn js-unbind" data-ac="email" data-lang="user_unbound">解绑</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("email-bound render missing %q:\n%s", want, out)
		}
	}
	// a bound email must not render the 暂无 / 绑定 fallback.
	if strings.Contains(out, `string_no_have`) || strings.Contains(out, `user_binding`) {
		t.Errorf("bound email must not render the bind fallback:\n%s", out)
	}
	// phone not bound and channel disabled → no phone row.
	if strings.Contains(out, `data-ac="phone"`) {
		t.Errorf("unbound disabled phone channel must not render a phone row:\n%s", out)
	}
}

func testRenderPhoneBound(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User.Phone = "13800138000"
	out := render(t, cfg)
	for _, want := range []string{
		`<span class="unbind-row__label" data-lang="user_phone">手机</span>`,
		`<span class="unbind-row__value">13800138000</span>`,
		`<button type="button" class="member-form__linkbtn js-unbind" data-ac="phone" data-lang="user_unbound">解绑</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("phone-bound render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `data-ac="email"`) {
		t.Errorf("unbound disabled email channel must not render an email row:\n%s", out)
	}
}

func testRenderChannelEnabledNotBound(t *testing.T) {
	// email channel enabled but no bound email → "暂无" + 绑定 link, no 解绑.
	cfg := DefaultConfig()
	cfg.Channels.Email = true
	out := render(t, cfg)
	for _, want := range []string{
		`<span class="unbind-row__label" data-lang="user_place_email1">邮箱</span>`,
		`<span class="unbind-row__empty" data-lang="string_no_have">暂无</span>`,
		`<a class="member-form__linkbtn" href="/user/bind?ac=email" data-lang="user_binding">绑定</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("channel-enabled not-bound render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "js-unbind") {
		t.Errorf("unbound value must not render a 解绑 button:\n%s", out)
	}
}

func testRenderChannelDisabledStillShowsBound(t *testing.T) {
	// channel disabled but value bound → the row still renders (msg_ch.email OR
	// u_email != ''), with the value + 解绑 button.
	cfg := DefaultConfig()
	cfg.User.Email = "b@example.com"
	cfg.Channels.Email = false
	out := render(t, cfg)
	if !strings.Contains(out, `data-ac="email"`) || !strings.Contains(out, `b@example.com`) {
		t.Errorf("bound value must render even with the channel disabled:\n%s", out)
	}
}

func testRenderTrim(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User.Email = "  c@example.com  "
	cfg.User.Phone = "   \t\n "
	out := render(t, cfg)
	// email is trimmed and bound.
	if !strings.Contains(out, `<span class="unbind-row__value">c@example.com</span>`) {
		t.Errorf("email must be trimmed before render:\n%s", out)
	}
	// phone is whitespace-only → treated as not bound; channel disabled → no
	// phone row at all.
	if strings.Contains(out, `data-ac="phone"`) || strings.Contains(out, `data-lang="user_phone"`) {
		t.Errorf("whitespace-only phone must be treated as not bound:\n%s", out)
	}
}

func testRenderURLResolverOverride(t *testing.T) {
	cfg := DefaultConfig()
	// both channels enabled but neither value bound → both rows render their
	// 绑定 link, so all three URLs (unbind + two bind links) go through the
	// resolver.
	cfg.Channels.Email = true
	cfg.Channels.Phone = true
	cfg.Resolvers = &Resolvers{
		URL: func(action string, params map[string]string) string {
			if action == "user/unbind" {
				return "/custom/unbind"
			}
			return "/custom/bind/" + params["ac"]
		},
	}
	out := render(t, cfg)
	for _, want := range []string{
		`data-url-unbind="/custom/unbind"`,
		`href="/custom/bind/email"`,
		`href="/custom/bind/phone"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("resolver override missing %q:\n%s", want, out)
		}
	}
}

// ---- negative renders ------------------------------------------------------

func testRenderEscapeValues(t *testing.T) {
	cfg := DefaultConfig()
	cfg.User.Email = `<img src=x onerror=alert(1)>`
	out := render(t, cfg)
	// The value is in text context, so the angle brackets must be escaped — no
	// raw <img tag can form (the payload's letters remain as inert text).
	if strings.Contains(out, `<img src=x`) {
		t.Errorf("hostile email value was not escaped: raw <img present in:\n%s", out)
	}
	if !strings.Contains(out, "&lt;img") {
		t.Errorf("expected the value to be HTML-escaped in text context:\n%s", out)
	}
}

func testRenderEscapeURL(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Channels.Email = true
	cfg.Resolvers = &Resolvers{
		URL: func(action string, params map[string]string) string {
			return `javascript:alert(1)//x" onmouseover="alert(2)`
		},
	}
	out := render(t, cfg)
	if strings.Contains(out, "javascript:") {
		t.Errorf("unsafe javascript: scheme emitted verbatim:\n%s", out)
	}
	if strings.Contains(out, `" onmouseover`) {
		t.Errorf("hostile URL attribute breakout present:\n%s", out)
	}
}

// ---- hygiene ---------------------------------------------------------------

func testRenderDeterministic(t *testing.T) {
	cfg := Config{
		Props:    DefaultProps(),
		User:     User{Email: "a@example.com", Phone: "13800138000"},
		Channels: Channels{Email: true, Phone: true},
	}
	first := render(t, cfg)
	for i := 0; i < 3; i++ {
		if got := render(t, cfg); got != first {
			t.Fatalf("render not deterministic on call %d", i+2)
		}
	}
}

func testRenderNoArtifacts(t *testing.T) {
	out := render(t, DefaultConfig())
	for _, forbidden := range []string{"{%", "{{", "{% if", "<?", "<?php", "mac_url(", "msg_channels", "user.user_email", "user.user_phone"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("render must not contain %q", forbidden)
		}
	}
}
