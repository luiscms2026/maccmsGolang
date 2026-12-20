package grid

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/layout/grid/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "grid"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_grid"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("grid").
	Kind = "grid"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// variant enum values (component.json props.variant.values).
const (
	// VariantAuto is the default auto-fill grid (repeat(auto-fill, minmax(...))).
	VariantAuto = "auto"
	// VariantRankmods is the rank-mods grid: each child is wrapped in a
	// bili-rankmods__item so rank cards stretch to the full cell height.
	VariantRankmods = "rankmods"
)

// VariantValues are the allowed variant enum values, in declaration order.
var VariantValues = []string{VariantAuto, VariantRankmods}

// DefaultMin is the component.json props.min default and the template's
// `props.min|default('280px')` fallback (the CSS --pb-grid-min custom
// property: the minimum column width handed to minmax() in style.css).
const DefaultMin = "280px"

// PageTypes are the component.json context.pageTypes for grid.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires. grid reads only the
// slots.children positional slot and pb_path/pb_preview (which are always
// supplied by the block dispatcher), so the list is empty.
var Requires = []string{}

// Props is the typed v11 component.json "props" schema for grid.
type Props struct {
	// Variant selects the grid presentation: "auto" (default) or "rankmods".
	// Empty means unset: the render falls back to "auto" (the v11
	// `props.variant|default('auto')` chain). An unknown non-empty value is
	// coerced to the auto branch by the template's `{% if variant ==
	// 'rankmods' %}` test (only "rankmods" selects the wrapped layout).
	Variant string `json:"variant,omitempty"`
	// Min is the CSS minimum column width (e.g. "280px", "16rem"). It is
	// emitted as the --pb-grid-min custom property. Empty means unset: the
	// render falls back to "280px" (the v11 `props.min|default('280px')`
	// chain). The value is emitted verbatim (no width-shape regex in the v11
	// template — unlike header_decor) and is contextually escaped by
	// html/template in the style attribute.
	Min string `json:"min,omitempty"`
}

// DefaultProps returns the v11 component.json default props (variant "auto",
// min "280px"), mirroring fixtures/default.json.
func DefaultProps() Props {
	return Props{Variant: VariantAuto, Min: DefaultMin}
}

// NormalizeProps applies the v11 default chain without mutating the input,
// mirroring the Twig `{% set %}` expressions:
//
//	variant = props.variant|default('auto')
//	min     = props.min|default('280px')
//
// Twig's `|default` replaces only an exactly-empty (or undefined) value, so a
// whitespace-only value is kept verbatim and an unknown variant is left as-is
// (the render's `variant == 'rankmods'` test then selects the auto branch).
func NormalizeProps(p Props) Props {
	out := p
	if out.Variant == "" {
		out.Variant = VariantAuto
	}
	if out.Min == "" {
		out.Min = DefaultMin
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props. It
// rejects an unknown variant (the component.json enum), the props-schema half
// of the contract — the opposite of NormalizeProps' silent fallback. The "min"
// prop is a plain string in component.json (no shape constraint), so it is not
// validated here.
func (p Props) Validate() error {
	if !contains(VariantValues, p.Variant) {
		return fmt.Errorf("props.variant: %q not in %v", p.Variant, VariantValues)
	}
	return nil
}

// PropSchema is one component.json props entry. Only the fields the component
// definition reads are kept: type, default (carried as data, mirroring
// component.json), enum values and trait.
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"` // enum allowed values
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"variant": {Type: "enum", Default: VariantAuto, Values: VariantValues, Trait: "grid_variant"},
		"min":     {Type: "string", Default: DefaultMin, Trait: "grid_min"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (peer_styles / assets / props / context),
// so marshaling Meta yields a catalog entry comparable to the v11
// component.json. The component.json declares no "styleMode" and no "slots"
// block: grid's children live in the implicit positional slots.children slot,
// and its palette defaults to true (a component.json without a "palette" key
// is palette-visible — PageBuilderKitCatalog.php:225).
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    true,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
