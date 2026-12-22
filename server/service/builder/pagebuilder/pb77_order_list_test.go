package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB77 is the PB77 entry: it locks the order_list component wiring — the
// page-tree -> typed-props -> HTML chain through the orderlist component —
// under stable sub-test names so `go test -run '^TestPB77$'` selects every case
// instead of matching zero tests.
func TestPB77(t *testing.T) {
	t.Run("render_orders", testOrderListRender)
	t.Run("default_path", testOrderListDefaultPath)
	t.Run("sanitizer_preserves", testOrderListSanitizerPreserves)
}

func renderOrderListBlock(t *testing.T, block map[string]any, rt OrderListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderOrderList(&buf, block, rt); err != nil {
		t.Fatalf("RenderOrderList: %v", err)
	}
	return buf.String()
}

func testOrderListRender(t *testing.T) {
	rt := OrderListRuntime{Path: "/", PathTpl: "/theme/"}
	block := map[string]any{"component": "order_list"}
	out := renderOrderListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="order_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Fatalf("api base missing: %s", out)
	}
	if !strings.Contains(out, `src="/theme/page-builder-components/order_list/script.js"`) {
		t.Fatalf("script src missing: %s", out)
	}
}

func testOrderListDefaultPath(t *testing.T) {
	out := renderOrderListBlock(t, map[string]any{"component": "order_list"}, OrderListRuntime{})
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Fatalf("default api base missing: %s", out)
	}
}

func testOrderListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/orders",
		"regions": {
			"content": [{"component": "order_list"}]
		}
	}`)
	out := s.SanitizePbPage("user/orders", page)
	b := blockByComponent(asPage(out), "content", "order_list")
	if b == nil {
		t.Fatal("order_list block dropped from content")
	}
}
