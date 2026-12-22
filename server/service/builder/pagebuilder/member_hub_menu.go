package pagebuilder

import (
	"io"

	memberhubmenu "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_hub_menu-template-twig"
)

// This file is the pagebuilder runtime entry for the member_hub_menu component
// (PB73). member_hub_menu is a member block (palette: false) that renders the
// member-center hub menu (nine fixed entries). Its template package already
// existed; this entry bridges the JSON-shaped block
// ({"component":"member_hub_menu","props":{"active":""}}) to the typed
// memberhubmenu component and passes the resolved active slug + URL resolver as
// runtime values.

// MemberHubMenuRuntime carries the resolved active slug and SSR URL resolver
// the member_hub_menu template delegates to.
type MemberHubMenuRuntime struct {
	// Active is the current member hub page slug (p.active / legacy active).
	Active string
	// URL mirrors mac_url(model).
	URL func(model string) string
}

// MemberHubMenuProps extracts the member_hub_menu designer prop (active) from a
// JSON-shaped block.
func MemberHubMenuProps(block map[string]any) memberhubmenu.Props {
	props, _ := block["props"].(map[string]any)
	p := memberhubmenu.Props{}
	if props == nil {
		return p
	}
	if v, ok := props["active"]; ok {
		p.Active = stringOf(v)
	}
	return p
}

// RenderMemberHubMenu renders one member_hub_menu block (JSON-shaped) into w
// using the memberhubmenu component. Props are read from block["props"]; rt
// supplies the resolved active slug and URL resolver.
func RenderMemberHubMenu(w io.Writer, block map[string]any, rt MemberHubMenuRuntime) error {
	return memberhubmenu.Render(w, memberhubmenu.Config{
		Props:  MemberHubMenuProps(block),
		Legacy: memberhubmenu.Legacy{Active: rt.Active},
		Resolvers: &memberhubmenu.Resolvers{
			URL: rt.URL,
		},
	})
}

// FindMemberHubMenuBlock returns the first member_hub_menu block in a page tree
// across all six regions.
func FindMemberHubMenuBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "member_hub_menu" {
				return b
			}
		}
	}
	return nil
}

// RenderMemberHubMenuPage renders the member_hub_menu block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderMemberHubMenuPage(w io.Writer, page map[string]any, rt MemberHubMenuRuntime) (bool, error) {
	block := FindMemberHubMenuBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMemberHubMenu(w, block, rt)
}
