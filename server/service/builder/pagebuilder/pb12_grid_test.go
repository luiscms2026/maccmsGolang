package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	grid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-grid-template-twig"
)

// TestPB12 is the PB12 entry: it locks the grid component wiring — the
// page-tree -> typed-props -> HTML chain through the grid component — under
// stable sub-test names so `go test -run '^TestPB12$'` selects every case
// instead of matching zero tests.
func TestPB12(t *testing.T) {
	t.Run("props_defaults_auto", testGridDefaults)
	t.Run("rankmods_variant_wraps_children", testGridRankmods)
	t.Run("unknown_variant_coerces_auto", testGridUnknownVariant)
	t.Run("children_render_in_order", testGridChildren)
	t.Run("min_custom_property", testGridMin)
	t.Run("sanitizer_preserves_grid", testGridSanitizerPreserves)
}

// gridBlockRenderer returns a block renderer that emits the child block's
// component name as a placeholder (the shared dispatcher's escaped output is
// an SSR concern; this test stub only proves the path/preview forwarding).
func gridBlockRenderer(t *testing.T) grid.BlockRenderer {
	return func(w io.Writer, child grid.Item, path string, preview bool) error {
		t.Helper()
		b, ok := child.(map[string]any)
		if !ok {
			return nil
		}
		_, err := io.WriteString(w, blockComponent(b))
		return err
	}
}

func renderGridBlock(t *testing.T, block map[string]any, rt GridRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderGrid(&buf, block, rt); err != nil {
		t.Fatalf("RenderGrid: %v", err)
	}
	return buf.String()
}

func testGridDefaults(t *testing.T) {
	out := renderGridBlock(t, map[string]any{"component": "grid"}, GridRuntime{})
	if !strings.Contains(out, `class="pb-grid--auto"`) {
		t.Fatalf("defaults: missing auto wrapper: %s", out)
	}
	if !strings.Contains(out, `--pb-grid-min: 280px`) {
		t.Fatalf("defaults: missing default min 280px: %s", out)
	}
	if strings.Contains(out, "bili-rankmods") {
		t.Fatal("defaults: must not render rankmods")
	}
}

func testGridRankmods(t *testing.T) {
	block := map[string]any{
		"component": "grid",
		"props":     map[string]any{"variant": "rankmods"},
		"slots": map[string]any{
			"children": []any{
				map[string]any{"component": "rank_card"},
				map[string]any{"component": "rank_card"},
			},
		},
	}
	out := renderGridBlock(t, block, GridRuntime{Block: gridBlockRenderer(t)})
	if !strings.Contains(out, `class="bili-rankmods pb-grid--rankmods"`) {
		t.Fatalf("rankmods: missing wrapper: %s", out)
	}
	if got := strings.Count(out, `class="bili-rankmods__item"`); got != 2 {
		t.Fatalf("rankmods: expected 2 wrapped children, got %d\n%s", got, out)
	}
}

func testGridUnknownVariant(t *testing.T) {
	// an unknown variant falls through to the auto branch (v11 `{% if variant
	// == 'rankmods' %}`).
	out := renderGridBlock(t, map[string]any{"component": "grid", "props": map[string]any{"variant": "hero"}}, GridRuntime{})
	if !strings.Contains(out, `class="pb-grid--auto"`) {
		t.Fatalf("unknown variant must render auto: %s", out)
	}
}

func testGridChildren(t *testing.T) {
	block := map[string]any{
		"component": "grid",
		"slots": map[string]any{
			"children": []any{
				map[string]any{"component": "vod_list"},
				map[string]any{"component": "rank_list"},
			},
		},
	}
	out := renderGridBlock(t, block, GridRuntime{PbPath: "/grid/0", Block: gridBlockRenderer(t)})
	// children render in order, directly in the auto branch.
	if !strings.Contains(out, "vod_list") || !strings.Contains(out, "rank_list") {
		t.Fatalf("children missing from render: %s", out)
	}
	if strings.Index(out, "vod_list") > strings.Index(out, "rank_list") {
		t.Fatal("children must render in slot order")
	}
}

func testGridMin(t *testing.T) {
	out := renderGridBlock(t, map[string]any{"component": "grid", "props": map[string]any{"min": "16rem"}}, GridRuntime{})
	if !strings.Contains(out, `--pb-grid-min: 16rem`) {
		t.Fatalf("custom min missing: %s", out)
	}
}

func testGridSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "grid", "props": {"variant": "auto", "min": "280px"}, "slots": {"children": [{"component": "vod_list"}]}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	blocks := regionBlocksOf(asPage(out), "content")
	if len(blocks) != 1 {
		t.Fatalf("content blocks = %d, want 1 (grid preserved)", len(blocks))
	}
	b, _ := blocks[0].(map[string]any)
	if b["component"] != "grid" {
		t.Fatalf("component = %v, want grid", b["component"])
	}
	props, _ := b["props"].(map[string]any)
	if props["variant"] != "auto" || props["min"] != "280px" {
		t.Fatalf("sanitized props = %v, want variant auto min 280px", props)
	}
}
