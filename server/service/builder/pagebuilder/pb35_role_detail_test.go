package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	roledetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-role_detail-template-twig"
)

// TestPB35 is the PB35 entry: it locks the role_detail component wiring — the
// page-tree -> typed-props -> HTML chain through the roledetail component —
// under stable sub-test names so `go test -run '^TestPB35$'` selects every case
// instead of matching zero tests.
func TestPB35(t *testing.T) {
	t.Run("props_defaults", testRoleDetailDefaults)
	t.Run("role_zero_renders_nothing", testRoleDetailZero)
	t.Run("render_role_header", testRoleDetailHeader)
	t.Run("intro_panel_toggle", testRoleDetailIntro)
	t.Run("vod_cards_render", testRoleDetailCards)
	t.Run("escaping_name", testRoleDetailEscaping)
	t.Run("sanitizer_preserves", testRoleDetailSanitizerPreserves)
}

func renderRoleDetailBlock(t *testing.T, block map[string]any, rt RoleDetailRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderRoleDetail(&buf, block, rt); err != nil {
		t.Fatalf("RenderRoleDetail: %v", err)
	}
	return buf.String()
}

func roleDetailContext() roledetail.Context {
	return roledetail.Context{
		RoleID:      6,
		RoleName:    "角色甲",
		RolePic:     "role.jpg",
		RoleActor:   "演员A",
		RoleRemarks: "备注",
		RoleContent: "<p>介绍</p>",
	}
}

func testRoleDetailDefaults(t *testing.T) {
	rt := RoleDetailRuntime{Context: roleDetailContext(), Vods: []any{map[string]any{"id": 1}}}
	out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt)
	if !strings.Contains(out, `data-component="role_detail"`) {
		t.Fatalf("defaults: missing data-component: %s", out)
	}
}

func testRoleDetailZero(t *testing.T) {
	rt := RoleDetailRuntime{Context: roledetail.Context{RoleID: 0}}
	if out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt); out != "" {
		t.Fatalf("role id 0 must render nothing, got %q", out)
	}
}

func testRoleDetailHeader(t *testing.T) {
	rt := RoleDetailRuntime{Context: roleDetailContext()}
	out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt)
	for _, want := range []string{
		"角色甲",
		"演员A",
		"备注",
		`href="/role"`, // 角色 breadcrumb
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("header missing %q\nfull: %s", want, out)
		}
	}
}

func testRoleDetailIntro(t *testing.T) {
	rt := RoleDetailRuntime{Context: roleDetailContext()}
	out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt)
	if !strings.Contains(out, `<p>介绍</p>`) {
		t.Fatal("intro content must be emitted verbatim")
	}
	block := map[string]any{"component": "role_detail", "props": map[string]any{"show_intro": false}}
	out = renderRoleDetailBlock(t, block, rt)
	if strings.Contains(out, "介绍") {
		t.Fatal("show_intro=false must hide the intro")
	}
}

func testRoleDetailCards(t *testing.T) {
	rt := RoleDetailRuntime{
		Context: roleDetailContext(),
		Vods:    []any{map[string]any{"vod_id": 1}, map[string]any{"vod_id": 2}},
		Card: func(w io.Writer, item any) error {
			m := item.(map[string]any)
			_, err := io.WriteString(w, "card-"+stringOf(m["vod_id"]))
			return err
		},
	}
	out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt)
	if !strings.Contains(out, "card-1") || !strings.Contains(out, "card-2") {
		t.Fatalf("vod cards missing: %s", out)
	}
}

func testRoleDetailEscaping(t *testing.T) {
	ctx := roleDetailContext()
	ctx.RoleName = `<script>alert(1)</script>`
	rt := RoleDetailRuntime{Context: ctx}
	out := renderRoleDetailBlock(t, map[string]any{"component": "role_detail"}, rt)
	if strings.Contains(out, `<script>`) {
		t.Fatal("role name must be HTML-escaped")
	}
}

func testRoleDetailSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "role/detail",
		"regions": {
			"content": [{"component": "role_detail", "props": {"show_intro": true, "num": 8}}]
		}
	}`)
	out := s.SanitizePbPage("role/detail", page)
	b := blockByComponent(asPage(out), "content", "role_detail")
	if b == nil {
		t.Fatal("role_detail block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["show_intro"] != true || props["num"] != 8 {
		t.Fatalf("sanitized props = %v, want show_intro true num 8", props)
	}
}
