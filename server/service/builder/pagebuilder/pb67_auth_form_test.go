package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	authform "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-auth_form-template-twig"
)

// TestPB67 is the PB67 entry: it locks the auth_form component wiring — the
// page-tree -> typed-props -> HTML chain through the authform component — under
// stable sub-test names so `go test -run '^TestPB67$'` selects every case
// instead of matching zero tests.
func TestPB67(t *testing.T) {
	t.Run("props_expand_invite", testAuthFormProps)
	t.Run("render_form", testAuthFormRender)
	t.Run("sanitizer_preserves", testAuthFormSanitizerPreserves)
}

func renderAuthFormBlock(t *testing.T, block map[string]any, rt AuthFormRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderAuthForm(&buf, block, rt); err != nil {
		t.Fatalf("RenderAuthForm: %v", err)
	}
	return buf.String()
}

func testAuthFormProps(t *testing.T) {
	block := map[string]any{"component": "auth_form", "props": map[string]any{"expand_invite": true}}
	if p := AuthFormProps(block); !p.ExpandInvite {
		t.Fatal("expand_invite = false, want true")
	}
	if p := AuthFormProps(map[string]any{"component": "auth_form"}); p.ExpandInvite {
		t.Fatal("default expand_invite = true, want false")
	}
}

func testAuthFormRender(t *testing.T) {
	rt := AuthFormRuntime{Context: authform.Context{CSRF: "tok"}}
	block := map[string]any{"component": "auth_form", "props": map[string]any{"expand_invite": false}}
	out := renderAuthFormBlock(t, block, rt)
	if !strings.Contains(out, `data-component="auth_form"`) || !strings.Contains(out, `value="tok"`) {
		t.Fatalf("form missing: %s", out)
	}
	if !strings.Contains(out, "登录 / 注册") {
		t.Fatal("submit missing")
	}
}

func testAuthFormSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/index",
		"regions": {
			"content": [{"component": "auth_form", "props": {"expand_invite": false}}]
		}
	}`)
	out := s.SanitizePbPage("member/index", page)
	b := blockByComponent(asPage(out), "content", "auth_form")
	if b == nil {
		t.Fatal("auth_form block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["expand_invite"] != false {
		t.Fatalf("sanitized props = %v, want expand_invite false", props)
	}
}
