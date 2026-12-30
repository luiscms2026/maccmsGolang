package pagebuilder

import (
	"io"

	filterchips "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-filter_chips-template-twig"
)

// This file is the pagebuilder runtime entry for the filter_chips component
// (PB45). filter_chips is a list block (palette: false) that renders the
// sub-category chips strip (filter_panel preset vod_type → subtype row). This
// entry bridges the JSON-shaped block ({"component":"filter_chips",
// "props":{"flag":"show"}}) to the typed filterchips component and passes the
// resolved subtype data + URL/active-state resolvers as runtime values.

// FilterChipsRuntime carries the resolved runtime resolvers the filter_chips
// subtype row delegates to.
type FilterChipsRuntime struct {
	// Resolvers carries the subtype data (Types), chip URLs (TypeURL/AllURL),
	// active-state (AllActive/TypeActive), soft-chip (Soft) and label i18n
	// (LangKnown) seams. nil degrades to no output.
	Resolvers *filterchips.Resolvers
}

// FilterChipsProps extracts the filter_chips designer prop (flag) from a
// JSON-shaped block. It is the page-tree -> typed-props bridge.
func FilterChipsProps(block map[string]any) filterchips.Props {
	props, _ := block["props"].(map[string]any)
	var p filterchips.Props
	if props == nil {
		return p
	}
	if v, ok := props["flag"]; ok {
		p.Flag = stringOf(v)
	}
	return p
}

// RenderFilterChips renders one filter_chips block (JSON-shaped) into w using
// the filterchips component. Props are read from block["props"]; rt supplies
// the resolved resolvers. It performs no I/O beyond writing to w.
func RenderFilterChips(w io.Writer, block map[string]any, rt FilterChipsRuntime) error {
	return filterchips.Render(w, filterchips.Config{
		Props:     FilterChipsProps(block),
		Resolvers: rt.Resolvers,
	})
}

// FindFilterChipsBlock returns the first filter_chips block in a page tree
// across all six regions. It returns nil when the page carries no filter_chips
// block.
func FindFilterChipsBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "filter_chips" {
				return b
			}
		}
	}
	return nil
}

// RenderFilterChipsPage renders the filter_chips block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// filter_chips block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without the sub-category strip, not an error.
func RenderFilterChipsPage(w io.Writer, page map[string]any, rt FilterChipsRuntime) (bool, error) {
	block := FindFilterChipsBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderFilterChips(w, block, rt)
}
