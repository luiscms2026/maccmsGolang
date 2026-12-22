package pagebuilder

import (
	"io"

	section "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-section-template-twig"
)

// This file is the pagebuilder runtime entry for the section component (PB13).
// section is a structural layout block (palette: false) placed by the scaffold
// / preset into the content region, with its children in the named slots.body
// slot. Its template reads the obj/param context and delegates the more-link,
// sort-link, i18n and child-block rendering to the shared SSR helpers, so this
// entry bridges the JSON-shaped block ({"component":"section","props":{...},
// "slots":{"body":[...]}}) to the typed section component and passes the
// resolved context + resolvers as runtime values.

// SectionRuntime carries the resolved runtime context (obj/param/path_tpl) and
// the shared SSR resolvers the section template delegates to. nil Resolvers
// means "shared data unavailable" — the component degrades to no derived
// more-link, empty sort-link hrefs and an empty body.
type SectionRuntime struct {
	// Context mirrors the maccms/obj/param globals the template reads.
	Context section.Context
	// PBPath is the section block's pb_path prefix (child paths are
	// PBPath + "/body/" + index).
	PBPath string
	// Resolvers supplies the SSR/shared helpers (more-url macro, mac_url*,
	// top-types, length-sort, i18n, child renderer).
	Resolvers *section.Resolvers
}

// SectionProps extracts the section designer props from a JSON-shaped block (as
// produced by the Scaffolder / Sanitizer). It is the page-tree -> typed-props
// bridge: enums/booleans/strings are coerced with the sanitizer's PHP-cast
// semantics, show_more distinguishes "absent" (fall back to true) from an
// explicit false, and the enum fields are validated so an illegal non-empty
// value is reported at the render boundary instead of being silently coerced.
func SectionProps(block map[string]any) (section.Props, error) {
	props, _ := block["props"].(map[string]any)
	return sectionPropsFromMap(props)
}

func sectionPropsFromMap(props map[string]any) (section.Props, error) {
	var p section.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_mode"]; ok {
		p.TitleMode = stringOf(v)
	}
	if v, ok := props["title_key"]; ok {
		p.TitleKey = stringOf(v)
	}
	if v, ok := props["icon"]; ok {
		p.Icon = stringOf(v)
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	if v, ok := props["more_url"]; ok {
		p.MoreURL = stringOf(v)
	}
	if v, ok := props["show_more"]; ok {
		p.ShowMore = boolPtrValue(phpBool(v))
	}
	if v, ok := props["head_sort"]; ok {
		p.HeadSort = stringOf(v)
	}
	if v, ok := props["sort_route"]; ok {
		p.SortRoute = stringOf(v)
	}
	if v, ok := props["sort_aria"]; ok {
		p.SortAria = stringOf(v)
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// SectionBody extracts the slots.body child blocks (in order). It returns nil
// when the block carries no body slot.
func SectionBody(block map[string]any) []section.Block {
	slots, _ := block["slots"].(map[string]any)
	if slots == nil {
		return nil
	}
	body, _ := slots["body"].([]any)
	if body == nil {
		return nil
	}
	out := make([]section.Block, 0, len(body))
	for _, b := range body {
		if m, ok := b.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// RenderSection renders one section block (JSON-shaped) into w using the
// section component. Props and body are read from block; rt supplies the
// resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderSection(w io.Writer, block map[string]any, rt SectionRuntime) error {
	props, err := SectionProps(block)
	if err != nil {
		return err
	}
	return section.Render(w, section.Config{
		Props:     props,
		Context:   rt.Context,
		Body:      SectionBody(block),
		PBPath:    rt.PBPath,
		Resolvers: rt.Resolvers,
	})
}

// FindSectionBlock returns the first section block in a page tree across all
// six regions (the scaffold places it in content/sidebar). It returns nil when
// the page carries no section block.
func FindSectionBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "section" {
				return b
			}
		}
	}
	return nil
}

// RenderSectionPage renders the section block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// section block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without a section layout, not an error.
func RenderSectionPage(w io.Writer, page map[string]any, rt SectionRuntime) (bool, error) {
	block := FindSectionBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderSection(w, block, rt)
}
