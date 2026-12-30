package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestPB68 is the PB68 entry: it locks the auth_page component wiring — the
// page-tree -> typed-props -> HTML chain through the authpage component — under
// stable sub-test names so `go test -run '^TestPB68$'` selects every case
// instead of matching zero tests.
func TestPB68(t *testing.T) {
	t.Run("props_panel", testAuthPageProps)
	t.Run("render_page", testAuthPageRender)
	t.Run("sanitizer_preserves", testAuthPageSanitizerPreserves)
}

func renderAuthPageBlock(t *testing.T, block map[string]any, rt AuthPageRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderAuthPage(&buf, block, rt); err != nil {
		t.Fatalf("RenderAuthPage: %v", err)
	}
	return buf.String()
}

func testAuthPageProps(t *testing.T) {
	block := map[string]any{"component": "auth_page", "props": map[string]any{"panel": "findpass", "layout": "center", "show_hero": false}}
	p := AuthPageProps(block)
	if p.Panel != "findpass" || p.Layout != "center" || p.ShowHero == nil || *p.ShowHero != false {
		t.Fatalf("props = %+v, want panel findpass layout center show_hero false", p)
	}
	// absent props -> defaults (panel login, layout split, show_hero true).
	if p := AuthPageProps(map[string]any{"component": "auth_page"}); p.Panel != "login" || p.Layout != "split" {
		t.Fatalf("absent props = %+v, want defaults", p)
	}
}

func testAuthPageRender(t *testing.T) {
	rt := AuthPageRuntime{
		AuthForm: func(w io.Writer, expandInvite bool) error {
			_, err := w.Write([]byte("<authform/>"))
			return err
		},
	}
	block := map[string]any{"component": "auth_page", "props": map[string]any{"panel": "login"}}
	out := renderAuthPageBlock(t, block, rt)
	if !strings.Contains(out, `data-auth-page`) || !strings.Contains(out, "<authform/>") {
		t.Fatalf("page missing: %s", out)
	}
	if !strings.Contains(out, `data-auth-page-panel="findpass" hidden`) {
		t.Fatalf("findpass panel must be hidden: %s", out)
	}
}

func testAuthPageSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "member/login",
		"regions": {
			"content": [{"component": "auth_page", "props": {"panel": "login", "layout": "split", "show_hero": true}}]
		}
	}`)
	out := s.SanitizePbPage("member/login", page)
	b := blockByComponent(asPage(out), "content", "auth_page")
	if b == nil {
		t.Fatal("auth_page block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["panel"] != "login" || props["layout"] != "split" {
		t.Fatalf("sanitized props = %v, want panel login layout split", props)
	}
}
