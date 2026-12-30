package pagebuilder

import (
	"html/template"
	"io"

	userinfopanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_info_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_info_panel component
// (PB83). user_info_panel is a member block (palette: false) that renders the
// member profile-edit panel. Its template package already existed; this entry
// bridges the JSON-shaped block ({"component":"user_info_panel"}) to the typed
// userinfopanel component and passes the resolved member + csrf + channels +
// resolvers as runtime values. user_info_panel has no designer props.

// UserInfoPanelRuntime carries the resolved runtime context and SSR resolvers
// the user_info_panel template delegates to.
type UserInfoPanelRuntime struct {
	// User is the resolved member object.
	User userinfopanel.User
	// CSRFToken is csrf_token for the hidden __token__ input.
	CSRFToken string
	// Channels is the resolved msg_channels() result.
	Channels userinfopanel.MsgChannels
	// URL mirrors mac_url(model).
	URL func(model string) string
	// Avatar renders the shared user_avatar partial.
	Avatar func(uid int64, size int, class, alt string) template.HTML
}

// RenderUserInfoPanel renders one user_info_panel block (JSON-shaped) into w
// using the userinfopanel component. The block has no designer props; rt
// supplies the resolved member, csrf, channels and resolvers.
func RenderUserInfoPanel(w io.Writer, block map[string]any, rt UserInfoPanelRuntime) error {
	return userinfopanel.Render(w, userinfopanel.Config{
		Props:     userinfopanel.DefaultProps(),
		User:      rt.User,
		CSRFToken: rt.CSRFToken,
		Channels:  rt.Channels,
		Resolvers: &userinfopanel.Resolvers{
			URL:    rt.URL,
			Avatar: rt.Avatar,
		},
	})
}

// FindUserInfoPanelBlock returns the first user_info_panel block in a page tree
// across all six regions.
func FindUserInfoPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_info_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserInfoPanelPage renders the user_info_panel block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderUserInfoPanelPage(w io.Writer, page map[string]any, rt UserInfoPanelRuntime) (bool, error) {
	block := FindUserInfoPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserInfoPanel(w, block, rt)
}
