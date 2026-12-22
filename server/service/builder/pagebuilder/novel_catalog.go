package pagebuilder

import (
	"io"

	novelcatalog "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_catalog-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_catalog component
// (PB53). novel_catalog is a list block that renders the novel channel home
// catalog (tabs / search / sub-category + sort filter card / card list). This
// entry bridges the JSON-shaped block ({"component":"novel_catalog",
// "props":{"num":20,...}}) to the typed novelcatalog component and passes the
// resolved filter context + novel rows + resolvers as runtime values.

// NovelCatalogRuntime carries the resolved runtime context and SSR resolvers
// the novel_catalog template delegates to.
type NovelCatalogRuntime struct {
	// Context is the runtime context (novel_filter + art index/search URLs).
	Context novelcatalog.Context
	// Items is the already-fetched novel list (mac_art).
	Items []novelcatalog.Item
	// Total is res.total (0 falls back to len(Items)).
	Total int
	// TopTypes resolves mac_top_types(2, 16).
	TopTypes func() []novelcatalog.TypeItem
	// SubTypes resolves mac_type({mid:2, parent:tid}).
	SubTypes func(tid int) []novelcatalog.TypeItem
	// Card renders the shared novel_book_row_card partial.
	Card func(w io.Writer, item novelcatalog.Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// NovelCatalogProps extracts the novel_catalog designer props (num / default_by
// / show_search / show_count) from a JSON-shaped block.
func NovelCatalogProps(block map[string]any) novelcatalog.Props {
	props, _ := block["props"].(map[string]any)
	p := novelcatalog.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["default_by"]; ok {
		p.DefaultBy = stringOf(v)
	}
	if v, ok := props["show_search"]; ok {
		p.ShowSearch = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_count"]; ok {
		p.ShowCount = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderNovelCatalog renders one novel_catalog block (JSON-shaped) into w using
// the novelcatalog component. Props are read from block["props"]; rt supplies
// the resolved filter context, novel rows and resolvers.
func RenderNovelCatalog(w io.Writer, block map[string]any, rt NovelCatalogRuntime) error {
	return novelcatalog.Render(w, novelcatalog.Config{
		Props:   NovelCatalogProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Total:   rt.Total,
		Resolvers: &novelcatalog.Resolvers{
			TopTypes: rt.TopTypes,
			SubTypes: rt.SubTypes,
			Card:     rt.Card,
			Footer:   rt.Footer,
		},
	})
}

// FindNovelCatalogBlock returns the first novel_catalog block in a page tree
// across all six regions.
func FindNovelCatalogBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_catalog" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelCatalogPage renders the novel_catalog block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// novel_catalog block.
func RenderNovelCatalogPage(w io.Writer, page map[string]any, rt NovelCatalogRuntime) (bool, error) {
	block := FindNovelCatalogBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelCatalog(w, block, rt)
}
