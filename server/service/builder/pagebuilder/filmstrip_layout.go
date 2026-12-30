package pagebuilder

import (
	"io"

	filmstiplayout "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-layout-filmstrip_layout-template-twig"
)

// This file is the pagebuilder runtime entry for the filmstrip_layout
// component (PB20). filmstrip_layout is a structural layout block (palette:
// false) placed by the seed into the content region, with a banner slot
// (vod_carousel) and a feed slot (vod_list / content_feed). This entry bridges
// the JSON-shaped block ({"component":"filmstrip_layout","props":{type},
// "slots":{"banner":[...],"feed":[...]}}) to the typed filmstiplayout component
// and passes the resolved first top-level vod category + child renderer as
// runtime values.

// FilmstripLayoutRuntime carries the resolved first top-level vod category id
// (mac_type fallback) and the child renderer the layout delegates to.
type FilmstripLayoutRuntime struct {
	// TopTypeID is the resolved first top-level vod category id (the mac_type
	// fallback when props.type is unset); 0 means no fallback.
	TopTypeID int
	// Child renders one child block via the matching child component
	// (vod_carousel / vod_list / content_feed); nil renders empty slots.
	Child filmstiplayout.ChildRenderer
}

// FilmstripLayoutProps extracts the filmstrip_layout designer prop (type) from
// a JSON-shaped block. It is the page-tree -> typed-props bridge; the value is
// coerced with the sanitizer's PHP-cast semantics and a negative type is
// rejected.
func FilmstripLayoutProps(block map[string]any) (filmstiplayout.Props, error) {
	props, _ := block["props"].(map[string]any)
	return filmstripPropsFromMap(props)
}

func filmstripPropsFromMap(props map[string]any) (filmstiplayout.Props, error) {
	var p filmstiplayout.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["type"]; ok {
		p.Type = phpIntCast(v)
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// FilmstripLayoutChildren extracts one named slot's child blocks (banner or
// feed). It returns nil when the block carries no such slot.
func FilmstripLayoutChildren(block map[string]any, slot string) []filmstiplayout.Child {
	slots, _ := block["slots"].(map[string]any)
	if slots == nil {
		return nil
	}
	children, _ := slots[slot].([]any)
	if children == nil {
		return nil
	}
	out := make([]filmstiplayout.Child, 0, len(children))
	for _, c := range children {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		child := filmstiplayout.Child{Component: stringOf(m["component"])}
		if props, ok := m["props"].(map[string]any); ok {
			child.Props = props
		}
		out = append(out, child)
	}
	return out
}

// RenderFilmstripLayout renders one filmstrip_layout block (JSON-shaped) into w
// using the filmstiplayout component. Props and slots are read from block; rt
// supplies the resolved fallback type and child renderer. It performs no I/O
// beyond writing to w.
func RenderFilmstripLayout(w io.Writer, block map[string]any, rt FilmstripLayoutRuntime) error {
	props, err := FilmstripLayoutProps(block)
	if err != nil {
		return err
	}
	return filmstiplayout.Render(w, filmstiplayout.Config{
		Props:     props,
		TopTypeID: rt.TopTypeID,
		Banner:    FilmstripLayoutChildren(block, "banner"),
		Feed:      FilmstripLayoutChildren(block, "feed"),
		Resolvers: &filmstiplayout.Resolvers{Child: rt.Child},
	})
}

// FindFilmstripLayoutBlock returns the first filmstrip_layout block in a page
// tree across all six regions (the seed places it in content). It returns nil
// when the page carries no filmstrip_layout block.
func FindFilmstripLayoutBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "filmstrip_layout" {
				return b
			}
		}
	}
	return nil
}

// RenderFilmstripLayoutPage renders the filmstrip_layout block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a filmstrip_layout block; false means nothing was written (and err is
// nil), which is a valid outcome for pages without a surround layout, not an
// error.
func RenderFilmstripLayoutPage(w io.Writer, page map[string]any, rt FilmstripLayoutRuntime) (bool, error) {
	block := FindFilmstripLayoutBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderFilmstripLayout(w, block, rt)
}
