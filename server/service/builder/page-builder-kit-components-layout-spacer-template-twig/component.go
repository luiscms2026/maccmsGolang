package spacer

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11
// page-builder-kit/components/layout/spacer/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "spacer"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_spacer"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("spacer").
	Kind = "spacer"
	// StyleMode is the component.json "styleMode": the spacer owns its own
	// stylesheet rather than borrowing a peer's ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js). It is
	// declared here so the asset pipeline can load it, but the template does
	// not inline a <script>; script.js is a static no-op
	// ((function () { 'use strict'; })();) loaded out-of-band by the page shell.
	JSAsset = "script.js"
)

// size values (component.json props.size.values).
const (
	// SizeSmall is the small spacer (12px).
	SizeSmall = "sm"
	// SizeMedium is the default medium spacer (24px).
	SizeMedium = "md"
	// SizeLarge is the large spacer (48px).
	SizeLarge = "lg"
)

// SizeValues are the allowed size enum values, in declaration order.
var SizeValues = []string{SizeSmall, SizeMedium, SizeLarge}

// height tokens, mirroring the v11 template.twig heights map
// {'sm': '12px', 'md': '24px', 'lg': '48px'}. The renderer never emits any
// other length: an unknown size falls back to the md height via the template's
// `heights[size]|default('24px')`.
const (
	// HeightSmall is the sm spacer height.
	HeightSmall = "12px"
	// HeightMedium is the md spacer height (also the unknown-size fallback).
	HeightMedium = "24px"
	// HeightLarge is the lg spacer height.
	HeightLarge = "48px"
)

// PageTypes are the component.json context.pageTypes for spacer.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty for spacer: it reads
// no data source, only its own size prop).
var Requires = []string{}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, values (enums),
// trait and the designer default. The runtime default chain (an empty size
// resolves to md, an unknown size renders at the md height) is applied by
// Render/DefaultProps, not by the schema — the same split as the pagebuilder
// sanitizer (kitdata.go componentSchemas has no defaults, the scaffold carries
// them).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The size enum values and trait match
// server/service/builder/pagebuilder kitdata.go componentSchemas["spacer"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"size": {Type: "enum", Default: SizeMedium, Values: SizeValues, Trait: "spacer_size"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (styleMode / peer_styles / assets / props
// / context); the v11 spacer component.json declares no "palette" key, so none
// is reproduced here.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"styleMode"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    MetaContext           `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		StyleMode:  StyleMode,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Props is the typed v11 component.json "props" schema for spacer. The only
// designer prop is size (enum sm|md|lg, default md).
type Props struct {
	// Size selects the spacer height: "sm" (12px), "md" (24px) or "lg" (48px).
	// Empty means unset (default "md"); an unknown value renders at the md
	// height (24px) via the template's `|default('24px')` fallback.
	Size string `json:"size,omitempty"`
}

// DefaultProps returns the component.json props defaults (size md), mirroring
// fixtures/default.json.
func DefaultProps() Props {
	return Props{Size: SizeMedium}
}

// NormalizeProps applies the v11 template's `props.size|default('md')` chain:
// the size is trimmed and an empty value becomes "md". It never mutates the
// input. It does not reject an unknown size here — like the Twig template, the
// render coerces it to the md height (24px); the strict counterpart is
// Validate.
func NormalizeProps(p Props) Props {
	out := p
	out.Size = strings.TrimSpace(p.Size)
	if out.Size == "" {
		out.Size = SizeMedium
	}
	return out
}

// HeightPx mirrors the template's `heights[size]|default('24px')` lookup:
// sm → 12px, lg → 48px, anything else (md, empty, unknown) → 24px. The result
// is always one of the three fixed tokens.
func HeightPx(size string) string {
	switch size {
	case SizeSmall:
		return HeightSmall
	case SizeLarge:
		return HeightLarge
	default:
		return HeightMedium
	}
}

// Validate performs a strict schema check: size must be one of the declared
// enum values sm|md|lg. It is the props-schema half of the contract, the
// opposite of the template's silent `|default` coercion.
func (p Props) Validate() error {
	if !contains(SizeValues, p.Size) {
		return fmt.Errorf("props.size: %q not in %v", p.Size, SizeValues)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
