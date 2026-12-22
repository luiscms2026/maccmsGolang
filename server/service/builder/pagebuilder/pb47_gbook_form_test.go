package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	gbookform "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-gbook_form-template-twig"
)

// TestPB47 is the PB47 entry: it locks the gbook_form component wiring — the
// page-tree -> typed-props -> HTML chain through the gbookform component —
// under stable sub-test names so `go test -run '^TestPB47$'` selects every case
// instead of matching zero tests.
func TestPB47(t *testing.T) {
	t.Run("props_show_hint", testGbookFormProps)
	t.Run("render_form", testGbookFormRender)
	t.Run("uid_and_hint_off", testGbookFormUID)
	t.Run("sanitizer_preserves", testGbookFormSanitizerPreserves)
}

func renderGbookFormBlock(t *testing.T, block map[string]any, rt GbookFormRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderGbookForm(&buf, block, rt); err != nil {
		t.Fatalf("RenderGbookForm: %v", err)
	}
	return buf.String()
}

func testGbookFormProps(t *testing.T) {
	block := map[string]any{"component": "gbook_form", "props": map[string]any{"show_hint": false, "_uid": "7"}}
	p := GbookFormProps(block)
	if p.ShowHint == nil || *p.ShowHint != false {
		t.Fatalf("show_hint = %v, want false", p.ShowHint)
	}
	if p.UID != "7" {
		t.Fatalf("uid = %q, want 7", p.UID)
	}
	// absent props -> zero (nil show_hint, component defaults to true).
	if p := GbookFormProps(map[string]any{"component": "gbook_form"}); p.ShowHint != nil || p.UID != "" {
		t.Fatalf("absent props = %+v, want zero", p)
	}
}

func testGbookFormRender(t *testing.T) {
	rt := GbookFormRuntime{
		Context: gbookform.Context{
			LoginRequired: true,
			CSRF:          "tok",
			User:          gbookform.User{UserID: 7, UserName: "张三"},
		},
		ActionURL: func() string { return "/gbook/index" },
		VerifyOn:  func() bool { return true },
	}
	block := map[string]any{"component": "gbook_form", "props": map[string]any{"show_hint": true}}
	out := renderGbookFormBlock(t, block, rt)
	if !strings.Contains(out, `data-component="gbook_form"`) || !strings.Contains(out, "我要留言") {
		t.Fatalf("form shell missing: %s", out)
	}
	if !strings.Contains(out, `data-gbook-login="1"`) || !strings.Contains(out, `value="tok"`) {
		t.Fatalf("login/csrf missing: %s", out)
	}
	if !strings.Contains(out, `name="captcha_code"`) {
		t.Fatalf("captcha missing: %s", out)
	}
}

func testGbookFormUID(t *testing.T) {
	block := map[string]any{"component": "gbook_form", "props": map[string]any{"show_hint": false, "_uid": "5"}}
	out := renderGbookFormBlock(t, block, GbookFormRuntime{})
	if strings.Contains(out, "欢迎反馈建议与问题") {
		t.Fatal("show_hint=false must hide hint")
	}
	if !strings.Contains(out, `id="pb-gbook-content-5"`) {
		t.Fatal("uid not applied")
	}
}

func testGbookFormSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "gbook/index",
		"regions": {
			"content": [{"component": "gbook_form", "props": {"show_hint": true}}]
		}
	}`)
	out := s.SanitizePbPage("gbook/index", page)
	b := blockByComponent(asPage(out), "content", "gbook_form")
	if b == nil {
		t.Fatal("gbook_form block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_hint"] != true {
		t.Fatalf("sanitized props = %v, want show_hint true", props)
	}
}
