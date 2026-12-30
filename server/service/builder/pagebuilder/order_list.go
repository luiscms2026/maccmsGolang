package pagebuilder

import (
	"io"

	orderlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-order_list-template-twig"
)

// This file is the pagebuilder runtime entry for the order_list component
// (PB77). order_list is a member block (palette: false) that renders the member
// recharge-order list (data-driven via data-mac-user-orders). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"order_list"}) to the typed orderlist component and passes the
// resolved maccms path/path_tpl as runtime values. order_list has no designer
// props.

// OrderListRuntime carries the resolved runtime context the order_list template
// delegates to.
type OrderListRuntime struct {
	// Path is the site base path (maccms.path).
	Path string
	// PathTpl is the theme asset base URL (maccms.path_tpl).
	PathTpl string
}

// RenderOrderList renders one order_list block (JSON-shaped) into w using the
// orderlist component. The block has no designer props; rt supplies the
// resolved path/path_tpl. It performs no I/O beyond writing to w.
func RenderOrderList(w io.Writer, block map[string]any, rt OrderListRuntime) error {
	return orderlist.Render(w, orderlist.Config{Props: orderlist.DefaultProps(), Path: rt.Path, PathTpl: rt.PathTpl})
}

// FindOrderListBlock returns the first order_list block in a page tree across
// all six regions.
func FindOrderListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "order_list" {
				return b
			}
		}
	}
	return nil
}

// RenderOrderListPage renders the order_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderOrderListPage(w io.Writer, page map[string]any, rt OrderListRuntime) (bool, error) {
	block := FindOrderListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderOrderList(w, block, rt)
}
