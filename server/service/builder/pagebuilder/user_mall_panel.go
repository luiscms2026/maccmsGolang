package pagebuilder

import (
	"io"

	usermallpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_mall_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_mall_panel component
// (PB85). user_mall_panel is a member block (palette: false) that renders the
// member coin-mall panel (goods list + tabs + pager). Its template package
// already existed; this entry bridges the JSON-shaped block
// ({"component":"user_mall_panel"}) to the typed usermallpanel component and
// passes the resolved goods + paging + params + urls as runtime values.
// user_mall_panel has no designer props.

// UserMallPanelRuntime carries the resolved runtime goods/paging/params/urls the
// user_mall_panel template delegates to.
type UserMallPanelRuntime struct {
	// Goods is the controller-assigned goods list.
	Goods []usermallpanel.Goods
	// Paging is the __PAGING__ object.
	Paging usermallpanel.Paging
	// Type is param.type (the active goods filter).
	Type string
	// Page is param.page (default "1").
	Page string
	// Limit is param.limit (default 20).
	Limit int
	// UserPoints is user.user_points.
	UserPoints int
	// URLs are the resolved route URLs.
	URLs usermallpanel.URLs
}

// RenderUserMallPanel renders one user_mall_panel block (JSON-shaped) into w
// using the usermallpanel component. The block has no designer props; rt
// supplies the resolved goods, paging, params and urls.
func RenderUserMallPanel(w io.Writer, block map[string]any, rt UserMallPanelRuntime) error {
	return usermallpanel.Render(w, usermallpanel.Config{
		Props:      usermallpanel.DefaultProps(),
		Goods:      rt.Goods,
		Paging:     rt.Paging,
		Type:       rt.Type,
		Page:       rt.Page,
		Limit:      rt.Limit,
		UserPoints: rt.UserPoints,
		URLs:       rt.URLs,
	})
}

// FindUserMallPanelBlock returns the first user_mall_panel block in a page tree
// across all six regions.
func FindUserMallPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_mall_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserMallPanelPage renders the user_mall_panel block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderUserMallPanelPage(w io.Writer, page map[string]any, rt UserMallPanelRuntime) (bool, error) {
	block := FindUserMallPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserMallPanel(w, block, rt)
}
