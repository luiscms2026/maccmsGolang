package pagebuilder

import (
	"io"

	gbookform "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-gbook_form-template-twig"
)

// This file is the pagebuilder runtime entry for the gbook_form component
// (PB47). gbook_form is a list block (palette: false, palette_inject: true)
// that renders the guestbook compose form. This entry bridges the JSON-shaped
// block ({"component":"gbook_form","props":{"show_hint":true}}) to the typed
// gbookform component and passes the resolved user/guestbook/csrf context and
// the mac_url_img / mac_url / mac_verify_on resolvers as runtime values.

// GbookFormRuntime carries the resolved runtime context and SSR resolvers the
// gbook_form template delegates to.
type GbookFormRuntime struct {
	// Context is the runtime state (gbook.login, user.*, csrf_token).
	Context gbookform.Context
	// ImgURL resolves mac_url_img(user_portrait).
	ImgURL func(portrait string) string
	// ActionURL resolves mac_url('gbook/index').
	ActionURL func() string
	// VerifyOn resolves mac_verify_on('gbook').
	VerifyOn func() bool
}

// GbookFormProps extracts the gbook_form designer prop (show_hint) and the
// runtime _uid from a JSON-shaped block. It is the page-tree -> typed-props
// bridge.
func GbookFormProps(block map[string]any) gbookform.Props {
	props, _ := block["props"].(map[string]any)
	var p gbookform.Props
	if props == nil {
		return p
	}
	if v, ok := props["show_hint"]; ok {
		p.ShowHint = boolPtrValue(phpBool(v))
	}
	if v, ok := props["_uid"]; ok {
		p.UID = stringOf(v)
	}
	return p
}

// RenderGbookForm renders one gbook_form block (JSON-shaped) into w using the
// gbookform component. Props are read from block["props"]; rt supplies the
// resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderGbookForm(w io.Writer, block map[string]any, rt GbookFormRuntime) error {
	return gbookform.Render(w, gbookform.Config{
		Props:   GbookFormProps(block),
		Context: rt.Context,
		Resolvers: &gbookform.Resolvers{
			ImgURL:    rt.ImgURL,
			ActionURL: rt.ActionURL,
			VerifyOn:  rt.VerifyOn,
		},
	})
}

// FindGbookFormBlock returns the first gbook_form block in a page tree across
// all six regions. It returns nil when the page carries no gbook_form block.
func FindGbookFormBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "gbook_form" {
				return b
			}
		}
	}
	return nil
}

// RenderGbookFormPage renders the gbook_form block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// gbook_form block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without the compose form, not an error.
func RenderGbookFormPage(w io.Writer, page map[string]any, rt GbookFormRuntime) (bool, error) {
	block := FindGbookFormBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderGbookForm(w, block, rt)
}
