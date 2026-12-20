package authmodals

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

// TestD06 is the D06 (builder) entry for this component slice. `go test -run
// '^TestD06$'` selects every case below instead of silently matching zero.
func TestD06(t *testing.T) {
	t.Run("schema_empty_matches_component_json", testSchema)
	t.Run("component_meta_matches_component_json", testComponentMeta)
	t.Run("config_defaults_match_v11", testConfigDefaults)
	t.Run("render_positive_two_shells", testRenderTwoShells)
	t.Run("render_positive_login_defaults", testRenderLoginDefaults)
	t.Run("render_positive_findpass_variant", testRenderFindpassVariant)
	t.Run("render_positive_custom_config_and_hero", testRenderCustom)
	t.Run("render_positive_body_slot_injected", testRenderBodySlot)
	t.Run("render_negative_empty_config_uses_defaults", testRenderEmptyConfig)
	t.Run("render_negative_escapes_xss", testRenderEscape)
}

func render(t *testing.T, cfg Config, body Body) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg, body); err != nil {
		t.Fatalf("Render() error: %v", err)
	}
	return buf.String()
}

func testSchema(t *testing.T) {
	if got := Schema(); len(got) != 0 {
		t.Fatalf("Schema() = %d entries, want 0 (component.json props: {})", len(got))
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("empty Props.Validate() = %v, want nil", err)
	}
}

func testComponentMeta(t *testing.T) {
	m := Component()
	if m.ID != "auth_modals" {
		t.Fatalf("ID = %q, want auth_modals", m.ID)
	}
	if m.Category != "chrome" || m.Kind != "chrome" || m.StyleMode != "component" {
		t.Fatalf("category/kind/styleMode = %q/%q/%q, want chrome/chrome/component", m.Category, m.Kind, m.StyleMode)
	}
	if m.LabelKey != "admin/themedesign/pb_block_auth_modals" {
		t.Fatalf("LabelKey = %q", m.LabelKey)
	}
	if got := m.Assets["css"]; got != "style.css" {
		t.Fatalf("assets.css = %q, want style.css", got)
	}
	if _, hasJS := m.Assets["js"]; hasJS {
		t.Fatalf("assets must not declare a script (component.json has only css): %v", m.Assets)
	}
	if len(m.Props) != 0 {
		t.Fatalf("meta props = %d, want 0", len(m.Props))
	}
	want := []string{"home", "list", "detail", "play", "member"}
	if len(m.PageTypes) != len(want) {
		t.Fatalf("pageTypes = %v, want %v", m.PageTypes, want)
	}
	for i := range want {
		if m.PageTypes[i] != want[i] {
			t.Fatalf("pageTypes[%d] = %q, want %q", i, m.PageTypes[i], want[i])
		}
	}
}

func testConfigDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Login.Welcome != "欢迎回来" || cfg.Login.Hint != "登录即可收藏、评论与同步观看记录" {
		t.Fatalf("login welcome/hint = %q/%q", cfg.Login.Welcome, cfg.Login.Hint)
	}
	if cfg.Login.TitleText != "登录 / 注册" || cfg.Login.Subtitle != "新用户将自动创建账号" {
		t.Fatalf("login title/subtitle = %q/%q", cfg.Login.TitleText, cfg.Login.Subtitle)
	}
	if cfg.Findpass.Welcome != "找回密码" || cfg.Findpass.TitleText != "找回密码" {
		t.Fatalf("findpass welcome/title = %q/%q", cfg.Findpass.Welcome, cfg.Findpass.TitleText)
	}
	if cfg.Findpass.Hint != "选择方式验证身份后重置" {
		t.Fatalf("findpass hint = %q", cfg.Findpass.Hint)
	}
}

func testRenderTwoShells(t *testing.T) {
	out := render(t, DefaultConfig(), Body{})

	for _, want := range []string{
		`<div class="pb-auth-modals" data-component="auth_modals">`,
		`data-auth-modal="login"`,
		`data-auth-modal="findpass"`,
		`class="auth-modal__backdrop"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, `data-auth-modal="`); got != 2 {
		t.Errorf("auth-modal count = %d, want 2:\n%s", got, out)
	}
	// login must precede findpass.
	if strings.Index(out, `data-auth-modal="login"`) > strings.Index(out, `data-auth-modal="findpass"`) {
		t.Errorf("login shell must precede findpass shell:\n%s", out)
	}
}

