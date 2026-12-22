package pagebuilder

import (
	"io"

	carouselfullbleed "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-carousel-fullbleed-template-twig"
)

// This file is the pagebuilder runtime entry for the carousel-fullbleed
// component (PB15). carousel-fullbleed is a designer palette block (category
// carousel, kind carousel) that the designer drops into a region; its feed is
// fetched by mac_pb_feed and its cover orientation by mac_type_cover — both
// SSR/bridge concerns. This entry bridges the JSON-shaped block
// ({"component":"carousel-fullbleed","props":{bind,type,num,by}}) to the typed
// carouselfullbleed component and passes the resolved feed + cover resolver as
// runtime values.

// CarouselFullbleedRuntime carries the already-resolved feed items (mac_pb_feed)
// and the cover resolver (mac_type_cover), both produced by the SSR/bridge.
type CarouselFullbleedRuntime struct {
	// Items is the resolved feed list (already URL/image resolved by the
	// bridge). An empty list renders nothing.
	Items []carouselfullbleed.Item
	// Cover resolves a category type id to its cover orientation; nil means
	// "no cover data" (vod slides then never get the vertical orientation).
	Cover carouselfullbleed.CoverResolver
}

// CarouselFullbleedProps extracts the carousel-fullbleed designer props
// (bind / type / num / by) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics. The enum / num values are left verbatim: the component's render
// applies Normalize (empty/unknown bind/by -> defaults, num clamped to
// [1,12]).
func CarouselFullbleedProps(block map[string]any) carouselfullbleed.Props {
	props, _ := block["props"].(map[string]any)
	return carouselFullbleedPropsFromMap(props)
}

func carouselFullbleedPropsFromMap(props map[string]any) carouselfullbleed.Props {
	var p carouselfullbleed.Props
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

// RenderCarouselFullbleed renders one carousel-fullbleed block (JSON-shaped)
// into w using the carouselfullbleed component. Props are read from
// block["props"]; rt supplies the resolved feed and cover resolver. It performs
// no I/O beyond writing to w.
func RenderCarouselFullbleed(w io.Writer, block map[string]any, rt CarouselFullbleedRuntime) error {
	return carouselfullbleed.Render(w, CarouselFullbleedProps(block), rt.Items, rt.Cover)
}

// FindCarouselFullbleedBlock returns the first carousel-fullbleed block in a
// page tree across all six regions (it is a palette block with no fixed
// region). It returns nil when the page carries no carousel-fullbleed block.
func FindCarouselFullbleedBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "carousel-fullbleed" {
				return b
			}
		}
	}
	return nil
}

// RenderCarouselFullbleedPage renders the carousel-fullbleed block of a page
// tree (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a carousel-fullbleed block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a fullbleed carousel,
// not an error.
func RenderCarouselFullbleedPage(w io.Writer, page map[string]any, rt CarouselFullbleedRuntime) (bool, error) {
	block := FindCarouselFullbleedBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderCarouselFullbleed(w, block, rt)
}
