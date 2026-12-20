package mangadetail

// Component identity, mirroring v11
// page-builder-kit/components/detail/manga_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "manga_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_manga_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// card values (component.json props.card.values).
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values, in declaration order.
var CardValues = []string{CardPosterH, CardPosterV}

// Ratio defaults. The component.json designer default is "default" (the cover
// keeps the component's natural ratio), but the scaffold (v11
// PageBuilderKitScaffoldDefaults) and the template's `p.ratio|default('3-4')`
// resolve an unset ratio to the vertical 3:4 frame. Schema() reports the
// component.json value; DefaultProps/Render use the scaffold value.
const (
	// SchemaRatioDefault is component.json props.ratio.default.
	SchemaRatioDefault = "default"
	// DefaultRatio is the scaffold/render default ratio (vertical 3:4).
	DefaultRatio = "3-4"
)

// PageTypes are the component.json context.pageTypes for manga_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: manga_detail reads obj.manga_* directly,
// but "requires" is a designer-facing contract list and is empty for this
// component (unlike, e.g., a bind-based panel that names its data source).
var Requires = []string{}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, values (enums),
// trait and the designer default. The runtime default chain (show_chapters/
// show_intro fall back to true, card/ratio fall back to the scaffold defaults)
// is applied by Render/DefaultProps, not by the schema — the same split as the
// pagebuilder sanitizer (kitdata.go componentSchemas has no defaults, the
// scaffold carries them).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The card enum values and traits match
// server/service/builder/pagebuilder kitdata.go componentSchemas["manga_detail"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_chapters": {Type: "boolean", Default: true, Trait: "show_chapters"},
		"show_intro":    {Type: "boolean", Default: true, Trait: "show_intro"},
		"card":          {Type: "enum", Default: CardPosterV, Values: CardValues, Trait: "card"},
		"ratio":         {Type: "string", Default: SchemaRatioDefault, Trait: "cover_ratio"},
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