func testRenderLoginDefaults(t *testing.T) {
	out := render(t, DefaultConfig(), Body{})

	for _, want := range []string{
		`data-lang-aria-label="string_auth_close_login"`,
		`aria-label="关闭登录窗口"`,
		`data-lang="string_auth_welcome">欢迎回来</p>`,
		`data-lang="string_auth_hint">登录即可收藏、评论与同步观看记录</p>`,
		`id="auth-modal-login-title" data-lang="user_unified_page_title">登录 / 注册</h2>`,
		`data-lang="string_auth_subtitle">新用户将自动创建账号</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("login output missing %q:\n%s", want, out)
		}
	}
	// login uses foot_mode 'unified' -> no footer switch link anywhere in the
	// login shell; the only 直接登录 link is the findpass footer.
	if got := strings.Count(out, `data-auth-switch="login"`); got != 1 {
		t.Errorf("data-auth-switch=login count = %d, want 1 (findpass footer only):\n%s", got, out)
	}
}

func testRenderFindpassVariant(t *testing.T) {
	out := render(t, DefaultConfig(), Body{})

	for _, want := range []string{
		`data-auth-modal="findpass"`,
		`class="auth-modal__dialog auth-modal__dialog--wide"`,
		`class="auth-card auth-card--recovery"`,
		`class="auth-card__head auth-card__head--compact"`,
		`data-lang-aria-label="string_auth_close_findpass"`,
		`aria-label="关闭找回密码窗口"`,
		`id="auth-modal-findpass-title" data-lang="user_zhaohuimima">找回密码</h2>`,
		`data-lang="user_zhaohuimima">找回密码</p>`,
		`data-lang="string_auth_findpass_hint">选择方式验证身份后重置</p>`,
		`data-auth-switch="login" data-lang="user_zjdengl">直接登录</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("findpass output missing %q:\n%s", want, out)
		}
	}
	// findpass must not render a subtitle (its with block omits subtitle) —
	// only the login shell carries auth-card__sub.
	findpass := out[strings.Index(out, `data-auth-modal="findpass"`):]
	if strings.Contains(findpass, "auth-card__sub") {
		t.Errorf("findpass must not render a subtitle, but auth-card__sub present:\n%s", out)
	}
}

func testRenderCustom(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Login.Welcome = "自定义欢迎"
	cfg.Login.TitleText = "自定义标题"
	cfg.Login.HeroImage = "/uploads/hero.webp"
	cfg.Assets.DefaultHero = "/assets/auth-login-hero.webp"
	cfg.Assets.DefaultHeroMobile = "/assets/auth-login-banner.webp"
	cfg.Assets.Logo = "/assets/logo-mark.svg"

	out := render(t, cfg, Body{})

	if !strings.Contains(out, `data-pb-auth-hero-src="/uploads/hero.webp"`) {
		t.Errorf("login must use the custom hero URL:\n%s", out)
	}
	if !strings.Contains(out, `data-pb-auth-hero-src="/assets/auth-login-hero.webp"`) {
		t.Errorf("findpass must fall back to the default hero URL:\n%s", out)
	}
	if !strings.Contains(out, `src="/assets/logo-mark.svg"`) {
		t.Errorf("logo URL missing:\n%s", out)
	}
	// login hero_image set -> no --tint; findpass hero empty -> --tint.
	if got := strings.Count(out, `class="auth-card__visual auth-card__visual--tint auth-card__visual--tint-m"`); got != 1 {
		t.Errorf("findpass (empty hero) tint class count = %d, want 1:\n%s", got, out)
	}
	if got := strings.Count(out, `class="auth-card__visual auth-card__visual--tint-m"`); got != 1 {
		t.Errorf("login (custom hero) tint-m class count = %d, want 1:\n%s", got, out)
	}
}

func testRenderBodySlot(t *testing.T) {
	body := Body{
		Login:    template.HTML(`<form class="auth-page-form" data-auth-unified-form><button>登录</button></form>`),
		Findpass: template.HTML(`<div class="auth-recovery" data-auth-recovery data-active-tab="security"></div>`),
	}
	out := render(t, DefaultConfig(), body)

	if !strings.Contains(out, `data-auth-unified-form`) {
		t.Errorf("login body slot not injected:\n%s", out)
	}
	if !strings.Contains(out, `data-auth-recovery`) {
		t.Errorf("findpass body slot not injected:\n%s", out)
	}
	// the body must be inside the card body, after the header and before the foot.
	iBody := strings.Index(out, `data-auth-unified-form`)
	iHeader := strings.Index(out, `id="auth-modal-login-title"`)
	iFoot := strings.Index(out, `<footer class="auth-card__foot">`)
	if iHeader == -1 || iFoot == -1 || !(iHeader < iBody && iBody < iFoot) {
		t.Errorf("login body not ordered header < body < footer (header=%d body=%d foot=%d):\n%s", iHeader, iBody, iFoot, out)
	}
}

func testRenderEmptyConfig(t *testing.T) {
	// A zero Config must render without panic, falling back to the kit defaults.
	out := render(t, Config{}, Body{})
	if !strings.Contains(out, `data-lang="user_unified_page_title">登录 / 注册</h2>`) {
		t.Errorf("empty config must fall back to login title default:\n%s", out)
	}
	if !strings.Contains(out, `data-lang="user_zhaohuimima">找回密码</h2>`) {
		t.Errorf("empty config must fall back to findpass title default:\n%s", out)
	}
}

func testRenderEscape(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Login.Welcome = `<script>alert("x")</script>`
	cfg.Login.Hint = `<img src=x onerror=alert(1)>`
	cfg.Login.TitleText = `<b>标题</b>`
	cfg.Assets.Logo = `javascript:alert(1)`

	out := render(t, cfg, Body{})

	for _, raw := range []string{"<script>", "<img src=x", "<b>标题</b>"} {
		if strings.Contains(out, raw) {
			t.Errorf("text field not escaped (%q present):\n%s", raw, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("welcome not HTML-escaped:\n%s", out)
	}
	if strings.Contains(out, "javascript:alert") {
		t.Errorf("javascript: logo URL not neutralized in src:\n%s", out)
	}
}
