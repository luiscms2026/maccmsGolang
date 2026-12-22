package pagebuilder

import (
	"fmt"
	"io"

	sitenav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-site_nav-template-twig"
)

// This file is the pagebuilder runtime entry for the site_nav component
// (PB05). site_nav is a page-tree block in the "site_header" region (produced
// by the scaffolder for non-home routes and by the preset-sidebar chrome), but
// its template.twig owns no header markup of its own: it only resolves the
// logo / type_ids / max / show_search params and `{% include … with {…} %}`
// the shared site_header_bar fragment. This entry therefore bridges the
// JSON-shaped block to the sitenav resolver (props + runtime -> Resolved) and
// delegates the header markup to the injected header-bar renderer seam —
// exactly like the sitenav component package, which is reused verbatim.

// SiteNavRuntime is the resolved runtime context a site_nav block needs beyond
// its own props: the theme-design logo/navbar slice and the maccms site_logo.
// These are read by the SSR/theme-design bridge (out of scope of this slice);
// sitenav.Config is the single source of truth for the field semantics.
type SiteNavRuntime struct {
	// Theme carries mac_theme_design().logo and .navbar.type_ids.
	Theme sitenav.ThemeDesign
	// Site carries maccms.site_logo.
	Site sitenav.SiteContext
}

// SiteNavProps extracts and validates the site_nav designer props from a
// JSON-shaped block (as produced by the Scaffolder / Sanitizer). It is the
// page-tree -> typed-props bridge: max is coerced with the sanitizer's PHP
// cast, show_search distinguishes "absent" (fall back to true) from an
// explicit false, and max/type_ids are validated so an illegal payload is
// reported at the render boundary instead of being silently clamped.
func SiteNavProps(block map[string]any) (sitenav.Props, error) {
	props, _ := block["props"].(map[string]any)
	return siteNavPropsFromMap(props)
}

func siteNavPropsFromMap(props map[string]any) (sitenav.Props, error) {
	var p sitenav.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["max"]; ok {
		p.Max = phpIntCast(v)
	}
	if v, ok := props["show_search"]; ok {
		p.ShowSearch = boolPtrValue(phpBool(v))
	}
	if v, ok := props["logo"]; ok {
		p.Logo = stringOf(v)
	}
	if v, ok := props["type_ids"]; ok {
		ids, err := intSliceOf(v)
		if err != nil {
			return p, fmt.Errorf("site_nav: type_ids: %w", err)
		}
		p.TypeIDs = ids
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// ResolveSiteNav resolves a site_nav block into the site_header_bar "with"
// clause (sitenav.Resolved), mirroring template.twig's `{% set %}` chain:
// logo (props ?: theme-design ?: site_logo), type_ids (props, else
// theme-design navbar), max (default 8) and show_search (default true).
// Illegal designer props return an error before any resolution.
func ResolveSiteNav(block map[string]any, rt SiteNavRuntime) (sitenav.Resolved, error) {
	props, err := SiteNavProps(block)
	if err != nil {
		return sitenav.Resolved{}, err
	}
	return sitenav.Resolve(sitenav.Config{Props: props, Theme: rt.Theme, Site: rt.Site}), nil
}

// RenderSiteNav resolves a site_nav block and delegates the header markup to
// the header-bar renderer seam, mirroring template.twig's "resolve, then
// include" structure. A nil header renderer returns an error (the
// site_header_bar fragment, a separate task, is not wired) — it never
// fabricates a header.
func RenderSiteNav(w io.Writer, block map[string]any, rt SiteNavRuntime, header sitenav.HeaderBarRenderer) error {
	props, err := SiteNavProps(block)
	if err != nil {
		return err
	}
	return sitenav.Render(w, sitenav.Config{Props: props, Theme: rt.Theme, Site: rt.Site}, header)
}

// FindSiteNavBlock returns the first site_nav block in a page tree's
// "site_header" region (the region that mounts the site header chrome). It
// returns nil when the page carries no site_nav block (e.g. np2, whose header
// uses app_top_chrome).
func FindSiteNavBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "site_header") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "site_nav" {
			return b
		}
	}
	return nil
}

// ResolveSiteNavPage resolves the site_nav block of a page tree (the
// preset/page-tree -> resolved-params entry). The bool reports whether the
// page carried a site_nav block; false means the zero Resolved was returned
// (and err is nil), which is a valid outcome for pages whose header uses a
// different chrome, not an error.
func ResolveSiteNavPage(page map[string]any, rt SiteNavRuntime) (sitenav.Resolved, bool, error) {
	block := FindSiteNavBlock(page)
	if block == nil {
		return sitenav.Resolved{}, false, nil
	}
	r, err := ResolveSiteNav(block, rt)
	return r, true, err
}
