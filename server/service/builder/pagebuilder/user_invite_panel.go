package pagebuilder

import (
	"io"

	userinvitepanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_invite_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_invite_panel
// component (PB84). user_invite_panel is a member block (palette: false) that
// renders the member invite panel (invite code / links / total). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"user_invite_panel"}) to the typed userinvitepanel component
// and passes the resolved invite data + URL resolver as runtime values.
// user_invite_panel has no designer props.

// UserInvitePanelRuntime carries the resolved runtime invite data and SSR
// resolver the user_invite_panel template delegates to.
type UserInvitePanelRuntime struct {
	// Path is the site base path (maccms.path).
	Path string
	// InviteCode is the member's own invite code.
	InviteCode string
	// InviteLinkUID is the UID promotion link.
	InviteLinkUID string
	// InviteLinkCode is the invite-code promotion link.
	InviteLinkCode string
	// Total is the invitee count.
	Total int64
	// URL mirrors mac_url(model).
	URL func(model string) string
}

// RenderUserInvitePanel renders one user_invite_panel block (JSON-shaped) into
// w using the userinvitepanel component. The block has no designer props; rt
// supplies the resolved invite data and resolver.
func RenderUserInvitePanel(w io.Writer, block map[string]any, rt UserInvitePanelRuntime) error {
	return userinvitepanel.Render(w, userinvitepanel.Config{
		Props:          userinvitepanel.DefaultProps(),
		Path:           rt.Path,
		InviteCode:     rt.InviteCode,
		InviteLinkUID:  rt.InviteLinkUID,
		InviteLinkCode: rt.InviteLinkCode,
		Total:          rt.Total,
		Resolvers:      &userinvitepanel.Resolvers{URL: rt.URL},
	})
}

// FindUserInvitePanelBlock returns the first user_invite_panel block in a page
// tree across all six regions.
func FindUserInvitePanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_invite_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserInvitePanelPage renders the user_invite_panel block of a page tree
// (the preset/page-tree -> HTML entry).
func RenderUserInvitePanelPage(w io.Writer, page map[string]any, rt UserInvitePanelRuntime) (bool, error) {
	block := FindUserInvitePanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserInvitePanel(w, block, rt)
}
