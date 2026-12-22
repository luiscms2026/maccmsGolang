package pagebuilder

import (
	"io"

	livelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-live_list-template-twig"
)

// This file is the pagebuilder runtime entry for the live_list component
// (PB49). live_list is a list block (palette: false) that renders a live-stream
// grid. This entry bridges the JSON-shaped block ({"component":"live_list",
// "props":{"num":8,"paging":false,...}}) to the typed livelist component and
// passes the resolved live streams + shared resolvers as runtime values.

// LiveListRuntime carries the resolved runtime context and SSR resolvers the
// live_list template delegates to.
type LiveListRuntime struct {
	// Context is the runtime context (live_cate_id).
	Context livelist.Context
	// Items is the already-fetched live-stream list (mac_live_list).
	Items []livelist.LiveItem
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p livelist.Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p livelist.Props) string
	// Card renders the shared live_card partial for one item.
	Card func(w io.Writer, item livelist.LiveItem) error
	// Footer renders the shared list_footer partial (empty state / paging).
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// LiveListProps extracts the live_list designer props (num / paging / pageurl /
// cate / card / ratio) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge.
func LiveListProps(block map[string]any) livelist.Props {
	props, _ := block["props"].(map[string]any)
	return liveListPropsFromMap(props)
}

func liveListPropsFromMap(props map[string]any) livelist.Props {
	p := livelist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["cate"]; ok {
		p.Cate = phpIntCast(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	return p
}

// RenderLiveList renders one live_list block (JSON-shaped) into w using the
// livelist component. Props are read from block["props"]; rt supplies the
// resolved live streams and resolvers. It performs no I/O beyond writing to w.
func RenderLiveList(w io.Writer, block map[string]any, rt LiveListRuntime) error {
	return livelist.Render(w, livelist.Config{
		Props:   LiveListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &livelist.Resolvers{
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			Footer:       rt.Footer,
		},
	})
}

// FindLiveListBlock returns the first live_list block in a page tree across all
// six regions. It returns nil when the page carries no live_list block.
func FindLiveListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "live_list" {
				return b
			}
		}
	}
	return nil
}

// RenderLiveListPage renders the live_list block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// live_list block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without the live grid, not an error.
func RenderLiveListPage(w io.Writer, page map[string]any, rt LiveListRuntime) (bool, error) {
	block := FindLiveListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderLiveList(w, block, rt)
}
