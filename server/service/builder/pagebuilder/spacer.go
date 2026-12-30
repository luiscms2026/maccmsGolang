package pagebuilder

import (
	"io"

	spacer "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-spacer-template-twig"
)

// This file is the pagebuilder runtime entry for the spacer component (PB23).
// spacer is a designer palette block (kind spacer) with a single size prop and
// no data source. This entry bridges the JSON-shaped block
// ({"component":"spacer","props":{size}}) to the typed spacer component.

// SpacerProps extracts the spacer designer prop (size) from a JSON-shaped block.
// It is the page-tree -> typed-props bridge; the value is coerced with the
// sanitizer's PHP-cast semantics. An empty/unknown size is coerced by the
// component's render to the md height (24px), matching the v11
// `heights[size]|default('24px')` chain.
func SpacerProps(block map[string]any) spacer.Props {
	props, _ := block["props"].(map[string]any)
	var p spacer.Props
	if props == nil {
		return p
	}
	if v, ok := props["size"]; ok {
		p.Size = stringOf(v)
	}
	return p
}

// RenderSpacer renders one spacer block (JSON-shaped) into w using the spacer
// component. It performs no I/O beyond writing to w.
func RenderSpacer(w io.Writer, block map[string]any) error {
	return spacer.Render(w, SpacerProps(block))
}

// FindSpacerBlock returns the first spacer block in a page tree across all six
// regions (it is a palette block with no fixed region). It returns nil when the
// page carries no spacer block.
func FindSpacerBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "spacer" {
				return b
			}
		}
	}
	return nil
}

// RenderSpacerPage renders the spacer block of a page tree (the preset/page-tree
// -> HTML entry). The bool reports whether the page carried a spacer block;
// false means nothing was written (and err is nil), which is a valid outcome
// for pages without a spacer, not an error.
func RenderSpacerPage(w io.Writer, page map[string]any) (bool, error) {
	block := FindSpacerBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderSpacer(w, block)
}
