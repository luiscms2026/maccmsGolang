package pagebuilder

import (
	"io"

	novelgenrenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-novel_genre_nav-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_genre_nav component
// (PB54). novel_genre_nav is a list block (palette: false, palette_inject: true)
// that renders the novel channel capsule tab strip. This entry bridges the
// JSON-shaped block ({"component":"novel_genre_nav","props":{"num":16,...}})
// to the typed novelgenrenav component and passes the resolved type data + URL
// resolvers as runtime values.

// NovelGenreNavRuntime carries the resolved context and SSR resolvers the
// novel_genre_nav template delegates to.
type NovelGenreNavRuntime struct {
	// Context is the current category id (cur_tid / cur_pid).
	Context novelgenrenav.Context
	// Active is the runtime props.active override.
	Active string
	// TopTypes resolves mac_top_types(2, max).
	TopTypes func(max int) []novelgenrenav.TypeItem
	// TypeURL resolves mac_url_type(t, {}, 'show').
	TypeURL func(t novelgenrenav.TypeItem) string
	// AllURL is the resolved 全部 href.
	AllURL func() string
	// IndexURL resolves mac_url('art/index').
	IndexURL func() string
	// ModuleLabel resolves mac_module_label(2).
	ModuleLabel func() novelgenrenav.ModuleLabel
}

// NovelGenreNavProps extracts the novel_genre_nav designer props (num /
// more_url / tabs_from_types) from a JSON-shaped block.
func NovelGenreNavProps(block map[string]any) novelgenrenav.Props {
	props, _ := block["props"].(map[string]any)
	p := novelgenrenav.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["more_url"]; ok {
		p.MoreURL = stringOf(v)
	}
	if v, ok := props["tabs_from_types"]; ok {
		p.TabsFromTypes = phpBool(v)
	}
	return p
}

// RenderNovelGenreNav renders one novel_genre_nav block (JSON-shaped) into w
// using the novelgenrenav component. Props are read from block["props"]; rt
// supplies the resolved context and resolvers.
func RenderNovelGenreNav(w io.Writer, block map[string]any, rt NovelGenreNavRuntime) error {
	p := NovelGenreNavProps(block)
	p.Active = rt.Active
	return novelgenrenav.Render(w, novelgenrenav.Config{
		Props:   p,
		Context: rt.Context,
		Resolvers: &novelgenrenav.Resolvers{
			TopTypes:    rt.TopTypes,
			TypeURL:     rt.TypeURL,
			AllURL:      rt.AllURL,
			IndexURL:    rt.IndexURL,
			ModuleLabel: rt.ModuleLabel,
		},
	})
}

// FindNovelGenreNavBlock returns the first novel_genre_nav block in a page tree
// across all six regions.
func FindNovelGenreNavBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_genre_nav" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelGenreNavPage renders the novel_genre_nav block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderNovelGenreNavPage(w io.Writer, page map[string]any, rt NovelGenreNavRuntime) (bool, error) {
	block := FindNovelGenreNavBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelGenreNav(w, block, rt)
}
