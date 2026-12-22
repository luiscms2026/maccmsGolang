package pagebuilder

import (
	"io"

	mangamosaichero "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-manga_mosaic_hero-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_mosaic_hero
// component (PB26). manga_mosaic_hero is a scaffold-placed block
// (palette: false, palette_inject: true) on the manga home page; its feed is
// fetched by mac_pb_feed (bind default manga). This entry bridges the
// JSON-shaped block ({"component":"manga_mosaic_hero","props":
// {bind,type,num,by}}) to the typed mangamosaichero component and passes the
// resolved feed as runtime values.

// MangaMosaicHeroRuntime carries the already-resolved feed items (mac_pb_feed),
// produced by the SSR/bridge. An empty list renders nothing.
type MangaMosaicHeroRuntime struct {
	// Items is the resolved feed list (Pic already mac_url_img-resolved, Blurb
	// already plain text).
	Items []mangamosaichero.Item
}

// MangaMosaicHeroProps extracts the manga_mosaic_hero designer props
// (bind / type / num / by) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics. The component's render validates the enum/num fields and returns
// an error for illegal values.
func MangaMosaicHeroProps(block map[string]any) mangamosaichero.Props {
	props, _ := block["props"].(map[string]any)
	return mangaMosaicHeroPropsFromMap(props)
}

func mangaMosaicHeroPropsFromMap(props map[string]any) mangamosaichero.Props {
	var p mangamosaichero.Props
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

// RenderMangaMosaicHero renders one manga_mosaic_hero block (JSON-shaped) into
// w using the mangamosaichero component. Props are read from block["props"]; rt
// supplies the resolved feed. It performs no I/O beyond writing to w.
func RenderMangaMosaicHero(w io.Writer, block map[string]any, rt MangaMosaicHeroRuntime) error {
	out, err := mangamosaichero.Render(MangaMosaicHeroProps(block), rt.Items)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, string(out))
	return err
}

// FindMangaMosaicHeroBlock returns the first manga_mosaic_hero block in a page
// tree across all six regions (the scaffold places it in the manga home hero).
// It returns nil when the page carries no manga_mosaic_hero block.
func FindMangaMosaicHeroBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_mosaic_hero" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaMosaicHeroPage renders the manga_mosaic_hero block of a page tree
// (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a manga_mosaic_hero block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a mosaic hero, not an
// error.
func RenderMangaMosaicHeroPage(w io.Writer, page map[string]any, rt MangaMosaicHeroRuntime) (bool, error) {
	block := FindMangaMosaicHeroBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaMosaicHero(w, block, rt)
}
