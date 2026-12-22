package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB84 is the PB84 entry: it locks the user_invite_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the userinvitepanel
// component — under stable sub-test names so `go test -run '^TestPB84$'`
// selects every case instead of matching zero tests.
func TestPB84(t *testing.T) {
	t.Run("render_invite", testUserInvitePanelRender)
	t.Run("sanitizer_preserves", testUserInvitePanelSanitizerPreserves)
}

func renderUserInvitePanelBlock(t *testing.T, block map[string]any, rt UserInvitePanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserInvitePanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserInvitePanel: %v", err)
	}
	return buf.String()
}

func testUserInvitePanelRender(t *testing.T) {
	rt := UserInvitePanelRuntime{
		Path:           "/",
		InviteCode:     "ABC123",
		InviteLinkUID:  "/invite/uid",
		InviteLinkCode: "/invite/code",
		Total:          5,
		URL:            func(model string) string { return "/" + model },
	}
	block := map[string]any{"component": "user_invite_panel"}
	out := renderUserInvitePanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_invite_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "ABC123") {
		t.Fatalf("invite code missing: %s", out)
	}
	if !strings.Contains(out, "5") {
		t.Fatalf("total missing: %s", out)
	}
}

func testUserInvitePanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/invite",
		"regions": {
			"content": [{"component": "user_invite_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/invite", page)
	b := blockByComponent(asPage(out), "content", "user_invite_panel")
	if b == nil {
		t.Fatal("user_invite_panel block dropped from content")
	}
}
