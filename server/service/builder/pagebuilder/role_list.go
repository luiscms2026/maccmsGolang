package pagebuilder

import (
	"io"

	rolelist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-role_list-template-twig"
)

// This file is the pagebuilder runtime entry for the role_list component
// (PB61). role_list is a list block (palette: false) that renders a role cover
// grid. This entry bridges the JSON-shaped block ({"component":"role_list",
// "props":{"num":12,...}}) to the typed rolelist component and passes the
// resolved roles + resolvers as runtime values.

// RoleListRuntime carries the resolved roles and SSR resolvers the role_list
// template delegates to.
type RoleListRuntime struct {
	// Items is the already-fetched role list (mac_role).
	Items []rolelist.Item
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p rolelist.Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p rolelist.Props) string
	// Card renders the shared role_card partial.
	Card func(w io.Writer, item rolelist.Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// RoleListProps extracts the role_list designer props (num / by / order /
// paging / pageurl / card / ratio) from a JSON-shaped block.
func RoleListProps(block map[string]any) rolelist.Props {
	props, _ := block["props"].(map[string]any)
	p := rolelist.DefaultProps()
	if props == nil {
		return p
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

// RenderRoleList renders one role_list block (JSON-shaped) into w using the
// rolelist component. Props are read from block["props"]; rt supplies the
// resolved roles and resolvers.
func RenderRoleList(w io.Writer, block map[string]any, rt RoleListRuntime) error {
	return rolelist.Render(w, rolelist.Config{
		Props: RoleListProps(block),
		Items: rt.Items,
		Resolvers: &rolelist.Resolvers{
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			Footer:       rt.Footer,
		},
	})
}

// FindRoleListBlock returns the first role_list block in a page tree across all
// six regions.
func FindRoleListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "role_list" {
				return b
			}
		}
	}
	return nil
}

// RenderRoleListPage renders the role_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderRoleListPage(w io.Writer, page map[string]any, rt RoleListRuntime) (bool, error) {
	block := FindRoleListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderRoleList(w, block, rt)
}
