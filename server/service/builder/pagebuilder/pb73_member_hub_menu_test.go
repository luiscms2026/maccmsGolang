package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB73 is the PB73 entry: it locks the member_hub_menu component wiring —
// the page-tree -> typed-props -> HTML chain through the memberhubmenu component
// — under stable sub-test names so `go test -run '^TestPB73$'` selects every
// case instead of matching zero tests.
func TestPB73(t *testing.T) {
	t.Run("props_active", testMemberHubMenuProps)
	t.Run("render_menu", testMemberHubMenuRender)
	t.Run("sanitizer_preserves", testMemberHubMenuSanitizerPreserves)
}

func renderMemberHubMenuBlock(t *testing.T, block map[string]any, rt MemberHubMenuRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberHubMenu(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberHubMenu: %v", err)
	}
	return buf.String()
}

func testMemberHubMenuProps(t *testing.T) {
	block := map[string]any{"component": "member_hub_menu", "props": map[string]any{"active": "favs"}}
	if p := MemberHubMenuProps(block); p.Active != "favs" {
		t.Fatalf("active = %q, want favs", p.Active)
	}
	if p := MemberHubMenuProps(map[string]any{"component": "member_hub_menu"}); p.Active != "" {
		t.Fatalf("default active = %q, want empty", p.Active)
	}
}

func testMemberHubMenuRender(t *testing.T) {
	rt := MemberHubMenuRuntime{Active: "favs"}
	block := map[string]any{"component": "member_hub_menu"}
	out := renderMemberHubMenuBlock(t, block, rt)
	if !strings.Contains(out, `data-component="member_hub_menu"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "充值中心") || !strings.Contains(out, "我的收藏") {
		t.Fatalf("menu entries missing: %s", out)
	}
}

func testMemberHubMenuSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/index",
		"regions": {
			"content": [{"component": "member_hub_menu", "props": {"active": ""}}]
		}
	}`)
	out := s.SanitizePbPage("member/index", page)
	b := blockByComponent(asPage(out), "content", "member_hub_menu")
	if b == nil {
		t.Fatal("member_hub_menu block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	// Empty string props are dropped by the sanitizer (the default string path
	// returns nil for ""), so the active key is absent here.
	if v, ok := props["active"]; ok && v != "" {
		t.Fatalf("sanitized props = %v, want active empty/absent", props)
	}
}
