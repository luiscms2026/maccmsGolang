package pagebuilder

import (
	"io"

	usercashpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_cash_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_cash_panel component
// (PB81). user_cash_panel is a member block (palette: false) that renders the
// member cash-withdraw panel (data-driven via data-api-base). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"user_cash_panel"}) to the typed usercashpanel component and
// passes the resolved maccms.path as a runtime value. user_cash_panel has no
// designer props.

// UserCashPanelRuntime carries the resolved runtime context the user_cash_panel
// template delegates to.
type UserCashPanelRuntime struct {
	// Path is the site base path (maccms.path); data-api-base = path + "api.php".
	Path string
}

// RenderUserCashPanel renders one user_cash_panel block (JSON-shaped) into w
// using the usercashpanel component. The block has no designer props; rt
// supplies the resolved path. It performs no I/O beyond writing to w.
func RenderUserCashPanel(w io.Writer, block map[string]any, rt UserCashPanelRuntime) error {
	return usercashpanel.Render(w, usercashpanel.Config{Props: usercashpanel.DefaultProps(), Path: rt.Path})
}

// FindUserCashPanelBlock returns the first user_cash_panel block in a page tree
// across all six regions.
func FindUserCashPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_cash_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserCashPanelPage renders the user_cash_panel block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderUserCashPanelPage(w io.Writer, page map[string]any, rt UserCashPanelRuntime) (bool, error) {
	block := FindUserCashPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserCashPanel(w, block, rt)
}
