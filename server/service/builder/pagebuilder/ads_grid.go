package pagebuilder

import (
	"fmt"
	"io"

	adsgrid "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-ads_grid-template-twig"
)

// This file is the pagebuilder runtime entry for the ads_grid component
// (PB10). ads_grid is a designer palette block (palette: true) that lives in
// the "content" region (the np2 splash grid), and its template renders the
// ten-slot ad grid directly. This entry bridges the JSON-shaped block
// ({"component":"ads_grid","props":{variant,items}}) to the typed adsgrid
// component, reusing it verbatim. The mac_topic / mac_top_types / mac_url /
// mac_url_img / mac_i18n_key / path_tpl values the template delegates to are
// resolved by the SSR/theme bridge and carried here as already-resolved
// resolvers.

// AdsGridRuntime carries the resolved SSR/shared concerns the ads_grid
// template delegates to (asset base, image resolver, splash feed, i18n key
// check). nil Resolvers means "shared data unavailable" — the component
// degrades exactly as the v11 template does with empty feed data.
type AdsGridRuntime struct {
	Resolvers *adsgrid.Resolvers
}

// AdsGridProps extracts the ads_grid designer props (variant / items) from a
// JSON-shaped block (as produced by the Scaffolder / Sanitizer). It is the
// page-tree -> typed-props bridge: variant is a string and items is an array,
// coerced with the sanitizer's PHP-cast semantics. An unknown/empty variant is
// NOT rejected here — the component's render coerces it to "default" (the
// v11 `props.variant|default('default')` chain); only a non-array items value
// is reported as an error.
func AdsGridProps(block map[string]any) (adsgrid.Props, error) {
	props, _ := block["props"].(map[string]any)
	return adsGridPropsFromMap(props)
}

func adsGridPropsFromMap(props map[string]any) (adsgrid.Props, error) {
	var p adsgrid.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	if v, ok := props["items"]; ok {
		items, err := adsGridItems(v)
		if err != nil {
			return p, err
		}
		p.Items = items
	}
	return p, nil
}

// adsGridItems coerces a JSON/Go-shaped items value into []adsgrid.Item. It
// accepts []any (JSON array); any other shape is an illegal-input error. A
// nil/absent value is not handled here (the caller only calls this when the
// key is present).
func adsGridItems(v any) ([]adsgrid.Item, error) {
	rows, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("ads_grid: items must be an array, got %T", v)
	}
	items := make([]adsgrid.Item, 0, len(rows))
	for i, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("ads_grid: items[%d] must be an object, got %T", i, r)
		}
		items = append(items, adsgrid.Item{
			ID:    stringOf(row["id"]),
			Label: stringOf(row["label"]),
			Lang:  stringOf(row["lang"]),
			Href:  stringOf(row["href"]),
			Cover: stringOf(row["cover"]),
		})
	}
	return items, nil
}

// RenderAdsGrid renders one ads_grid block (JSON-shaped) into w using the
// adsgrid component. Props are read from block["props"]; rt supplies the
// resolved resolvers. It performs no I/O beyond writing to w.
func RenderAdsGrid(w io.Writer, block map[string]any, rt AdsGridRuntime) error {
	props, err := AdsGridProps(block)
	if err != nil {
		return err
	}
	return adsgrid.Render(w, props, rt.Resolvers)
}

// FindAdsGridBlock returns the first ads_grid block in a page tree's "content"
// region (the region that mounts the np2 splash grid). It returns nil when the
// page carries no ads_grid block.
func FindAdsGridBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "content") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "ads_grid" {
			return b
		}
	}
	return nil
}

// RenderAdsGridPage renders the ads_grid block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// ads_grid block; false means nothing was written (and err is nil), which is a
// valid outcome for pages without an ads grid, not an error.
func RenderAdsGridPage(w io.Writer, page map[string]any, rt AdsGridRuntime) (bool, error) {
	block := FindAdsGridBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderAdsGrid(w, block, rt)
}
