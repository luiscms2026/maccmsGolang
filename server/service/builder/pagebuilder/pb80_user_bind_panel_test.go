package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	userbindpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_bind_panel-template-twig"
)

// TestPB80 is the PB80 entry: it locks the user_bind_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the userbindpanel component
// — under stable sub-test names so `go test -run '^TestPB80$'` selects every
// case instead of matching zero tests.
func TestPB80(t *testing.T) {
	t.Run("render_bind", testUserBindPanelRender)
	t.Run("sanitizer_preserves", testUserBindPanelSanitizerPreserves)
}

func renderUserBindPanelBlock(t *testing.T, block map[string]any, rt UserBindPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserBindPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserBindPanel: %v", err)
	}
	return buf.String()
}

func testUserBindPanelRender(t *testing.T) {
	rt := UserBindPanelRuntime{
		AC:           "email",
		BindReadonly: true,
		User:         userbindpanel.User{Email: "a@b.com"},
		Channels:     userbindpanel.Channels{Email: true},
		CSRFToken:    "tok",
		URL:          func(model string) string { return "/" + model },
	}
	block := map[string]any{"component": "user_bind_panel"}
	out := renderUserBindPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_bind_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "a@b.com") {
		t.Fatalf("bound email missing: %s", out)
	}
	if !strings.Contains(out, "返回我的资料") {
		t.Fatalf("readonly back link missing: %s", out)
	}
}

func testUserBindPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/bind",
		"regions": {
			"content": [{"component": "user_bind_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/bind", page)
	b := blockByComponent(asPage(out), "content", "user_bind_panel")
	if b == nil {
		t.Fatal("user_bind_panel block dropped from content")
	}
}
