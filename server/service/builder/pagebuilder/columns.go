package pagebuilder

import (
	"fmt"
	"io"
	"strconv"

	columns "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-columns-template-twig"
)

// This file is the pagebuilder runtime entry for the columns component (PB19).
// columns is a structural layout block (palette: false) placed by the scaffold
// / seed into the content region, with its children in the positional "0"/"1"
// slots (or a positional array in the raw seed). This entry bridges the
// JSON-shaped block ({"component":"columns","props":{col_left,col_right,
// stack_at,cols},"slots":{...}}) to the typed columns component and passes the
// resolved child-block renderer + path/preview as runtime values.

// ColumnsRuntime carries the resolved shared block-dispatcher context the
// columns template forwards to each child (pb_path / pb_preview / the block
// renderer).
type ColumnsRuntime struct {
	// Preview is pb_preview: when true every column is emitted (even empty);
	// in production only non-empty columns are emitted.
	Preview bool
	// Path is the columns block's pb_path; child paths are Path + "/" + i + "/" + j.
	Path string
	// Block renders one child block via the shared block dispatcher; nil (or a
	// renderer error) yields an empty child slot.
	Block columns.BlockRenderer
}

// ColumnsProps extracts the columns designer props (col_left / col_right /
// stack_at, plus the runtime compat cols) from a JSON-shaped block. It is the
// page-tree -> typed-props bridge; values are coerced with the sanitizer's
// PHP-cast semantics and validated (an out-of-range fraction/stack_at or a
// non-positive cols value is rejected).
func ColumnsProps(block map[string]any) (columns.Props, error) {
	props, _ := block["props"].(map[string]any)
	return columnsPropsFromMap(props)
}

func columnsPropsFromMap(props map[string]any) (columns.Props, error) {
	var p columns.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["col_left"]; ok {
		p.ColLeft = phpIntCast(v)
	}
	if v, ok := props["col_right"]; ok {
		p.ColRight = phpIntCast(v)
	}
	if v, ok := props["stack_at"]; ok {
		p.StackAt = phpIntCast(v)
	}
	if v, ok := props["cols"]; ok {
		cols, err := intSliceOf(v)
		if err != nil {
			return p, fmt.Errorf("columns: cols: %w", err)
		}
		p.Cols = cols
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// ColumnsSlots extracts the positional column slots (column index -> child
// blocks) from a JSON-shaped block. It accepts both the post-sanitizer named
// form ({"0": [...], "1": [...]}) and the raw-seed positional form
// ([[...], [...]]). It returns nil when the block carries no slots.
func ColumnsSlots(block map[string]any) [][]columns.Block {
	raw, _ := block["slots"]
	if raw == nil {
		return nil
	}
	switch s := raw.(type) {
	case map[string]any:
		out := make([][]columns.Block, 0, len(s))
		for i := 0; i < len(s); i++ {
			children, _ := s[strconv.Itoa(i)].([]any)
			out = append(out, children)
		}
		return out
	case []any:
		out := make([][]columns.Block, 0, len(s))
		for _, c := range s {
			children, _ := c.([]any)
			out = append(out, children)
		}
		return out
	default:
		return nil
	}
}

// RenderColumns renders one columns block (JSON-shaped) into w using the
// columns component. Props and slots are read from block; rt supplies the child
// renderer + path/preview. It performs no I/O beyond writing to w.
func RenderColumns(w io.Writer, block map[string]any, rt ColumnsRuntime) error {
	props, err := ColumnsProps(block)
	if err != nil {
		return err
	}
	return columns.Render(w, columns.Config{
		Props:   props,
		Preview: rt.Preview,
		Slots:   ColumnsSlots(block),
		Path:    rt.Path,
		Block:   rt.Block,
	})
}

// FindColumnsBlock returns the first columns block in a page tree across all
// six regions (the scaffold/seed places it in content). It returns nil when the
// page carries no columns block.
func FindColumnsBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "columns" {
				return b
			}
		}
	}
	return nil
}

// RenderColumnsPage renders the columns block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// columns block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without a columns layout, not an error.
func RenderColumnsPage(w io.Writer, page map[string]any, rt ColumnsRuntime) (bool, error) {
	block := FindColumnsBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderColumns(w, block, rt)
}
