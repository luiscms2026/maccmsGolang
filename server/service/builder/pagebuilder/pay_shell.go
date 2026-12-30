package pagebuilder

import (
	"io"

	payshell "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-pay_shell-template-twig"
)

// This file is the pagebuilder runtime entry for the pay_shell component
// (PB78). pay_shell is a member block (palette: false) that renders the
// member-center pay shell (recharge/VIP tabs + payment panels). Its template
// package already existed; this entry bridges the JSON-shaped block
// ({"component":"pay_shell","props":{"default_tab":"recharge","variant":
// "default"}}) to the typed payshell component and passes the resolved
// maccms/tplconfig/user values + pre-rendered panels as runtime values.

// PayShellRuntime carries the resolved runtime context and SSR resolvers the
// pay_shell template delegates to.
type PayShellRuntime struct {
	// Path is maccms.path (the site base path).
	Path string
	// PathTpl is maccms.path_tpl (the theme template base).
	PathTpl string
	// URL mirrors mac_url(action).
	URL func(action string) string
	// IsLogin is user.user_id != 0.
	IsLogin bool
	// ContactURL is tplconfig.theme.contact.url (empty hides the service block).
	ContactURL string
	// Panels are the already-rendered shared include panels.
	Panels payshell.Panels
	// Legacy is the legacy pay_default_tab alias.
	Legacy payshell.Legacy
}

// PayShellProps extracts the pay_shell designer props (default_tab / variant)
// from a JSON-shaped block.
func PayShellProps(block map[string]any) payshell.Props {
	props, _ := block["props"].(map[string]any)
	p := payshell.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["default_tab"]; ok {
		p.DefaultTab = stringOf(v)
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	return p
}

// RenderPayShell renders one pay_shell block (JSON-shaped) into w using the
// payshell component. Props are read from block["props"]; rt supplies the
// resolved runtime values and panels.
func RenderPayShell(w io.Writer, block map[string]any, rt PayShellRuntime) error {
	return payshell.Render(w, payshell.Config{
		Props:  PayShellProps(block),
		Legacy: rt.Legacy,
		Resolvers: &payshell.Resolvers{
			Path:       rt.Path,
			PathTpl:    rt.PathTpl,
			URL:        rt.URL,
			IsLogin:    rt.IsLogin,
			ContactURL: rt.ContactURL,
			Panels:     rt.Panels,
		},
	})
}

// FindPayShellBlock returns the first pay_shell block in a page tree across all
// six regions.
func FindPayShellBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "pay_shell" {
				return b
			}
		}
	}
	return nil
}

// RenderPayShellPage renders the pay_shell block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderPayShellPage(w io.Writer, page map[string]any, rt PayShellRuntime) (bool, error) {
	block := FindPayShellBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderPayShell(w, block, rt)
}
