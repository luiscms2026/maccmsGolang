package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	payshell "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-pay_shell-template-twig"
)

// TestPB78 is the PB78 entry: it locks the pay_shell component wiring — the
// page-tree -> typed-props -> HTML chain through the payshell component — under
// stable sub-test names so `go test -run '^TestPB78$'` selects every case
// instead of matching zero tests.
func TestPB78(t *testing.T) {
	t.Run("props_default_tab", testPayShellProps)
	t.Run("render_shell", testPayShellRender)
	t.Run("sanitizer_preserves", testPayShellSanitizerPreserves)
}

func renderPayShellBlock(t *testing.T, block map[string]any, rt PayShellRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderPayShell(&buf, block, rt); err != nil {
		t.Fatalf("RenderPayShell: %v", err)
	}
	return buf.String()
}

func testPayShellProps(t *testing.T) {
	block := map[string]any{"component": "pay_shell", "props": map[string]any{"default_tab": "upgrade", "variant": "minimal"}}
	p := PayShellProps(block)
	if p.DefaultTab != "upgrade" || p.Variant != "minimal" {
		t.Fatalf("props = %+v, want default_tab upgrade variant minimal", p)
	}
	// absent props -> defaults (recharge/default).
	if p := PayShellProps(map[string]any{"component": "pay_shell"}); p.DefaultTab != "recharge" || p.Variant != "default" {
		t.Fatalf("default props = %+v, want recharge/default", p)
	}
}

func testPayShellRender(t *testing.T) {
	rt := PayShellRuntime{
		Path:    "/",
		PathTpl: "/theme/",
		IsLogin: true,
		URL:     func(action string) string { return "/" + action },
		Panels:  payshell.Panels{PayTabs: "<tabs/>", Recharge: "<recharge/>", Vip: "<vip/>"},
	}
	block := map[string]any{"component": "pay_shell", "props": map[string]any{"default_tab": "recharge", "variant": "default"}}
	out := renderPayShellBlock(t, block, rt)
	if !strings.Contains(out, `data-component="pay_shell"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `<tabs/>`) || !strings.Contains(out, `<recharge/>`) || !strings.Contains(out, `<vip/>`) {
		t.Fatalf("panels missing: %s", out)
	}
}

func testPayShellSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/buy",
		"regions": {
			"content": [{"component": "pay_shell", "props": {"default_tab": "recharge", "variant": "default"}}]
		}
	}`)
	out := s.SanitizePbPage("user/buy", page)
	b := blockByComponent(asPage(out), "content", "pay_shell")
	if b == nil {
		t.Fatal("pay_shell block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["default_tab"] != "recharge" || props["variant"] != "default" {
		t.Fatalf("sanitized props = %v, want default_tab recharge variant default", props)
	}
}
