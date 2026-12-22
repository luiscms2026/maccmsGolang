package pagebuilder

import (
	"io"

	userbindpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-user_bind_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the user_bind_panel component
// (PB80). user_bind_panel is a member block (palette: false) that renders the
// member account-bind panel (phone/email binding). Its template package already
// existed; this entry bridges the JSON-shaped block ({"component":
// "user_bind_panel"}) to the typed userbindpanel component and passes the
// resolved bind state + channels + csrf + URL resolver as runtime values.
// user_bind_panel has no designer props.

// UserBindPanelRuntime carries the resolved runtime bind state and SSR resolver
// the user_bind_panel template delegates to.
type UserBindPanelRuntime struct {
	// AC is the request bind channel ("phone" | "email").
	AC string
	// BindReadonly reports whether the selected channel is already bound.
	BindReadonly bool
	// User is the flattened current-user object (phone/email).
	User userbindpanel.User
	// Channels is msg_channels() (email/phone availability).
	Channels userbindpanel.Channels
	// CSRFToken is csrf_token for the hidden __token__ input.
	CSRFToken string
	// URL mirrors mac_url(model).
	URL func(model string) string
}

// RenderUserBindPanel renders one user_bind_panel block (JSON-shaped) into w
// using the userbindpanel component. The block has no designer props; rt
// supplies the resolved bind state and resolver.
func RenderUserBindPanel(w io.Writer, block map[string]any, rt UserBindPanelRuntime) error {
	return userbindpanel.Render(w, userbindpanel.Config{
		Props:        userbindpanel.DefaultProps(),
		AC:           rt.AC,
		BindReadonly: rt.BindReadonly,
		User:         rt.User,
		Channels:     rt.Channels,
		CSRFToken:    rt.CSRFToken,
		Resolvers:    &userbindpanel.Resolvers{URL: rt.URL},
	})
}

// FindUserBindPanelBlock returns the first user_bind_panel block in a page tree
// across all six regions.
func FindUserBindPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "user_bind_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderUserBindPanelPage renders the user_bind_panel block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderUserBindPanelPage(w io.Writer, page map[string]any, rt UserBindPanelRuntime) (bool, error) {
	block := FindUserBindPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderUserBindPanel(w, block, rt)
}
