package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB82 is the PB82 entry: it locks the user_checkin_panel component wiring
// — the page-tree -> typed-props -> HTML chain through the usercheckinpanel
// component — under stable sub-test names so `go test -run '^TestPB82$'`
// selects every case instead of matching zero tests.
func TestPB82(t *testing.T) {
	t.Run("render_checkin", testUserCheckinPanelRender)
	t.Run("render_guest", testUserCheckinPanelGuest)
	t.Run("sanitizer_preserves", testUserCheckinPanelSanitizerPreserves)
}

func renderUserCheckinPanelBlock(t *testing.T, block map[string]any, rt UserCheckinPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserCheckinPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserCheckinPanel: %v", err)
	}
	return buf.String()
}

func testUserCheckinPanelRender(t *testing.T) {
	rt := UserCheckinPanelRuntime{
		UserID:   7,
		PathTpl:  "/theme/",
		Portrait: func(uid int64) string { return "/avatar/7.png" },
	}
	block := map[string]any{"component": "user_checkin_panel"}
	out := renderUserCheckinPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_checkin_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "/theme/page-builder-components/user_checkin_panel/assets/img/") {
		t.Fatalf("panel asset base missing: %s", out)
	}
}

func testUserCheckinPanelGuest(t *testing.T) {
	out := renderUserCheckinPanelBlock(t, map[string]any{"component": "user_checkin_panel"}, UserCheckinPanelRuntime{})
	if !strings.Contains(out, `data-component="user_checkin_panel"`) {
		t.Fatalf("guest shell missing: %s", out)
	}
}

func testUserCheckinPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/checkin",
		"regions": {
			"content": [{"component": "user_checkin_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/checkin", page)
	b := blockByComponent(asPage(out), "content", "user_checkin_panel")
	if b == nil {
		t.Fatal("user_checkin_panel block dropped from content")
	}
}
