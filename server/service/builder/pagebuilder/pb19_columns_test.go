package pagebuilder

import (
	"bytes"
	"io"
	"strings"
	"testing"

	columns "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-columns-template-twig"
)

// TestPB19 is the PB19 entry: it locks the columns component wiring — the
// page-tree -> typed-props -> HTML chain through the columns component — under
// stable sub-test names so `go test -run '^TestPB19$'` selects every case
// instead of matching zero tests.
func TestPB19(t *testing.T) {
	t.Run("seed_renders_columns", testColumnsSeed)
	t.Run("props_defaults", testColumnsDefaults)
	t.Run("props_cols_runtime_override", testColumnsCols)
	t.Run("slots_named_and_positional", testColumnsSlots)
	t.Run("preview_emits_empty_columns", testColumnsPreview)
	t.Run("illegal_props_rejected", testColumnsIllegal)
	t.Run("sanitizer_preserves_columns", testColumnsSanitizerPreserves)
}

func columnsChildRenderer(t *testing.T) columns.BlockRenderer {
	return func(w io.Writer, block columns.Block, path string, preview bool) error {
		t.Helper()
		b, ok := block.(map[string]any)
		if !ok {
			return nil
		}
		_, err := io.WriteString(w, blockComponent(b))
		return err
	}
}

func renderColumnsBlock(t *testing.T, block map[string]any, rt ColumnsRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderColumns(&buf, block, rt); err != nil {
		t.Fatalf("RenderColumns: %v", err)
	}
	return buf.String()
}

func testColumnsSeed(t *testing.T) {
	seed, ok := HomepageSeed("preset-clean")
	if !ok {
		t.Fatal("preset-clean homepage seed missing")
	}
	block := FindColumnsBlock(seed)
	if block == nil {
		t.Fatal("preset-clean seed has no columns block")
	}
	out := renderColumnsBlock(t, block, ColumnsRuntime{Block: columnsChildRenderer(t)})
	if !strings.Contains(out, `class="bili-columns"`) {
		t.Fatalf("seed columns render missing wrapper: %s", out)
	}
	if !strings.Contains(out, `--pb-cols: 8fr 4fr`) {
		t.Fatalf("seed columns missing default cols: %s", out)
	}
	if !strings.Contains(out, `class="bili-columns__col"`) {
		t.Fatalf("seed columns missing column wrappers: %s", out)
	}
}

func testColumnsDefaults(t *testing.T) {
	out := renderColumnsBlock(t, map[string]any{"component": "columns"}, ColumnsRuntime{})
	if !strings.Contains(out, `--pb-cols: 8fr 4fr; --pb-stack-at: 720px;`) {
		t.Fatalf("defaults missing style: %s", out)
	}
}

func testColumnsCols(t *testing.T) {
	block := map[string]any{
		"component": "columns",
		"props":     map[string]any{"cols": []any{6, 3, 3}},
	}
	out := renderColumnsBlock(t, block, ColumnsRuntime{})
	if !strings.Contains(out, `--pb-cols: 6fr 3fr 3fr`) {
		t.Fatalf("cols runtime override missing: %s", out)
	}
}

func testColumnsSlots(t *testing.T) {
	// named form (post-sanitizer).
	named := map[string]any{
		"component": "columns",
		"slots": map[string]any{
			"0": []any{map[string]any{"component": "section"}},
			"1": []any{map[string]any{"component": "rank_list"}},
		},
	}
	out := renderColumnsBlock(t, named, ColumnsRuntime{Block: columnsChildRenderer(t)})
	if !strings.Contains(out, "section") || !strings.Contains(out, "rank_list") {
		t.Fatalf("named slots missing children: %s", out)
	}

	// positional form (raw seed).
	positional := map[string]any{
		"component": "columns",
		"slots": []any{
			[]any{map[string]any{"component": "section"}},
			[]any{map[string]any{"component": "rank_list"}},
		},
	}
	out = renderColumnsBlock(t, positional, ColumnsRuntime{Block: columnsChildRenderer(t)})
	if !strings.Contains(out, "section") || !strings.Contains(out, "rank_list") {
		t.Fatalf("positional slots missing children: %s", out)
	}
}

func testColumnsPreview(t *testing.T) {
	// preview emits every column even when empty (slot 1 has no children).
	block := map[string]any{
		"component": "columns",
		"slots": map[string]any{
			"0": []any{map[string]any{"component": "section"}},
			"1": []any{},
		},
	}
	out := renderColumnsBlock(t, block, ColumnsRuntime{Preview: true, Block: columnsChildRenderer(t)})
	if got := strings.Count(out, `class="bili-columns__col"`); got != 2 {
		t.Fatalf("preview must emit 2 columns, got %d\n%s", got, out)
	}
	// production skips the empty column.
	out = renderColumnsBlock(t, block, ColumnsRuntime{Block: columnsChildRenderer(t)})
	if got := strings.Count(out, `class="bili-columns__col"`); got != 1 {
		t.Fatalf("production must emit 1 column, got %d\n%s", got, out)
	}
}

func testColumnsIllegal(t *testing.T) {
	cases := []map[string]any{
		{"col_left": 0},    // 0 is valid (unset)
		{"col_left": 13},   // out of range
		{"col_right": -1},  // out of range
		{"stack_at": 100},  // below min
		{"cols": []any{0}}, // non-positive
		{"cols": "nope"},   // wrong shape
	}
	valid := cases[0]
	if _, err := ColumnsProps(map[string]any{"component": "columns", "props": valid}); err != nil {
		t.Fatalf("col_left=0 must be valid (unset), got %v", err)
	}
	for _, props := range cases[1:] {
		block := map[string]any{"component": "columns", "props": props}
		var buf bytes.Buffer
		if err := RenderColumns(&buf, block, ColumnsRuntime{}); err == nil {
			t.Fatalf("RenderColumns(%v) = nil error, want rejection", props)
		}
		if buf.Len() != 0 {
			t.Fatalf("RenderColumns(%v) wrote output before rejecting: %q", props, buf.String())
		}
	}
}

func testColumnsSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "vod/detail",
		"regions": {
			"content": [{"component": "columns", "props": {"col_left": 6, "col_right": 6, "stack_at": 720}, "slots": {"0": [{"component": "section"}]}}]
		}
	}`)
	out := s.SanitizePbPage("vod/detail", page)
	b := blockByComponent(asPage(out), "content", "columns")
	if b == nil {
		t.Fatal("columns block dropped from content")
	}
	props, _ := b["props"].(map[string]any)
	if props["col_left"] != 6 || props["col_right"] != 6 || props["stack_at"] != 720 {
		t.Fatalf("sanitized props = %v, want col_left 6 col_right 6 stack_at 720", props)
	}
}
