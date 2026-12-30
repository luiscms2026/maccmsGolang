package pagebuilder

import (
	"io"

	sitefooter "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-site_footer-template-twig"
)

// This file is the pagebuilder runtime entry for the site_footer component
// (PB03). Unlike notify_bell (a chrome widget), site_footer is a real
// page-tree block: it lives in the "footer" region, is produced by the
// scaffolder's defaultFooterBlocks (scaffold.go) and normalized by
// normalizeSiteFooter (sanitize.go). This entry bridges the JSON-shaped block
// ({"component":"site_footer","props":{...}}) to the typed sitefooter
// component renderer, reusing it verbatim.

// SiteFooterRuntime is the resolved runtime context a site_footer block needs
// beyond its own props. Every field mirrors a v11 mac_* / maccms / theme-design
// read performed by the SSR/theme-design bridge (out of scope of this slice);
// sitefooter.Config is the single source of truth for the field semantics.
// Props are deliberately absent: they come from the block itself.
type SiteFooterRuntime struct {
	// Context carries maccms.site_name/site_logo/site_description/path/
	// path_tpl/user_auth_external_url.
	Context sitefooter.Context
	// ThemeDesign carries the theme design logo/footer_copyright/footer config.
	ThemeDesign sitefooter.ThemeDesign
	// Types is the resolved mac_type list (footer type links, in order).
	Types []sitefooter.TypeRow
	// FriendLinks is the resolved mac_link list (友情链接).
	FriendLinks []sitefooter.FriendLink
	// Routes are the resolved mac_url() targets for the static footer links.
	Routes sitefooter.Routes
	// ImgURL is the mac_url_img equivalent (resolves a relative image path to
	// a full URL). nil returns a non-prefixed value unchanged.
	ImgURL func(string) string
}

// SiteFooterProps extracts and validates the site_footer designer props from a
// JSON-shaped block (as produced by the Scaffolder / Sanitizer / footer
// normalizer). It is the page-tree -> typed-props bridge: enums/booleans/
// numbers are coerced with the sanitizer's PHP-cast semantics, the show_*
// pointers distinguish "absent" (fall back to the v11 default) from an explicit
// false, and the variant/type_limit fields are validated so an illegal payload
// is reported at the render boundary instead of being silently clamped.
func SiteFooterProps(block map[string]any) (sitefooter.Props, error) {
	props, _ := block["props"].(map[string]any)
	return siteFooterPropsFromMap(props)
}

func siteFooterPropsFromMap(props map[string]any) (sitefooter.Props, error) {
	var p sitefooter.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	if v, ok := props["copyright"]; ok {
		p.Copyright = stringOf(v)
	}
	if v, ok := props["logo"]; ok {
		p.Logo = stringOf(v)
	}
	if v, ok := props["show_nav"]; ok {
		p.ShowNav = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_friends"]; ok {
		p.ShowFriends = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_links"]; ok {
		p.ShowLinks = boolPtrValue(phpBool(v))
	}
	if v, ok := props["type_limit"]; ok {
		n := phpIntCast(v)
		p.TypeLimit = &n
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// RenderSiteFooter renders one site_footer block (JSON-shaped) into w using
// the sitefooter component. Props are read from block["props"]; rt supplies
// the resolved runtime context. Illegal designer props (variant outside
// {default,compact}, type_limit <= 0) return an error before any output.
func RenderSiteFooter(w io.Writer, block map[string]any, rt SiteFooterRuntime) error {
	props, err := SiteFooterProps(block)
	if err != nil {
		return err
	}
	return sitefooter.Render(w, sitefooter.Config{
		Props:       props,
		Context:     rt.Context,
		ThemeDesign: rt.ThemeDesign,
		Types:       rt.Types,
		FriendLinks: rt.FriendLinks,
		Routes:      rt.Routes,
		ImgURL:      rt.ImgURL,
	})
}

// FindSiteFooterBlock returns the first site_footer block in a page tree's
// "footer" region (the region that mounts the footer). It returns nil when the
// page carries no site_footer block.
func FindSiteFooterBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "footer") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "site_footer" {
			return b
		}
	}
	return nil
}

// RenderSiteFooterPage renders the site_footer block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// site_footer block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without a footer, not an error.
func RenderSiteFooterPage(w io.Writer, page map[string]any, rt SiteFooterRuntime) (bool, error) {
	block := FindSiteFooterBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderSiteFooter(w, block, rt)
}
