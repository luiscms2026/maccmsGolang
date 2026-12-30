package pagebuilder

import (
	"io"

	sitemap "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-site_map-template-twig"
)

// This file is the pagebuilder runtime entry for the site_map component (PB62).
// site_map is a list block (palette: false) that renders the site map. This
// entry bridges the JSON-shaped block ({"component":"site_map",
// "props":{"recent_num":24}}) to the typed sitemap component and passes the
// resolved channel/link/media data + resolvers as runtime values.

// SiteMapRuntime carries the resolved data and SSR resolvers the site_map
// template delegates to.
type SiteMapRuntime struct {
	// ThemeAds renders the shared theme_ads partial (slot icon1).
	ThemeAds func(w io.Writer) error
	// VodTypes / MangaTypes / ArtTypes resolve mac_type lists.
	VodTypes   func() []sitemap.TypeItem
	MangaTypes func() []sitemap.TypeItem
	ArtTypes   func() []sitemap.TypeItem
	// TypeURL mirrors mac_url_type(t).
	TypeURL func(t sitemap.TypeItem) string
	// NavURL mirrors mac_url(route) for the fixed nav chips.
	NavURL func(route string) string
	// RecentItems resolves the recent media list.
	RecentItems func() []sitemap.RecentItem
	// RecentURL mirrors mac_url_vod_click(vo).
	RecentURL func(item sitemap.RecentItem) string
	// LazyImg renders the shared pb.lazy_img(pic, name).
	LazyImg func(w io.Writer, pic, name string) error
	// PayTag renders the shared vod_paytag partial.
	PayTag func(w io.Writer, item sitemap.RecentItem) error
	// CustomNav resolves mac_theme_design().navbar.links.
	CustomNav func() []sitemap.NavLink
}

// SiteMapProps extracts the site_map designer prop (recent_num) from a
// JSON-shaped block.
func SiteMapProps(block map[string]any) sitemap.Props {
	props, _ := block["props"].(map[string]any)
	p := sitemap.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["recent_num"]; ok {
		p.RecentNum = phpIntCast(v)
	}
	return p
}

// RenderSiteMap renders one site_map block (JSON-shaped) into w using the
// sitemap component. Props are read from block["props"]; rt supplies the
// resolved data and resolvers.
func RenderSiteMap(w io.Writer, block map[string]any, rt SiteMapRuntime) error {
	return sitemap.Render(w, sitemap.Config{
		Props: SiteMapProps(block),
		Resolvers: &sitemap.Resolvers{
			ThemeAds:    rt.ThemeAds,
			VodTypes:    rt.VodTypes,
			MangaTypes:  rt.MangaTypes,
			ArtTypes:    rt.ArtTypes,
			TypeURL:     rt.TypeURL,
			NavURL:      rt.NavURL,
			RecentItems: rt.RecentItems,
			RecentURL:   rt.RecentURL,
			LazyImg:     rt.LazyImg,
			PayTag:      rt.PayTag,
			CustomNav:   rt.CustomNav,
		},
	})
}

// FindSiteMapBlock returns the first site_map block in a page tree across all
// six regions.
func FindSiteMapBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "site_map" {
				return b
			}
		}
	}
	return nil
}

// RenderSiteMapPage renders the site_map block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderSiteMapPage(w io.Writer, page map[string]any, rt SiteMapRuntime) (bool, error) {
	block := FindSiteMapBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderSiteMap(w, block, rt)
}
