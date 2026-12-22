package pagebuilder

import (
	"io"

	cardslisttemplate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-cards_list-template-twig"
)

// This file is the pagebuilder runtime entry for the cards_list component
// (PB70). cards_list is a member block (palette: false) that renders the
// card-key recharge form + usage-record list (data-driven via
// data-mac-user-cards). Its template package already existed; this entry
// bridges the JSON-shaped block ({"component":"cards_list"}) to the typed
// cardslisttemplate component and passes the resolved maccms path/path_tpl as
// runtime values. cards_list has no designer props.

// CardsListRuntime carries the resolved runtime context the cards_list
// template delegates to.
type CardsListRuntime struct {
	// Path is the site base path (maccms.path).
	Path string
	// PathTpl is the theme asset base URL (maccms.path_tpl).
	PathTpl string
}

// RenderCardsList renders one cards_list block (JSON-shaped) into w using the
// cardslisttemplate component. The block has no designer props; rt supplies the
// resolved path/path_tpl. It performs no I/O beyond writing to w.
func RenderCardsList(w io.Writer, block map[string]any, rt CardsListRuntime) error {
	return cardslisttemplate.Render(w, cardslisttemplate.Context{Path: rt.Path, PathTpl: rt.PathTpl})
}

// FindCardsListBlock returns the first cards_list block in a page tree across
// all six regions.
func FindCardsListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "cards_list" {
				return b
			}
		}
	}
	return nil
}

// RenderCardsListPage renders the cards_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderCardsListPage(w io.Writer, page map[string]any, rt CardsListRuntime) (bool, error) {
	block := FindCardsListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderCardsList(w, block, rt)
}
