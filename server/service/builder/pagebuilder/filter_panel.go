package pagebuilder

import (
	"io"

	filterpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-filter_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the filter_panel component
// (PB46). filter_panel is a list block (palette: false) that renders the
// unified list/detail filter (preset rows / advanced panel / reset link). This
// entry bridges the JSON-shaped block ({"component":"filter_panel",
// "props":{"preset":"vod_show"}}) to the typed filterpanel component and passes
// the resolved option data + URL/active-state resolvers as runtime values.

// FilterPanelRuntime carries the resolved runtime rows overrides and SSR
// resolvers the filter_panel template delegates to.
type FilterPanelRuntime struct {
	// Resolvers carries the option data (FieldItems/SubtypeItems/TopTypeItems),
	// chip URLs (RowURL/LinkURL/TypeURL/AllURL/MapIndexResetURL), active-state
	// (AllActive/TypeActive), Param/Obj and label i18n (LangKnown) seams. nil
	// degrades to no output.
	Resolvers *filterpanel.Resolvers
	// The following are runtime-injected props.rows overrides merged onto the
	// block's designer props (preset / show_letter).
	Rows           []filterpanel.Row
	AdvancedRows   []filterpanel.Row
	AdvancedFields []string
	MoreToggle     bool
	ResetURL       string
	WrapperClass   string
}

// FilterPanelProps extracts the filter_panel designer props (preset /
// show_letter) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge.
func FilterPanelProps(block map[string]any) filterpanel.Props {
	props, _ := block["props"].(map[string]any)
	var p filterpanel.Props
	if props == nil {
		return p
	}
	if v, ok := props["preset"]; ok {
		p.Preset = stringOf(v)
	}
	if v, ok := props["show_letter"]; ok {
		p.ShowLetter = phpBool(v)
	}
	return p
}

// RenderFilterPanel renders one filter_panel block (JSON-shaped) into w using
// the filterpanel component. Props are read from block["props"] and merged
// with rt's runtime rows overrides; rt supplies the resolved resolvers. It
// performs no I/O beyond writing to w.
func RenderFilterPanel(w io.Writer, block map[string]any, rt FilterPanelRuntime) error {
	p := FilterPanelProps(block)
	p.Rows = rt.Rows
	p.AdvancedRows = rt.AdvancedRows
	p.AdvancedFields = rt.AdvancedFields
	p.MoreToggle = rt.MoreToggle
	p.ResetURL = rt.ResetURL
	p.WrapperClass = rt.WrapperClass
	return filterpanel.Render(w, filterpanel.Config{
		Props:     p,
		Resolvers: rt.Resolvers,
	})
}

// FindFilterPanelBlock returns the first filter_panel block in a page tree
// across all six regions. It returns nil when the page carries no filter_panel
// block.
func FindFilterPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "filter_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderFilterPanelPage renders the filter_panel block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// filter_panel block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a filter, not an error.
func RenderFilterPanelPage(w io.Writer, page map[string]any, rt FilterPanelRuntime) (bool, error) {
	block := FindFilterPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderFilterPanel(w, block, rt)
}
