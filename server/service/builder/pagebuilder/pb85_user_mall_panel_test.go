package pagebuilder

import (
	"bytes"
	"strings"
	"testing"

	usermallpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_mall_panel-template-twig"
)

// TestPB85 is the PB85 entry: it locks the user_mall_panel component wiring —
// the page-tree -> typed-props -> HTML chain through the usermallpanel component
// — under stable sub-test names so `go test -run '^TestPB85$'` selects every
// case instead of matching zero tests.
func TestPB85(t *testing.T) {
	t.Run("render_mall", testUserMallPanelRender)
	t.Run("sanitizer_preserves", testUserMallPanelSanitizerPreserves)
}

func renderUserMallPanelBlock(t *testing.T, block map[string]any, rt UserMallPanelRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderUserMallPanel(&buf, block, rt); err != nil {
		t.Fatalf("RenderUserMallPanel: %v", err)
	}
	return buf.String()
}

func testUserMallPanelRender(t *testing.T) {
	rt := UserMallPanelRuntime{
		Goods: []usermallpanel.Goods{
			{ID: 1, Name: "月卡", Type: "vip", Points: 100, Stock: 5},
		},
		Paging:     usermallpanel.Paging{PageTotal: 1, PageCurrent: 1},
		UserPoints: 500,
	}
	block := map[string]any{"component": "user_mall_panel"}
	out := renderUserMallPanelBlock(t, block, rt)
	if !strings.Contains(out, `data-component="user_mall_panel"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "月卡") {
		t.Fatalf("goods missing: %s", out)
	}
	if !strings.Contains(out, "500") {
		t.Fatalf("user points missing: %s", out)
	}
}

func testUserMallPanelSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/mall",
		"regions": {
			"content": [{"component": "user_mall_panel"}]
		}
	}`)
	out := s.SanitizePbPage("user/mall", page)
	b := blockByComponent(asPage(out), "content", "user_mall_panel")
	if b == nil {
		t.Fatal("user_mall_panel block dropped from content")
	}
}
