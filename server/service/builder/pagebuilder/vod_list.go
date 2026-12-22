package pagebuilder

import (
	"html/template"
	"io"

	vodlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-vod_list-template-twig"
)

// This file is the pagebuilder runtime entry for the vod_list component (PB64).
// vod_list is a list block (palette: false) that renders the video list in four
// layouts. This entry bridges the JSON-shaped block ({"component":"vod_list",
// "props":{"num":12,...}}) to the typed vodlist component and passes the
// resolved videos + resolvers as runtime values.

// VodListRuntime carries the resolved context and SSR resolvers the vod_list
// template delegates to.
type VodListRuntime struct {
	// Context is the runtime context (params + cur tid + search mode + relation).
	Context vodlist.Context
	// Items is the already-fetched video list (mac_vod).
	Items []vodlist.Item
	// SearchChild renders the delegated search list (art/manga/actor/website).
	SearchChild func(w io.Writer, mode string, p vodlist.Props) error
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *vodlist.TypeCover
	// CoverClasses / CoverStyle mirror pb_cover_classes/style.
	CoverClasses func(card, ratio string) string
	CoverStyle   func(card, ratio string) string
	// Card renders the shared vod_card partial.
	Card func(w io.Writer, item vodlist.Item) error
	// ListRow renders the shared row-line partial (list render).
	ListRow func(w io.Writer, item vodlist.Item) error
	// ScrollRow renders the shared scroll_row partial.
	ScrollRow func(w io.Writer, content template.HTML, trackClass string, showArrows bool) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
	// Empty renders the shared empty_state partial.
	Empty func(w io.Writer) error
}

// VodListProps extracts the vod_list designer props from a JSON-shaped block.
func VodListProps(block map[string]any) vodlist.Props {
	props, _ := block["props"].(map[string]any)
	p := vodlist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = v
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
	}
	if v, ok := props["render"]; ok {
		p.Render = stringOf(v)
	}
	if v, ok := props["scroll_rows"]; ok {
		p.ScrollRows = phpIntCast(v)
	}
	if v, ok := props["scroll_arrows"]; ok {
		p.ScrollArrows = boolPtrValue(phpBool(v))
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["relation"]; ok {
		p.Relation = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["time"]; ok {
		p.Time = stringOf(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	if v, ok := props["uniform_cover"]; ok {
		p.UniformCover = phpBool(v)
	}
	return p
}

// RenderVodList renders one vod_list block (JSON-shaped) into w using the
// vodlist component. Props are read from block["props"]; rt supplies the
// resolved context, videos and resolvers.
func RenderVodList(w io.Writer, block map[string]any, rt VodListRuntime) error {
	return vodlist.Render(w, vodlist.Config{
		Props:   VodListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &vodlist.Resolvers{
			SearchChild:  rt.SearchChild,
			TypeCover:    rt.TypeCover,
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			ListRow:      rt.ListRow,
			ScrollRow:    rt.ScrollRow,
			Paging:       rt.Paging,
			Empty:        rt.Empty,
		},
	})
}

// FindVodListBlock returns the first vod_list block in a page tree across all
// six regions.
func FindVodListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "vod_list" {
				return b
			}
		}
	}
	return nil
}

// RenderVodListPage renders the vod_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderVodListPage(w io.Writer, page map[string]any, rt VodListRuntime) (bool, error) {
	block := FindVodListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderVodList(w, block, rt)
}
