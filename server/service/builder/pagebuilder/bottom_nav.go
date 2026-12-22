package pagebuilder

import (
	"fmt"
	"io"

	bottomnav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-bottom_nav-template-twig"
)

// This file is the pagebuilder runtime entry for the bottom_nav component
// (PB04). Like site_footer, bottom_nav is a real page-tree block: it lives in
// the "footer" region, is produced by the scaffolder's defaultFooterBlocks and
// normalized by normalizeFooterBlocks / normalizeBottomNavProps (sanitize.go).
// This entry bridges the JSON-shaped block ({"component":"bottom_nav",
// "props":{"items":[...]}}) to the typed bottomnav component renderer,
// reusing it verbatim.

// BottomNavRuntime is the resolved runtime context a bottom_nav block needs
// beyond its own props. Every field mirrors a v11 maccms / mac_url /
// mac_module_label read performed by the SSR/theme-design bridge (out of scope
// of this slice); bottomnav.Config is the single source of truth for the field
// semantics. Props are deliberately absent: they come from the block itself.
type BottomNavRuntime struct {
	// Context carries maccms.path and maccms.user_auth_external_url.
	Context bottomnav.Context
	// Routes are the resolved mac_url() targets for the semantic default
	// routes (vod/index, art/index, manga/index, label/rank, user/index).
	Routes bottomnav.Routes
	// ModuleLabels are the resolved mac_module_label(2)/mac_module_label(12)
	// entries (小说/漫画 module names).
	ModuleLabels bottomnav.ModuleLabels
}

// BottomNavProps extracts and validates the bottom_nav designer props from a
// JSON-shaped block (as produced by the Scaffolder / Sanitizer / footer
// normalizer). It is the page-tree -> typed-props bridge: the items array is
// coerced row-by-row (id/label/href/icon/lang), then validated so an illegal
// payload (empty/invalid id, unknown icon, > 6 rows) is reported at the render
// boundary instead of being silently rewritten.
func BottomNavProps(block map[string]any) (bottomnav.Props, error) {
	props, _ := block["props"].(map[string]any)
	return bottomNavPropsFromMap(props)
}

func bottomNavPropsFromMap(props map[string]any) (bottomnav.Props, error) {
	var p bottomnav.Props
	if props == nil {
		return p, nil
	}
	raw, ok := props["items"]
	if !ok {
		return p, nil
	}
	rows, ok := raw.([]any)
	if !ok {
		return p, fmt.Errorf("bottom_nav: items must be an array, got %T", raw)
	}
	items := make([]bottomnav.Item, 0, len(rows))
	for i, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			return p, fmt.Errorf("bottom_nav: items[%d] must be an object, got %T", i, r)
		}
		items = append(items, bottomnav.Item{
			ID:    stringOf(row["id"]),
			Label: stringOf(row["label"]),
			Href:  stringOf(row["href"]),
			Icon:  stringOf(row["icon"]),
			Lang:  stringOf(row["lang"]),
		})
	}
	p.Items = items
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// RenderBottomNav renders one bottom_nav block (JSON-shaped) into w using the
// bottomnav component. Props are read from block["props"]; rt supplies the
// resolved runtime context. Illegal designer props (empty/invalid item id,
// unknown icon, more than six items) return an error before any output.
func RenderBottomNav(w io.Writer, block map[string]any, rt BottomNavRuntime) error {
	props, err := BottomNavProps(block)
	if err != nil {
		return err
	}
	return bottomnav.Render(w, bottomnav.Config{
		Props:        props,
		Context:      rt.Context,
		Routes:       rt.Routes,
		ModuleLabels: rt.ModuleLabels,
	})
}

// FindBottomNavBlock returns the first bottom_nav block in a page tree's
// "footer" region (the region that mounts the mobile bottom nav). It returns
// nil when the page carries no bottom_nav block.
func FindBottomNavBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "footer") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "bottom_nav" {
			return b
		}
	}
	return nil
}

// RenderBottomNavPage renders the bottom_nav block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// bottom_nav block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a bottom nav, not an error.
func RenderBottomNavPage(w io.Writer, page map[string]any, rt BottomNavRuntime) (bool, error) {
	block := FindBottomNavBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderBottomNav(w, block, rt)
}
