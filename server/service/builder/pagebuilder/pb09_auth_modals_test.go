package pagebuilder

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	authmodals "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-auth_modals-template-twig"
)

// TestPB09 is the PB09 entry: it locks the auth_modals component wiring — the
// pagebuilder auth-modal config map -> typed Config -> HTML chain through the
// authmodals component — under stable sub-test names so `go test -run
// '^TestPB09$'` selects every case instead of matching zero tests.
func TestPB09(t *testing.T) {
	t.Run("default_config_renders_two_shells", testAuthModalsDefaultConfig)
	t.Run("config_text_fields", testAuthModalsConfigText)
	t.Run("merge_auth_modal_sanitizes", testAuthModalsMergeSanitizes)
	t.Run("escaping_text_fields", testAuthModalsEscaping)
	t.Run("body_slot_passthrough", testAuthModalsBodySlot)
	t.Run("hero_fallback_and_tint", testAuthModalsHero)
}

func renderAuthModals(t *testing.T, cfg map[string]any, body authmodals.Body, rt AuthModalsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderAuthModals(&buf, cfg, body, rt); err != nil {
		t.Fatalf("RenderAuthModals: %v", err)
	}
	return buf.String()
}

func testAuthModalsDefaultConfig(t *testing.T) {
	out := renderAuthModals(t, DefaultAuthModal(), authmodals.Body{}, AuthModalsRuntime{})
	for _, want := range []string{
		`<div class="pb-auth-modals" data-component="auth_modals">`,
		`data-auth-modal="login"`,
		`data-auth-modal="findpass"`,
		`id="auth-modal-login-title"`,
		`id="auth-modal-findpass-title"`,
		`auth-modal__dialog--wide`, // findpass dialog is wide
		`auth-card--recovery`,      // findpass card recovery
		`auth-card__head--compact`, // findpass head compact
		`data-lang="string_auth_welcome"`,
		`data-lang="user_zhaohuimima"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("default config render missing %q\nfull: %s", want, out)
		}
	}
	// findpass has no subtitle (the v11 with block omits it); login does.
	if strings.Count(out, `class="auth-card__sub"`) != 1 {
		t.Fatalf("expected exactly one subtitle (login), got %d", strings.Count(out, `class="auth-card__sub"`))
	}
}

func testAuthModalsConfigText(t *testing.T) {
	cfg := DefaultAuthModal()
	cfg["login"] = map[string]any{
		"welcome": "自定义欢迎", "hint": "自定义提示", "title_text": "自定义标题", "subtitle": "自定义副标题",
	}
	out := renderAuthModals(t, cfg, authmodals.Body{}, AuthModalsRuntime{})
	for _, want := range []string{"自定义欢迎", "自定义提示", "自定义标题", "自定义副标题"} {
		if !strings.Contains(out, want) {
			t.Fatalf("config text missing %q\nfull: %s", want, out)
		}
	}
}

func testAuthModalsMergeSanitizes(t *testing.T) {
	// MergeAuthModal applies the pagebuilder sanitizer (filterXss + 200 cap).
	merged := MergeAuthModal(map[string]any{
		"login": map[string]any{"welcome": `<script>alert(1)</script>正常`},
	})
	login, _ := merged["login"].(map[string]any)
	if got := login["welcome"]; strings.Contains(got.(string), "<script>") {
		t.Fatalf("MergeAuthModal must strip <script>, got %v", got)
	}
	if !strings.Contains(login["welcome"].(string), "正常") {
		t.Fatalf("MergeAuthModal must keep safe text, got %v", login["welcome"])
	}
}

func testAuthModalsEscaping(t *testing.T) {
	// A raw (unmerged) config with a hostile welcome is still escaped by
	// html/template at render time.
	out := renderAuthModals(t, map[string]any{
		"login": map[string]any{"welcome": `<script>alert(1)</script>`},
	}, authmodals.Body{}, AuthModalsRuntime{})
	if strings.Contains(out, "<script>") {
		t.Fatal("welcome must be HTML-escaped")
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Fatal("welcome must render as escaped text")
	}
}

func testAuthModalsBodySlot(t *testing.T) {
	body := authmodals.Body{
		Login:    template.HTML(`<form class="login-form">x</form>`),
		Findpass: template.HTML(`<form class="findpass-form">y</form>`),
	}
	out := renderAuthModals(t, DefaultAuthModal(), body, AuthModalsRuntime{})
	if !strings.Contains(out, `<form class="login-form">x</form>`) {
		t.Fatal("login body slot not emitted")
	}
	if !strings.Contains(out, `<form class="findpass-form">y</form>`) {
		t.Fatal("findpass body slot not emitted")
	}
}

func testAuthModalsHero(t *testing.T) {
	assets := authmodals.Assets{
		DefaultHero:       "/theme/auth-login-hero.webp",
		DefaultHeroMobile: "/theme/auth-login-banner.webp",
		Logo:              "/theme/logo-mark.svg",
	}
	// empty hero -> tint classes + default hero asset.
	out := renderAuthModals(t, DefaultAuthModal(), authmodals.Body{}, AuthModalsRuntime{Assets: assets})
	if !strings.Contains(out, `auth-card__visual--tint`) {
		t.Fatal("empty hero must keep the tint class")
	}
	if !strings.Contains(out, `data-pb-auth-hero-src="/theme/auth-login-hero.webp"`) {
		t.Fatal("empty hero must fall back to the default hero asset")
	}

	// custom hero -> no tint class + custom src.
	cfg := DefaultAuthModal()
	cfg["login"] = map[string]any{"hero_image": "https://cdn.example.com/hero.jpg"}
	out = renderAuthModals(t, cfg, authmodals.Body{}, AuthModalsRuntime{Assets: assets})
	if !strings.Contains(out, `data-pb-auth-hero-src="https://cdn.example.com/hero.jpg"`) {
		t.Fatal("custom hero must use the custom src")
	}
}
