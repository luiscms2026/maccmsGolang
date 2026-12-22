package pagebuilder

import (
	"encoding/json"
	"html/template"
	"io"
	"strconv"
	"strings"

	headerdecor "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-header_decor-template-twig"
)

// This file is the pagebuilder runtime entry for the header_decor component
// (PB06). header_decor is a page-tree block in the "hero" region (produced by
// the homepage seed and by the banner1 relocation), and its template renders
// the decorative strip directly. This entry bridges the JSON-shaped block
// ({"component":"header_decor","props":{...}}) to the typed headerdecor
// component, reusing it verbatim.

// HeaderDecorRuntime is the resolved runtime context a header_decor block
// needs beyond its own props: the mac_url_img equivalent (image resolution)
// and the already-rendered theme_ads banner1 slot HTML (when show_banner1
// embeds it, v11 issue #1592). These are produced by the SSR/theme-design
// bridge and the theme_ads component (out of scope of this slice).
type HeaderDecorRuntime struct {
	// ImgURL is the mac_url_img equivalent (resolves a relative image path to
	// a full URL). nil returns a non-prefixed value unchanged.
	ImgURL func(string) string
	// Banner1HTML is the already-rendered, escaped theme_ads banner1 slot
	// markup. Empty/whitespace means banner1 is off or not configured. It is
	// emitted verbatim as trusted markup, mirroring Twig's safe-Markup capture.
	Banner1HTML template.HTML
}

// HeaderDecorProps extracts the header_decor designer props from a JSON-shaped
// block (as produced by the Scaffolder / Sanitizer). It is the page-tree ->
// typed-props bridge: width/image are strings, height is a float (px) and
// show_banner1 a boolean, coerced with the sanitizer's PHP-cast semantics.
// Unlike the schema-validating components, header_decor's v11 template coerces
// an invalid width to "100%" and clamps the height to [0,800] rather than
// rejecting, so no error is produced here — the coercion happens in Resolve.
func HeaderDecorProps(block map[string]any) headerdecor.Props {
	props, _ := block["props"].(map[string]any)
	return headerDecorPropsFromMap(props)
}

func headerDecorPropsFromMap(props map[string]any) headerdecor.Props {
	var p headerdecor.Props
	if props == nil {
		return p
	}
	if v, ok := props["width"]; ok {
		p.Width = stringOf(v)
	}
	if v, ok := props["height"]; ok {
		h := floatVal(v)
		p.Height = &h
	}
	if v, ok := props["image"]; ok {
		p.Image = stringOf(v)
	}
	if v, ok := props["show_banner1"]; ok {
		p.ShowBanner1 = phpBool(v)
	}
	return p
}

// floatVal coerces a JSON/PHP-shaped numeric value to float64, mirroring the
// v11 numeric comparisons (`> 800`, `< 0`) which accept integers, floats and
// numeric strings. It is the float counterpart of phpIntCast.
func floatVal(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f
	case bool:
		if n {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// ResolveHeaderDecor resolves a header_decor block into the render model
// (safe width, clamped height, resolved image URL and banner1 host flag),
// mirroring template.twig's `{% set %}` chain.
func ResolveHeaderDecor(block map[string]any, rt HeaderDecorRuntime) headerdecor.Data {
	return headerdecor.Resolve(HeaderDecorProps(block), rt.Banner1HTML, rt.ImgURL)
}

// RenderHeaderDecor renders one header_decor block (JSON-shaped) into w using
// the headerdecor component. Props are read from block["props"]; rt supplies
// the image resolver and the pre-rendered banner1 slot. It performs no I/O
// beyond writing to w.
func RenderHeaderDecor(w io.Writer, block map[string]any, rt HeaderDecorRuntime) error {
	return headerdecor.Render(w, ResolveHeaderDecor(block, rt))
}

// FindHeaderDecorBlock returns the first header_decor block in a page tree's
// "hero" region (the region that mounts the home header decor). It returns nil
// when the page carries no header_decor block.
func FindHeaderDecorBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "hero") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "header_decor" {
			return b
		}
	}
	return nil
}

// RenderHeaderDecorPage renders the header_decor block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// header_decor block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a home decor strip, not an error.
func RenderHeaderDecorPage(w io.Writer, page map[string]any, rt HeaderDecorRuntime) (bool, error) {
	block := FindHeaderDecorBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderHeaderDecor(w, block, rt)
}
