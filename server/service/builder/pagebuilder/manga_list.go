package pagebuilder

import (
	"io"

	mangalist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-manga_list-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_list component
// (PB52). manga_list is a list block (palette: false) that renders a manga
// cover grid/slider. This entry bridges the JSON-shaped block
// ({"component":"manga_list","props":{"num":10,...}}) to the typed mangalist
// component and passes the resolved manga rows + resolvers as runtime values.

// MangaListRuntime carries the resolved runtime context and SSR resolvers the
// manga_list template delegates to.
type MangaListRuntime struct {
	// Context is the runtime context (cur tid + param by/order/class/letter/wd).
	Context mangalist.Context
	// Items is the already-fetched manga list (mac_manga).
	Items []mangalist.Item
	// Total is res.total (0 falls back to len(Items)).
	Total int
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *mangalist.TypeCover
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p mangalist.Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p mangalist.Props) string
	// Card renders the shared manga_card partial.
	Card func(w io.Writer, item mangalist.Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
	// UniformCover is the runtime props.uniform_cover override.
	UniformCover bool
}

// MangaListProps extracts the manga_list designer props from a JSON-shaped
// block. It is the page-tree -> typed-props bridge.
func MangaListProps(block map[string]any) mangalist.Props {
	props, _ := block["props"].(map[string]any)
	return mangaListPropsFromMap(props)
}

func mangaListPropsFromMap(props map[string]any) mangalist.Props {
	p := mangalist.DefaultProps()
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
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	if v, ok := props["empty_title"]; ok {
		p.EmptyTitle = stringOf(v)
	}
	if v, ok := props["empty_title_lang"]; ok {
		p.EmptyTitleLang = stringOf(v)
	}
	return p
}

// RenderMangaList renders one manga_list block (JSON-shaped) into w using the
// mangalist component. Props are read from block["props"]; rt supplies the
// resolved manga rows and resolvers. It performs no I/O beyond writing to w.
func RenderMangaList(w io.Writer, block map[string]any, rt MangaListRuntime) error {
	p := MangaListProps(block)
	p.UniformCover = rt.UniformCover
	return mangalist.Render(w, mangalist.Config{
		Props:   p,
		Context: rt.Context,
		Items:   rt.Items,
		Total:   rt.Total,
		Resolvers: &mangalist.Resolvers{
			TypeCover:    rt.TypeCover,
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			Footer:       rt.Footer,
		},
	})
}

// FindMangaListBlock returns the first manga_list block in a page tree across
// all six regions. It returns nil when the page carries no manga_list block.
func FindMangaListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_list" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaListPage renders the manga_list block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// manga_list block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without the manga grid, not an error.
func RenderMangaListPage(w io.Writer, page map[string]any, rt MangaListRuntime) (bool, error) {
	block := FindMangaListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaList(w, block, rt)
}
