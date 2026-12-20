package benefitspanel

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/member/benefits_panel/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "benefits_panel"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_benefits_panel"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// SourcePath is the v11 template path.
	SourcePath = "page-builder-kit/components/member/benefits_panel/template.twig"
)

// variant enum values (component.json props.variant.values).
const (
	// VariantDefault is the cinema-gradient hero visual (the default).
	VariantDefault = "default"
	// VariantMinimal is the flat-surface hero visual.
	VariantMinimal = "minimal"
)

// VariantValues are the allowed variant enum values, in declaration order.
var VariantValues = []string{VariantDefault, VariantMinimal}

// PageTypes are the component.json context.pageTypes for benefits_panel: the
// block renders only on member pages.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty).
var PeerStyles = []string{}

// Props is the typed designer props for benefits_panel (component.json "props").
type Props struct {
	// Variant selects the hero visual: "default" (cinema gradient) or "minimal"
	// (flat surface). Empty means unset (default "default").
	Variant string `json:"variant,omitempty"`
}

// DefaultProps returns the component.json props default (variant "default"),
// mirroring fixtures/default.json.
func DefaultProps() Props {
	return Props{Variant: VariantDefault}
}

// NormalizeProps applies the v11 variant default chain without mutating the
// input, mirroring the Twig set expressions:
//
//	{% set variant = props.variant|default('default') %}
//	{% if variant != 'minimal' %}{% set variant = 'default' %}{% endif %}
//
// Any value other than "minimal" (including empty and unknown values) becomes
// "default". The value is not trimmed.
func NormalizeProps(p Props) Props {
	out := p
	if out.Variant != VariantMinimal {
		out.Variant = VariantDefault
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props:
// variant must be empty (unset) or one of default/minimal. Render does NOT call
// Validate: the v11 template coerces any non-"minimal" value to "default", so
// an unknown value still renders as "default". This is the strict counterpart,
// the same split as the pagebuilder sanitizer (kitdata.go).
func (p Props) Validate() error {
	if p.Variant != "" && p.Variant != VariantDefault && p.Variant != VariantMinimal {
		return fmt.Errorf("props.variant: %q not in [%s, %s]", p.Variant, VariantDefault, VariantMinimal)
	}
	return nil
}

// PropSchema is one component.json props entry (type/default/values/trait).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Values  []any  `json:"values,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for benefits_panel field-for-field
// (id / label_key / category / kind / palette / peer_styles / assets / props /
// context).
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

// Schema returns the component.json props schema as data, mirroring
// component.json field-for-field: the single variant enum (default "default",
// values [default, minimal], trait member_visual).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"variant": {
			Type:    "enum",
			Default: VariantDefault,
			Values:  []any{VariantDefault, VariantMinimal},
			Trait:   "member_visual",
		},
	}
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    false,
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
