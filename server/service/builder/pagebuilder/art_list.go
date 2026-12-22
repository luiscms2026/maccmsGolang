package pagebuilder

import (
	"io"

	artlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-art_list-template-twig"
)

// This file is the pagebuilder runtime entry for the art_list component (PB41).
// art_list is a list block (palette: false) placed by the scaffold; it builds
// the mac_art query and delegates the article cards/rows/text-cols + empty-state
// + paging to the shared partials. This entry bridges the JSON-shaped block
// ({"component":"art_list","props":{...}}) to the typed artlist component and
// passes the resolved context + items + resolvers as runtime values.

// ArtListRuntime carries the resolved runtime context and SSR resolvers the
// art_list template delegates to.
type ArtListRuntime struct {
	// Context is the current category/paging context (type_id + param filters).
	Context artlist.Context
	// Items is the already-fetched article list (mac_art).
	Items []any
	// Cover resolves mac_type_cover(type_id); nil uses card/ratio props.
	Cover artlist.CoverResolver
	// TypeLayout resolves mac_type_layout(type_id) → "text"/"cover".
	TypeLayout artlist.TypeLayoutResolver
	// LayoutMode resolves mac_layout_mode(layout, items) → "text"/"cover".
	LayoutMode artlist.LayoutModeResolver
	// Card renders one art_book_card (cover grid item).
	Card artlist.CardRenderer
	// Row renders one art_row (text-list item).
	Row artlist.RowRenderer
	// TextCols renders the novel_home_zone_text_cols block (split text column).
	TextCols artlist.TextColsRenderer
	// Empty renders the shared empty_state partial.
	Empty artlist.EmptyRenderer
	// Paging renders the shared paging partial.
	Paging artlist.PagingRenderer
}

// ArtListProps extracts the art_list designer props from a JSON-shaped block. It
// is the page-tree -> typed-props bridge; values are coerced with the
// sanitizer's PHP-cast semantics and the type prop is kept raw (int/float64/
// "current").
func ArtListProps(block map[string]any) artlist.Props {
	props, _ := block["props"].(map[string]any)
	return artListPropsFromMap(props)
}

func artListPropsFromMap(props map[string]any) artlist.Props {
	var p artlist.Props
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
	if v, ok := props["text_only"]; ok {
		p.TextOnly = boolPtrValue(phpBool(v))
	}
	if v, ok := props["list_variant"]; ok {
		p.ListVariant = stringOf(v)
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
	if v, ok := props["col_num"]; ok {
		p.ColNum = phpIntCast(v)
	}
	return p
}

// RenderArtList renders one art_list block (JSON-shaped) into w using the
// artlist component. Props are read from block["props"]; rt supplies the
// resolved context, items and resolvers. It performs no I/O beyond writing to w.
func RenderArtList(w io.Writer, block map[string]any, rt ArtListRuntime) error {
	return artlist.Render(w, artlist.Config{
		Props:   ArtListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &artlist.Resolvers{
			Cover:      rt.Cover,
			TypeLayout: rt.TypeLayout,
			LayoutMode: rt.LayoutMode,
			Card:       rt.Card,
			Row:        rt.Row,
			TextCols:   rt.TextCols,
			Empty:      rt.Empty,
			Paging:     rt.Paging,
		},
	})
}

// FindArtListBlock returns the first art_list block in a page tree across all
// six regions (the scaffold places it in the article list content). It returns
// nil when the page carries no art_list block.
func FindArtListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "art_list" {
				return b
			}
		}
	}
	return nil
}

// RenderArtListPage renders the art_list block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// art_list block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without an article list, not an error.
func RenderArtListPage(w io.Writer, page map[string]any, rt ArtListRuntime) (bool, error) {
	block := FindArtListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderArtList(w, block, rt)
}
