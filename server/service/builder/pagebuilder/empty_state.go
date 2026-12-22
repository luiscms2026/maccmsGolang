package pagebuilder

import (
	"io"

	emptystate "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-empty_state-template-twig"
)

// This file is the pagebuilder runtime entry for the empty_state component
// (PB44). empty_state is a list block (palette: false) that renders the
// empty-state illustration + title + hint + CTA. This entry bridges the
// JSON-shaped block ({"component":"empty_state","props":{...}}) to the typed
// emptystate component and passes the resolved context + resolvers as runtime
// values.

// EmptyStateRuntime carries the resolved runtime context and SSR resolvers the
// empty_state template delegates to.
type EmptyStateRuntime struct {
	// Context is the maccms context (path / path_tpl / pb_empty_illustration).
	Context emptystate.Context
	// LangKnown reports whether the i18n key is known (mac_i18n_key).
	LangKnown func(text, key string) bool
	// ImgURL resolves mac_url_img; nil passes the raw value through.
	ImgURL func(string) string
}

// EmptyStateProps extracts the empty_state designer props from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; values are coerced with the
// sanitizer's PHP-cast semantics and the component applies the default chain.
func EmptyStateProps(block map[string]any) emptystate.Props {
	props, _ := block["props"].(map[string]any)
	return emptyStatePropsFromMap(props)
}

func emptyStatePropsFromMap(props map[string]any) emptystate.Props {
	var p emptystate.Props
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_lang"]; ok {
		p.TitleLang = stringOf(v)
	}
	if v, ok := props["hint"]; ok {
		p.Hint = stringOf(v)
	}
	if v, ok := props["hint_lang"]; ok {
		p.HintLang = stringOf(v)
	}
	if v, ok := props["preset"]; ok {
		p.Preset = stringOf(v)
	}
	if v, ok := props["show_art"]; ok {
		p.ShowArt = boolPtrValue(phpBool(v))
	}
	if v, ok := props["cta_text"]; ok {
		p.CtaText = stringOf(v)
	}
	if v, ok := props["cta_text_lang"]; ok {
		p.CtaTextLang = stringOf(v)
	}
	if v, ok := props["cta_url"]; ok {
		p.CtaURL = stringOf(v)
	}
	if v, ok := props["illustration"]; ok {
		p.Illustration = stringOf(v)
	}
	if v, ok := props["image"]; ok {
		p.Image = stringOf(v)
	}
	return p
}

// RenderEmptyState renders one empty_state block (JSON-shaped) into w using the
// emptystate component. Props are read from block["props"]; rt supplies the
// resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderEmptyState(w io.Writer, block map[string]any, rt EmptyStateRuntime) error {
	return emptystate.Render(w, emptystate.Config{
		Props:     EmptyStateProps(block),
		Context:   rt.Context,
		LangKnown: rt.LangKnown,
		ImgURL:    rt.ImgURL,
	})
}

// FindEmptyStateBlock returns the first empty_state block in a page tree across
// all six regions. It returns nil when the page carries no empty_state block.
func FindEmptyStateBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "empty_state" {
				return b
			}
		}
	}
	return nil
}

// RenderEmptyStatePage renders the empty_state block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// empty_state block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without an empty state, not an error.
func RenderEmptyStatePage(w io.Writer, page map[string]any, rt EmptyStateRuntime) (bool, error) {
	block := FindEmptyStateBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderEmptyState(w, block, rt)
}
