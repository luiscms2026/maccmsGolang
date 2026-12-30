package pagebuilder

import (
	"io"

	carouselcompact "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-carousel-compact-template-twig"
)

// This file is the pagebuilder runtime entry for the carousel-compact
// component (PB14). carousel-compact is a designer palette block (category
// carousel, kind carousel) that the designer drops into a region; its feed is
// fetched by mac_pb_feed and its cover orientation by mac_type_cover — both
// SSR/bridge concerns. This entry bridges the JSON-shaped block
// ({"component":"carousel-compact","props":{bind,type,num,by}}) to the typed
// carouselcompact component and passes the resolved feed + cover resolver as
// runtime values.

// CarouselCompactRuntime carries the already-resolved feed items (mac_pb_feed)
// and the cover resolver (mac_type_cover), both produced by the SSR/bridge.
type CarouselCompactRuntime struct {
	// Items is the resolved feed list (already URL/image resolved by the
	// bridge). An empty list renders nothing.
	Items []carouselcompact.Item
	// Cover resolves a category type id to its cover orientation; nil means
	// "no cover data" (vod slides then never get the vertical orientation).
	Cover carouselcompact.CoverResolver
}

// CarouselCompactProps extracts the carousel-compact designer props (bind /
// type / num / by) from a JSON-shaped block. It is the page-tree -> typed-props
// bridge; values are coerced with the sanitizer's PHP-cast semantics. The enum
// / num values are left verbatim: the component's render applies Normalize
// (empty/unknown bind/by -> defaults, num clamped to [1,10]).
func CarouselCompactProps(block map[string]any) carouselcompact.Props {
	props, _ := block["props"].(map[string]any)
	return carouselCompactPropsFromMap(props)
}

func carouselCompactPropsFromMap(props map[string]any) carouselcompact.Props {
	var p carouselcompact.Props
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

// RenderCarouselCompact renders one carousel-compact block (JSON-shaped) into
// w using the carouselcompact component. Props are read from block["props"];
// rt supplies the resolved feed and cover resolver. It performs no I/O beyond
// writing to w.
func RenderCarouselCompact(w io.Writer, block map[string]any, rt CarouselCompactRuntime) error {
	return carouselcompact.Render(w, CarouselCompactProps(block), rt.Items, rt.Cover)
}

// FindCarouselCompactBlock returns the first carousel-compact block in a page
// tree across all six regions (it is a palette block with no fixed region). It
// returns nil when the page carries no carousel-compact block.
func FindCarouselCompactBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "carousel-compact" {
				return b
			}
		}
	}
	return nil
}

// RenderCarouselCompactPage renders the carousel-compact block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a carousel-compact block; false means nothing was written (and err is
// nil), which is a valid outcome for pages without a compact carousel, not an
// error.
func RenderCarouselCompactPage(w io.Writer, page map[string]any, rt CarouselCompactRuntime) (bool, error) {
	block := FindCarouselCompactBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderCarouselCompact(w, block, rt)
}
