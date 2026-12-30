package pagebuilder

import (
	"io"

	novelhomebanner "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-novel_home_banner-template-twig"
)

// This file is the pagebuilder runtime entry for the novel_home_banner
// component (PB17). novel_home_banner is a compiler-injected block
// (palette: false, palette_inject: true) mounted on the novel home page; its
// feed is fetched by mac_pb_feed (bind default art). This entry bridges the
// JSON-shaped block ({"component":"novel_home_banner","props":
// {bind,type,num,by}}) to the typed novelhomebanner component and passes the
// resolved feed as runtime values.

// NovelHomeBannerRuntime carries the already-resolved feed items (mac_pb_feed),
// produced by the SSR/bridge. An empty list renders nothing.
type NovelHomeBannerRuntime struct {
	// Items is the resolved feed list (Pic already mac_url_img-resolved, Blurb
	// already plain text).
	Items []novelhomebanner.Item
}

// NovelHomeBannerProps extracts the novel_home_banner designer props (bind /
// type / num / by) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge; values are coerced with the sanitizer's PHP-cast semantics. The enum
// / num values are left verbatim: the component's render applies Normalize
// (empty/unknown bind/by -> defaults, num defaulted/clamped low).
func NovelHomeBannerProps(block map[string]any) novelhomebanner.Props {
	props, _ := block["props"].(map[string]any)
	return novelHomeBannerPropsFromMap(props)
}

func novelHomeBannerPropsFromMap(props map[string]any) novelhomebanner.Props {
	var p novelhomebanner.Props
	if props == nil {
		return p
	}
	if v, ok := props["bind"]; ok {
		p.Bind = stringOf(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = phpIntCast(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	return p
}

// RenderNovelHomeBanner renders one novel_home_banner block (JSON-shaped) into
// w using the novelhomebanner component. Props are read from block["props"];
// rt supplies the resolved feed. It performs no I/O beyond writing to w.
func RenderNovelHomeBanner(w io.Writer, block map[string]any, rt NovelHomeBannerRuntime) error {
	return novelhomebanner.Render(w, NovelHomeBannerProps(block), rt.Items)
}

// FindNovelHomeBannerBlock returns the first novel_home_banner block in a page
// tree across all six regions (it is compiler-injected, typically into the
// novel home hero). It returns nil when the page carries no novel_home_banner
// block.
func FindNovelHomeBannerBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "novel_home_banner" {
				return b
			}
		}
	}
	return nil
}

// RenderNovelHomeBannerPage renders the novel_home_banner block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a novel_home_banner block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a novel banner, not an
// error.
func RenderNovelHomeBannerPage(w io.Writer, page map[string]any, rt NovelHomeBannerRuntime) (bool, error) {
	block := FindNovelHomeBannerBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderNovelHomeBanner(w, block, rt)
}
