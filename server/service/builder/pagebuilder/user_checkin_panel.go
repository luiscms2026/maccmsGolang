package pagebuilder

import (
	"io"

	usercheckinpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_checkin_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_checkin_panel
// component (PB82). user_checkin_panel is a member block (palette: false) that
// renders the member daily-checkin panel. Its template package already existed;
// this entry bridges the JSON-shaped block ({"component":"user_checkin_panel"})
// to the typed usercheckinpanel component and passes the resolved user id +
// path_tpl + resolvers as runtime values. user_checkin_panel has no designer
// props.

// UserCheckinPanelRuntime carries the resolved runtime context and SSR
// resolvers the user_checkin_panel template delegates to.
type UserCheckinPanelRuntime struct {
	// UserID is user.user_id (the avatar uid; 0 = guest).
	UserID int64
	// PathTpl is maccms.path_tpl (the theme asset base URL).
	PathTpl string
	// Portrait mirrors mac_get_user_portrait(uid).
	Portrait func(uid int64) string
	// ThemeAvatar mirrors mac_theme_design().default_avatar.
	ThemeAvatar func() string
	// ImgURL mirrors mac_url_img.
	ImgURL func(string) string
}

// RenderUserCheckinPanel renders one user_checkin_panel block (JSON-shaped)
// into w using the usercheckinpanel component. The block has no designer props;
// rt supplies the resolved user id, path_tpl and resolvers.
func RenderUserCheckinPanel(w io.Writer, block map[string]any, rt UserCheckinPanelRuntime) error {
	return usercheckinpanel.Render(w, usercheckinpanel.Config{
		Props:   usercheckinpanel.DefaultProps(),
		UserID:  rt.UserID,
		PathTpl: rt.PathTpl,
		Resolvers: &usercheckinpanel.Resolvers{
			Portrait:    rt.Portrait,
			ThemeAvatar: rt.ThemeAvatar,
			ImgURL:      rt.ImgURL,
		},
	})
}

// FindUserCheckinPanelBlock returns the first user_checkin_panel block in a
// page tree across all six regions.
func FindUserCheckinPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_checkin_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserCheckinPanelPage renders the user_checkin_panel block of a page
// tree (the preset/page-tree -> HTML entry).
func RenderUserCheckinPanelPage(w io.Writer, page map[string]any, rt UserCheckinPanelRuntime) (bool, error) {
	block := FindUserCheckinPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserCheckinPanel(w, block, rt)
}
