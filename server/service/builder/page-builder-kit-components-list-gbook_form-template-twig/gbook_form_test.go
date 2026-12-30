package gbookform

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
	if m.ID != "gbook_form" {
		t.Fatalf("id = %q, want gbook_form", m.ID)
	}
	if m.Kind != "form" {
		t.Fatalf("kind = %q, want form", m.Kind)
	}
	if !m.PaletteInject {
		t.Fatal("palette_inject = false, want true")
	}
	if len(m.Props) != 1 {
		t.Fatalf("props len = %d, want 1", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.ShowHint == nil || *p.ShowHint != true {
		t.Fatalf("default show_hint = %v, want true", p.ShowHint)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if got := (Props{}).Normalize(); got.UID != "0" {
		t.Fatalf("normalize empty uid = %q, want 0", got.UID)
	}
}

func TestRenderGuest(t *testing.T) {
	out := render(t, DefaultConfig())
	if !strings.Contains(out, `data-component="gbook_form"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "我要留言") {
		t.Fatal("missing title")
	}
	if !strings.Contains(out, "欢迎反馈建议与问题") {
		t.Fatal("missing hint (default true)")
	}
	if !strings.Contains(out, "pb-gbook-compose__avatar--guest") {
		t.Fatal("guest avatar missing")
	}
	if !strings.Contains(out, `name="gbook_content"`) {
		t.Fatal("textarea missing")
	}
}

func TestRenderUserPortraitAndLetter(t *testing.T) {
	portrait := render(t, Config{
		Props:   DefaultProps(),
		Context: Context{User: User{UserID: 7, UserPortrait: "/avatar/7.png", UserName: "张三"}},
		Resolvers: &Resolvers{
			ImgURL:    func(p string) string { return "https://cdn" + p },
			ActionURL: func() string { return "/gbook/index" },
		},
	})
	if !strings.Contains(portrait, `src="https://cdn/avatar/7.png"`) {
		t.Fatalf("portrait src missing: %s", portrait)
	}
	if !strings.Contains(portrait, `action="/gbook/index"`) {
		t.Fatalf("action missing: %s", portrait)
	}

	letter := render(t, Config{
		Props:   DefaultProps(),
		Context: Context{User: User{UserID: 7, UserName: "张三"}},
	})
	if !strings.Contains(letter, "pb-gbook-compose__avatar--letter") || !strings.Contains(letter, "张") {
		t.Fatalf("letter avatar missing: %s", letter)
	}
}

func TestShowHintFalse(t *testing.T) {
	out := render(t, Config{Props: Props{ShowHint: BoolPtr(false), UID: "3"}})
	if strings.Contains(out, "欢迎反馈建议与问题") {
		t.Fatal("show_hint=false must hide hint")
	}
	if !strings.Contains(out, `id="pb-gbook-content-3"`) {
		t.Fatal("uid not applied")
	}
}

func TestLoginRequiredAndCaptcha(t *testing.T) {
	out := render(t, Config{
		Props:   DefaultProps(),
		Context: Context{LoginRequired: true, CSRF: "tok123"},
		Resolvers: &Resolvers{
			ActionURL: func() string { return "/gbook/index" },
			VerifyOn:  func() bool { return true },
		},
	})
	if !strings.Contains(out, `data-gbook-login="1"`) {
		t.Fatal("login flag missing")
	}
	if !strings.Contains(out, `value="tok123"`) {
		t.Fatal("csrf token missing")
	}
	if !strings.Contains(out, `name="captcha_code"`) || !strings.Contains(out, `data-mac-captcha-img`) {
		t.Fatalf("captcha row missing: %s", out)
	}
	if !strings.Contains(out, "提交") {
		t.Fatal("submit button missing")
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props:   DefaultProps(),
		Context: Context{CSRF: `"><script>alert(1)</script>`},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("csrf must be HTML-escaped")
	}
}
