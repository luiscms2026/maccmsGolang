package secheading

// Component identity, mirroring v11
// page-builder-kit/components/layout/sec_heading/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "sec_heading"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_sec_heading"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("heading").
	Kind = "heading"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Defaults applied by the template's `|default` chain.
const (
	// DefaultUnit is the component.json props.unit default and the template's
	// `props.unit|default('条')` fallback.
	DefaultUnit = "条"
	// DefaultUnitLang is the template's
	// `props.unit_lang|default('string_gbook_t')` fallback. unit_lang is
	// runtime-injected (not in component.json).
	DefaultUnitLang = "string_gbook_t"
)

// PageTypes are the component.json context.pageTypes for sec_heading.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty for sec_heading).
var Requires = []string{}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render (the template's `|default` set expressions), not by the schema — the
// same split as the other component packages.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. sec_heading has three designer-facing props (title, unit,
// title_lang); unit_lang and total are runtime-injected and therefore absent,
// exactly like channel_strip's type_ids. This matches
// server/service/builder/pagebuilder kitdata.go componentSchemas["sec_heading"]
// (which declares the same three keys, with the title/unit traits).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":      {Type: "string", Default: "", Trait: "title"},
		"unit":       {Type: "string", Default: DefaultUnit, Trait: "unit"},
		"title_lang": {Type: "string", Default: ""},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / peer_styles / assets / props /
// context), so marshaling Meta yields a catalog entry comparable to the v11
// component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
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
		Palette:    false,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
