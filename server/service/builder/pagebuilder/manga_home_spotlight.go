package pagebuilder

import (
	"io"

	mangahomespotlight "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-carousel-manga_home_spotlight-template-twig"
)

// This file is the pagebuilder runtime entry for the manga_home_spotlight
// component (PB18). manga_home_spotlight is a scaffold-placed block
// (palette: false, palette_inject: true) on the manga home page; its feed is
// fetched by mac_pb_feed (bind default manga). This entry bridges the
// JSON-shaped block ({"component":"manga_home_spotlight","props":
// {bind,type,num,by,title,subtitle,show_hero}}) to the typed
// mangahomespotlight component and passes the resolved feed as runtime values.

// MangaHomeSpotlightRuntime carries the already-resolved feed items
// (mac_pb_feed), produced by the SSR/bridge. An empty list renders nothing.
type MangaHomeSpotlightRuntime struct {
	// Items is the resolved feed list (Pic already mac_url_img-resolved, Blurb
	// already plain text).
	Items []mangahomespotlight.Item
}

// MangaHomeSpotlightProps extracts the manga_home_spotlight designer props
// (bind / type / num / by / title / subtitle / show_hero) from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; values are coerced with
// the sanitizer's PHP-cast semantics. The component's render validates the
// enum/num fields and returns an error for illegal values.
func MangaHomeSpotlightProps(block map[string]any) mangahomespotlight.Props {
	props, _ := block["props"].(map[string]any)
	return mangaHomeSpotlightPropsFromMap(props)
}

func mangaHomeSpotlightPropsFromMap(props map[string]any) mangahomespotlight.Props {
	var p mangahomespotlight.Props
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
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["subtitle"]; ok {
		p.Subtitle = stringOf(v)
	}
	if v, ok := props["show_hero"]; ok {
		p.ShowHero = boolPtrValue(phpBool(v))
	}
	return p
}

// RenderMangaHomeSpotlight renders one manga_home_spotlight block (JSON-shaped)
// into w using the mangahomespotlight component. Props are read from
// block["props"]; rt supplies the resolved feed. It performs no I/O beyond
// writing to w.
func RenderMangaHomeSpotlight(w io.Writer, block map[string]any, rt MangaHomeSpotlightRuntime) error {
	out, err := mangahomespotlight.Render(MangaHomeSpotlightProps(block), rt.Items)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, string(out))
	return err
}

// FindMangaHomeSpotlightBlock returns the first manga_home_spotlight block in a
// page tree across all six regions (the scaffold places it in the manga home
// content region). It returns nil when the page carries no manga_home_spotlight
// block.
func FindMangaHomeSpotlightBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "manga_home_spotlight" {
				return b
			}
		}
	}
	return nil
}

// RenderMangaHomeSpotlightPage renders the manga_home_spotlight block of a page
// tree (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a manga_home_spotlight block; false means nothing was written (and
// err is nil), which is a valid outcome for pages without a manga spotlight,
// not an error.
func RenderMangaHomeSpotlightPage(w io.Writer, page map[string]any, rt MangaHomeSpotlightRuntime) (bool, error) {
	block := FindMangaHomeSpotlightBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMangaHomeSpotlight(w, block, rt)
}
