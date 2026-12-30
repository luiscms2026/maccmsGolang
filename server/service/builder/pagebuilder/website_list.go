package pagebuilder

import (
	"io"

	websitelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-website_list-template-twig"
)

// This file is the pagebuilder runtime entry for the website_list component
// (PB66). website_list is a list block (palette: false) that renders a website
// row list. This entry bridges the JSON-shaped block ({"component":
// "website_list","props":{"num":8,...}}) to the typed websitelist component and
// passes the resolved websites + resolvers as runtime values.

// WebsiteListRuntime carries the resolved context and SSR resolvers the
// website_list template delegates to.
type WebsiteListRuntime struct {
	// Context is the current category id.
	Context websitelist.Context
	// Items is the already-fetched website list (mac_website).
	Items []websitelist.Item
	// TypeCover resolves mac_type_cover(type_id).
	TypeCover func(typeID int) *websitelist.TypeCover
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p websitelist.Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p websitelist.Props) string
	// Card renders the shared site_row partial.
	Card func(w io.Writer, item websitelist.Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// WebsiteListProps extracts the website_list designer props (type / num / by /
// order / paging / pageurl / card / ratio) from a JSON-shaped block.
func WebsiteListProps(block map[string]any) websitelist.Props {
	props, _ := block["props"].(map[string]any)
	p := websitelist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["type"]; ok {
		p.Type = v
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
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
	return p
}

// RenderWebsiteList renders one website_list block (JSON-shaped) into w using
// the websitelist component. Props are read from block["props"]; rt supplies
// the resolved websites and resolvers.
func RenderWebsiteList(w io.Writer, block map[string]any, rt WebsiteListRuntime) error {
	return websitelist.Render(w, websitelist.Config{
		Props:   WebsiteListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &websitelist.Resolvers{
			TypeCover:    rt.TypeCover,
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			Footer:       rt.Footer,
		},
	})
}

// FindWebsiteListBlock returns the first website_list block in a page tree
// across all six regions.
func FindWebsiteListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "website_list" {
				return b
			}
		}
	}
	return nil
}

// RenderWebsiteListPage renders the website_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderWebsiteListPage(w io.Writer, page map[string]any, rt WebsiteListRuntime) (bool, error) {
	block := FindWebsiteListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderWebsiteList(w, block, rt)
}
