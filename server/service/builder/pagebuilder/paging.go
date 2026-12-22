package pagebuilder

import (
	"io"

	paging "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-paging-template-twig"
)

// This file is the pagebuilder runtime entry for the paging component (PB59).
// paging is a fragment component (palette: false) that renders the shared
// pagination nav. This entry bridges the JSON-shaped block ({"component":
// "paging","props":{"class":"pg"}}) to the typed paging component and passes
// the resolved mac_paging result + mac_url_page resolver as runtime values.

// PagingRuntime carries the resolved pg data and the mac_url_page resolver.
type PagingRuntime struct {
	// Pg is the resolved mac_paging result.
	Pg paging.Pg
	// URLPage mirrors mac_url_page(page_url, page).
	URLPage func(pageURL string, page int) string
}

// PagingProps extracts the paging designer prop (class) from a JSON-shaped
// block.
func PagingProps(block map[string]any) paging.Props {
	props, _ := block["props"].(map[string]any)
	p := paging.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["class"]; ok {
		p.Class = stringOf(v)
	}
	return p
}

// RenderPaging renders one paging block (JSON-shaped) into w using the paging
// component. Props are read from block["props"]; rt supplies the resolved pg
// and resolver.
func RenderPaging(w io.Writer, block map[string]any, rt PagingRuntime) error {
	return paging.Render(w, paging.Config{
		Props: PagingProps(block),
		Pg:    rt.Pg,
		Resolvers: &paging.Resolvers{
			URLPage: rt.URLPage,
		},
	})
}

// FindPagingBlock returns the first paging block in a page tree across all six
// regions.
func FindPagingBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "paging" {
				return b
			}
		}
	}
	return nil
}

// RenderPagingPage renders the paging block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderPagingPage(w io.Writer, page map[string]any, rt PagingRuntime) (bool, error) {
	block := FindPagingBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPaging(w, block, rt)
}
