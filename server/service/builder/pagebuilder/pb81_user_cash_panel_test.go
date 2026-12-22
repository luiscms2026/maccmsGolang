package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB81 is the PB81 entry: it locks the user_cash_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the usercashpanel component
// — under stable sub-test names so `go test -run '^TestPB81$'` selects every
// case instead of matching zero tests.
func TestPB81(t *testing.T) {
	t.Run("render_cash", testUserCashPanelRender)
	t.Run("default_path", testUserCashPanelDefaultPath)
	t.Run("sanitizer_preserves", testUserCashPanelSanitizerPreserves)
}

func renderUserCashPanelBlock(t *testing.T, block map[string]any, rt UserCashPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserCashPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserCashPanel: %v", err)
	}
	return buf.String()
}

func testUserCashPanelRender(t *testing.T) {
	rt := UserCashPanelRuntime{Path: "/sub/"}
	block := map[string]any{"component": "user_cash_panel"}
	out := renderUserCashPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_cash_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `data-api-base="/sub/api.php"`) {
		t.Fatalf("api base missing: %s", out)
	}
}

func testUserCashPanelDefaultPath(t *testing.T) {
	out := renderUserCashPanelBlock(t, map[string]any{"component": "user_cash_panel"}, UserCashPanelRuntime{})
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Fatalf("default api base missing: %s", out)
	}
}

func testUserCashPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/cash",
		"regions": {
			"content": [{"component": "user_cash_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/cash", page)
	b := blockByComponent(asPage(out), "content", "user_cash_panel")
	if b == nil {
		t.Fatal("user_cash_panel block dropped from content")
	}
}
