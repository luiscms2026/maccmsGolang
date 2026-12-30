package pagebuilder

import (
	"io"

	authform "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-auth_form-template-twig"
)

// This file is the pagebuilder runtime entry for the auth_form component
// (PB67). auth_form is a member block (palette: false) that renders the unified
// login/register form. This entry bridges the JSON-shaped block
// ({"component":"auth_form","props":{"expand_invite":false}}) to the typed
// authform component and passes the resolved csrf token as a runtime value.

// AuthFormRuntime carries the resolved runtime context the auth_form template
// delegates to.
type AuthFormRuntime struct {
	// Context is the runtime context (csrf_token).
	Context authform.Context
}

// AuthFormProps extracts the auth_form designer prop (expand_invite) from a
// JSON-shaped block.
func AuthFormProps(block map[string]any) authform.Props {
	props, _ := block["props"].(map[string]any)
	p := authform.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["expand_invite"]; ok {
		p.ExpandInvite = phpBool(v)
	}
	return p
}

// RenderAuthForm renders one auth_form block (JSON-shaped) into w using the
// authform component. Props are read from block["props"]; rt supplies the
// resolved csrf token.
func RenderAuthForm(w io.Writer, block map[string]any, rt AuthFormRuntime) error {
	return authform.Render(w, authform.Config{
		Props:   AuthFormProps(block),
		Context: rt.Context,
	})
}

// FindAuthFormBlock returns the first auth_form block in a page tree across all
// six regions.
func FindAuthFormBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "auth_form" {
				return b
			}
		}
	}
	return nil
}

// RenderAuthFormPage renders the auth_form block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderAuthFormPage(w io.Writer, page map[string]any, rt AuthFormRuntime) (bool, error) {
	block := FindAuthFormBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderAuthForm(w, block, rt)
}
