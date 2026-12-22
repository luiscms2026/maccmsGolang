package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	membershell "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_shell-template-twig"
)

// TestPB75 is the PB75 entry: it locks the member_shell component wiring — the
// page-tree -> typed-props -> HTML chain through the membershell component —
// under stable sub-test names so `go test -run '^TestPB75$'` selects every case
// instead of matching zero tests.
func TestPB75(t *testing.T) {
	t.Run("props_active", testMemberShellProps)
	t.Run("render_shell", testMemberShellRender)
	t.Run("sanitizer_preserves", testMemberShellSanitizerPreserves)
}

func renderMemberShellBlock(t *testing.T, block map[string]any, rt MemberShellRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberShell(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberShell: %v", err)
	}
	return buf.String()
}

func testMemberShellProps(t *testing.T) {
	block := map[string]any{"component": "member_shell", "props": map[string]any{"active": "favs", "title": "个人中心", "show_hub": false, "require_login": true}}
	p := MemberShellProps(block)
	if p.Active == nil || *p.Active != "favs" {
		t.Fatalf("active = %v, want favs", p.Active)
	}
	if p.ShowHub == nil || *p.ShowHub != false {
		t.Fatalf("show_hub = %v, want false", p.ShowHub)
	}
	// absent props -> defaults (active index, show_hub true).
	if p := MemberShellProps(map[string]any{"component": "member_shell"}); p.Active == nil || *p.Active != "index" || p.ShowHub == nil || *p.ShowHub != true {
		t.Fatalf("default props = %+v, want active index show_hub true", p)
	}
}

func testMemberShellRender(t *testing.T) {
	rt := MemberShellRuntime{
		User:        membershell.User{UserID: 7, UserName: "张三", Group: membershell.Group{GroupName: "黄金会员", GroupID: "3"}},
		URL:         func(action string) string { return "/" + action },
		HubMenu:     func(active string) string { return "<hubmenu/>" },
		ProfileCard: func() string { return "<profile/>" },
	}
	block := map[string]any{"component": "member_shell", "props": map[string]any{"active": "index", "show_hub": true}}
	out := renderMemberShellBlock(t, block, rt)
	if !strings.Contains(out, `data-member-active="index"`) {
		t.Fatalf("missing data-member-active: %s", out)
	}
	if !strings.Contains(out, "<hubmenu/>") || !strings.Contains(out, "<profile/>") {
		t.Fatalf("shell sub-components missing: %s", out)
	}
}

func testMemberShellSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/index",
		"regions": {
			"content": [{"component": "member_shell", "props": {"active": "index", "title": "个人中心", "show_hub": true, "require_login": true}}]
		}
	}`)
	out := s.SanitizePbPage("member/index", page)
	b := blockByComponent(asPage(out), "content", "member_shell")
	if b == nil {
		t.Fatal("member_shell block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["active"] != "index" || props["show_hub"] != true {
		t.Fatalf("sanitized props = %v, want active index show_hub true", props)
	}
}
