package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	rolelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-role_list-template-twig"
)

// TestPB61 is the PB61 entry: it locks the role_list component wiring — the
// page-tree -> typed-props -> HTML chain through the rolelist component — under
// stable sub-test names so `go test -run '^TestPB61$'` selects every case
// instead of matching zero tests.
func TestPB61(t *testing.T) {
	t.Run("props_defaults", testRoleListProps)
	t.Run("render_grid", testRoleListRender)
	t.Run("empty_no_grid", testRoleListEmpty)
	t.Run("sanitizer_preserves", testRoleListSanitizerPreserves)
}

func renderRoleListBlock(t *testing.T, block map[string]any, rt RoleListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderRoleList(&buf, block, rt); err != nil {
		t.Fatalf("RenderRoleList: %v", err)
	}
	return buf.String()
}

func testRoleListProps(t *testing.T) {
	block := map[string]any{"component": "role_list", "props": map[string]any{"num": 24, "by": "hits", "card": "poster-v"}}
	p := RoleListProps(block)
	if p.Num != 24 || p.By != "hits" || p.Card != "poster-v" {
		t.Fatalf("props = %+v, want num 24 by hits card poster-v", p)
	}
	// absent props -> defaults (num 12, by time, card poster-h).
	if p := RoleListProps(map[string]any{"component": "role_list"}); p.Num != 12 || p.By != "time" || p.Card != "poster-h" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testRoleListRender(t *testing.T) {
	rt := RoleListRuntime{
		Items:        []rolelist.Item{1},
		CoverClasses: func(p rolelist.Props) string { return "pb-cover" },
		Card: func(w io.Writer, it rolelist.Item) error {
			_, err := w.Write([]byte("<card>"))
			return err
		},
		Footer: func(w io.Writer, hasItems, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error {
			_, err := w.Write([]byte("<footer>"))
			return err
		},
	}
	block := map[string]any{"component": "role_list", "props": map[string]any{"num": 12}}
	out := renderRoleListBlock(t, block, rt)
	if !strings.Contains(out, "bili-grid pb-role-list") || !strings.Contains(out, "<card>") {
		t.Fatalf("grid/card missing: %s", out)
	}
	if !strings.Contains(out, "<footer>") {
		t.Fatalf("footer missing: %s", out)
	}
}

func testRoleListEmpty(t *testing.T) {
	out := renderRoleListBlock(t, map[string]any{"component": "role_list"}, RoleListRuntime{})
	if strings.Contains(out, "bili-grid") {
		t.Fatal("grid must be omitted for empty list")
	}
}

func testRoleListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "role/show",
		"regions": {
			"content": [{"component": "role_list", "props": {"num": 12, "by": "time", "order": "desc", "card": "poster-h"}}]
		}
	}`)
	out := s.SanitizePbPage("role/show", page)
	b := blockByComponent(asPage(out), "content", "role_list")
	if b == nil {
		t.Fatal("role_list block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if phpIntCast(props["num"]) != 12 || props["by"] != "time" || props["card"] != "poster-h" {
		t.Fatalf("sanitized props = %v, want num 12 by time card poster-h", props)
	}
}
