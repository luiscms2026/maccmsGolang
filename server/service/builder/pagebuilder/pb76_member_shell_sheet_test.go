package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	membershellsheet "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_shell_sheet-template-twig"
)

// TestPB76 is the PB76 entry: it locks the member_shell_sheet component wiring
// — the page-tree -> typed-props -> HTML chain through the membershellsheet
// component — under stable sub-test names so `go test -run '^TestPB76$'`
// selects every case instead of matching zero tests.
func TestPB76(t *testing.T) {
	t.Run("props_active", testMemberShellSheetProps)
	t.Run("render_shell", testMemberShellSheetRender)
	t.Run("sanitizer_preserves", testMemberShellSheetSanitizerPreserves)
}

func renderMemberShellSheetBlock(t *testing.T, block map[string]any, rt MemberShellSheetRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderMemberShellSheet(&buf, block, rt); err != nil {
		t.Fatalf("RenderMemberShellSheet: %v", err)
	}
	return buf.String()
}

func testMemberShellSheetProps(t *testing.T) {
	block := map[string]any{"component": "member_shell_sheet", "props": map[string]any{"active": "favs", "show_hub": false}}
	p := MemberShellSheetProps(block)
	if p.Active != "favs" {
		t.Fatalf("active = %q, want favs", p.Active)
	}
	if p.ShowHub == nil || *p.ShowHub != false {
		t.Fatalf("show_hub = %v, want false", p.ShowHub)
	}
	// absent props -> defaults (active index).
	if p := MemberShellSheetProps(map[string]any{"component": "member_shell_sheet"}); p.Active != "index" {
		t.Fatalf("default active = %q, want index", p.Active)
	}
}

func testMemberShellSheetRender(t *testing.T) {
	rt := MemberShellSheetRuntime{
		User:    membershellsheet.User{UserID: 7, UserName: "张三", GroupName: "黄金会员"},
		Routes:  membershellsheet.Routes{Path: "/", PathTpl: "/theme/", UserIndex: "/user/index", UserUpgrade: "/user/upgrade"},
		HubMenu: func(w io.Writer, active string) error { _, err := w.Write([]byte("<hubmenu/>")); return err },
		ProfileCard: func(w io.Writer, user membershellsheet.User) error {
			_, err := w.Write([]byte("<profile/>"))
			return err
		},
	}
	block := map[string]any{"component": "member_shell_sheet", "props": map[string]any{"active": "index", "show_hub": true}}
	out := renderMemberShellSheetBlock(t, block, rt)
	if !strings.Contains(out, `data-component="member_shell_sheet"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "<hubmenu/>") || !strings.Contains(out, "<profile/>") {
		t.Fatalf("shell sub-blocks missing: %s", out)
	}
}

func testMemberShellSheetSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/index",
		"regions": {
			"content": [{"component": "member_shell_sheet", "props": {"active": "index", "title": "个人中心", "show_hub": true, "require_login": true}}]
		}
	}`)
	out := s.SanitizePbPage("member/index", page)
	b := blockByComponent(asPage(out), "content", "member_shell_sheet")
	if b == nil {
		t.Fatal("member_shell_sheet block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["active"] != "index" || props["show_hub"] != true {
		t.Fatalf("sanitized props = %v, want active index show_hub true", props)
	}
}
