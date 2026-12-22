package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB72 is the PB72 entry: it locks the member_filter_tabs component wiring
// — the page-tree -> typed-props -> HTML chain through the memberfiltertabs
// component — under stable sub-test names so `go test -run '^TestPB72$'`
// selects every case instead of matching zero tests.
func TestPB72(t *testing.T) {
	t.Run("props_preset", testMemberFilterTabsProps)
	t.Run("render_tabs", testMemberFilterTabsRender)
	t.Run("sanitizer_preserves", testMemberFilterTabsSanitizerPreserves)
}

func renderMemberFilterTabsBlock(t *testing.T, block map[string]any, rt MemberFilterTabsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberFilterTabs(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberFilterTabs: %v", err)
	}
	return buf.String()
}

func testMemberFilterTabsProps(t *testing.T) {
	block := map[string]any{"component": "member_filter_tabs", "props": map[string]any{"preset": "plays", "active_mid": 0}}
	p := MemberFilterTabsProps(block)
	if p.Preset != "plays" {
		t.Fatalf("preset = %q, want plays", p.Preset)
	}
	if p.ActiveMid == nil || *p.ActiveMid != 0 {
		t.Fatalf("active_mid = %v, want 0", p.ActiveMid)
	}
	// absent props -> defaults (preset favs, active_mid 0).
	if p := MemberFilterTabsProps(map[string]any{"component": "member_filter_tabs"}); p.Preset != "favs" {
		t.Fatalf("default preset = %q, want favs", p.Preset)
	}
}

func testMemberFilterTabsRender(t *testing.T) {
	rt := MemberFilterTabsRuntime{ParamMid: 0}
	block := map[string]any{"component": "member_filter_tabs", "props": map[string]any{"preset": "favs", "active_mid": 0}}
	out := renderMemberFilterTabsBlock(t, block, rt)
	if !strings.Contains(out, `data-component="member_filter_tabs"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "全部") || !strings.Contains(out, "视频") {
		t.Fatalf("favs tabs missing: %s", out)
	}
}

func testMemberFilterTabsSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/favs",
		"regions": {
			"content": [{"component": "member_filter_tabs", "props": {"preset": "favs", "active_mid": 0}}]
		}
	}`)
	out := s.SanitizePbPage("user/favs", page)
	b := blockByComponent(asPage(out), "content", "member_filter_tabs")
	if b == nil {
		t.Fatal("member_filter_tabs block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["preset"] != "favs" || phpIntCast(props["active_mid"]) != 0 {
		t.Fatalf("sanitized props = %v, want preset favs active_mid 0", props)
	}
}
