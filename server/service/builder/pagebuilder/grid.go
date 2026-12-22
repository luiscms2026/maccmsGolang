package pagebuilder

import (
	"io"

	grid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-grid-template-twig"
)

// This file is the pagebuilder runtime entry for the grid component (PB12).
// grid is a layout palette block (category layout, kind grid, palette: true)
// that the designer drops into a region; its children live in the implicit
// slots.children positional slot. The v11 template delegates each child to the
// shared page_builder/block.twig dispatcher, so this entry bridges the
// JSON-shaped block ({"component":"grid","props":{variant,min},"slots":
// {"children":[...]}}) to the typed grid component and passes the resolved
// block dispatcher + path/preview as runtime values.

// GridRuntime carries the resolved shared block-dispatcher context the grid
// template forwards to each child (pb_path / pb_preview / the block renderer).
type GridRuntime struct {
	// PbPath is the grid block's pb_path; child paths are
	// PbPath + "/children/" + index.
	PbPath string
	// Preview is pb_preview, forwarded to the child renderer.
	Preview bool
	// Block renders one child block via the shared block dispatcher; nil (or a
	// renderer error) yields an empty child slot.
	Block grid.BlockRenderer
}

// GridProps extracts the grid designer props (variant / min) from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; values are coerced with the
// sanitizer's PHP-cast semantics. The variant is left verbatim: the component's
// render falls back to "auto" for an empty/unknown value (the v11
// `props.variant|default('auto')` chain).
func GridProps(block map[string]any) grid.Props {
	props, _ := block["props"].(map[string]any)
	var p grid.Props
	if props == nil {
		return p
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	if v, ok := props["min"]; ok {
		p.Min = stringOf(v)
	}
	return p
}

// GridChildren extracts the slots.children positional slot (the grid's child
// blocks, in order). It returns nil when the block carries no children slot.
func GridChildren(block map[string]any) []any {
	slots, _ := block["slots"].(map[string]any)
	if slots == nil {
		return nil
	}
	children, _ := slots["children"].([]any)
	return children
}

// RenderGrid renders one grid block (JSON-shaped) into w using the grid
// component. Props and children are read from block; rt supplies the block
// dispatcher + path/preview. It performs no I/O beyond writing to w.
func RenderGrid(w io.Writer, block map[string]any, rt GridRuntime) error {
	return grid.Render(w, grid.Config{
		Props:    GridProps(block),
		Children: GridChildren(block),
		PbPath:   rt.PbPath,
		Preview:  rt.Preview,
		Block:    rt.Block,
	})
}

// FindGridBlock returns the first grid block in a page tree across all six
// regions (it is a palette block with no fixed region). It returns nil when the
// page carries no grid block.
func FindGridBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "grid" {
				return b
			}
		}
	}
	return nil
}

// RenderGridPage renders the grid block of a page tree (the preset/page-tree ->
// HTML entry). The bool reports whether the page carried a grid block; false
// means nothing was written (and err is nil), which is a valid outcome for
// pages without a grid layout, not an error.
func RenderGridPage(w io.Writer, page map[string]any, rt GridRuntime) (bool, error) {
	block := FindGridBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderGrid(w, block, rt)
}
