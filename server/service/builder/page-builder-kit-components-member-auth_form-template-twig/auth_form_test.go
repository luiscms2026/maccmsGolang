package authform

import (
	"bytes"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "auth_form" {
		t.Fatalf("id = %q, want auth_form", m.ID)
	}
	if m.Kind != "member" {
		t.Fatalf("kind = %q, want member", m.Kind)
	}
	if m.Category != "member" {
		t.Fatalf("category = %q, want member", m.Category)
	}
	if len(m.Props) != 1 {
		t.Fatalf("props len = %d, want 1", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.ExpandInvite {
		t.Fatal("expand_invite default = true, want false")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestRender(t *testing.T) {
	out := render(t, Config{Props: DefaultProps(), Context: Context{CSRF: "tok123"}})

	if !strings.Contains(out, `data-component="auth_form"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `value="tok123"`) {
		t.Fatal("csrf missing")
	}
	if !strings.Contains(out, `name="user_name"`) || !strings.Contains(out, `name="user_pwd"`) {
		t.Fatal("account/password missing")
	}
	if !strings.Contains(out, "登录 / 注册") {
		t.Fatal("submit missing")
	}
	if !strings.Contains(out, `aria-expanded="false"`) {
		t.Fatal("invite toggle collapsed by default")
	}
	if strings.Contains(out, "auth-page-form__invite is-open") {
		t.Fatal("invite must be collapsed by default")
	}
}

func TestRenderExpandInvite(t *testing.T) {
	out := render(t, Config{Props: Props{ExpandInvite: true}})
	if !strings.Contains(out, "auth-page-form__invite is-open") {
		t.Fatal("expand_invite=true must open invite")
	}
	if !strings.Contains(out, `aria-expanded="true"`) {
		t.Fatal("aria-expanded=true missing")
	}
	if strings.Contains(out, `auth-page-form__invite-panel" hidden`) {
		t.Fatal("invite panel must not be hidden when expanded")
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{Props: DefaultProps(), Context: Context{CSRF: `"><script>alert(1)</script>`}})
	if strings.Contains(out, `<script>`) {
		t.Fatal("csrf must be HTML-escaped")
	}
}
