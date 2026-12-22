package pagebuilder

import (
	"io"

	vodcarousel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-vod_carousel-template-twig"
)

// This file is the pagebuilder runtime entry for the vod_carousel component
// (PB16). vod_carousel is a palette carousel block (placed by the scaffold into
// the filmstrip banner slot, and droppable by the designer). Its template
// derives a two-pass feed plan (recommend level + fill_by top-up, deduped by
// URL), interleaves ad rows (ad_interleave) and reads cover orientation — all
// SSR/bridge concerns. This entry bridges the JSON-shaped block
// ({"component":"vod_carousel","props":{bind,type,num,by,level,fill_by}}) to
// the typed vodcarousel component and passes the already-interleaved slides +
// cover resolver as runtime values.

// VodCarouselRuntime carries the already-interleaved slides (the ad_interleave
// result: item and/or ad slides) and the cover resolver (mac_type_cover), both
// produced by the SSR/ThemeAds bridge.
type VodCarouselRuntime struct {
	// Slides is the resolved slide list (items interleaved with banner_swiper
	// ads). A list with no item slide renders nothing.
	Slides []vodcarousel.Slide
	// Cover resolves a category type id to its cover orientation; nil means
	// "no cover data" (vod slides then never get the vertical orientation).
	Cover vodcarousel.CoverResolver
}

// VodCarouselProps extracts the vod_carousel designer props (bind / type / num
// / by / level / fill_by) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics. The enum / num / level values are left verbatim: the component's
// render applies Normalize (defaults, num lower clamp, fill_by chain).
func VodCarouselProps(block map[string]any) vodcarousel.Props {
	props, _ := block["props"].(map[string]any)
	return vodCarouselPropsFromMap(props)
}

func vodCarouselPropsFromMap(props map[string]any) vodcarousel.Props {
	var p vodcarousel.Props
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
	if v, ok := props["level"]; ok {
		p.Level = stringOf(v)
	}
	if v, ok := props["fill_by"]; ok {
		p.FillBy = stringOf(v)
	}
	return p
}

// RenderVodCarousel renders one vod_carousel block (JSON-shaped) into w using
// the vodcarousel component. Props are read from block["props"]; rt supplies
// the resolved slides and cover resolver. It performs no I/O beyond writing to
// w.
func RenderVodCarousel(w io.Writer, block map[string]any, rt VodCarouselRuntime) error {
	return vodcarousel.Render(w, VodCarouselProps(block), rt.Slides, rt.Cover)
}

// FindVodCarouselBlock returns the first vod_carousel block in a page tree's
// top-level regions (it is a palette block; the scaffold nests it inside the
// filmstrip banner slot, which callers must traverse themselves). It returns
// nil when the page carries no top-level vod_carousel block.
func FindVodCarouselBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "vod_carousel" {
				return b
			}
		}
	}
	return nil
}

// RenderVodCarouselPage renders the vod_carousel block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// vod_carousel block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a big carousel, not an error.
func RenderVodCarouselPage(w io.Writer, page map[string]any, rt VodCarouselRuntime) (bool, error) {
	block := FindVodCarouselBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderVodCarousel(w, block, rt)
}
