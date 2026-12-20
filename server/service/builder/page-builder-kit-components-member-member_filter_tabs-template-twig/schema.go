package memberfiltertabs

// Component identity, mirroring v11
// page-builder-kit/components/member/member_filter_tabs/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "member_filter_tabs"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_member_filter_tabs"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// preset values (component.json props.preset.values).
const (
	PresetFavs  = "favs"
	PresetPlays = "plays"
)

// PresetValues are the allowed preset enum values, in declaration order.
var PresetValues = []string{PresetFavs, PresetPlays}

// Prop schema bounds/defaults (component.json props).
const (
	// PresetDefault is component.json props.preset.default.
	PresetDefault = PresetFavs
	// ActiveMidMin is the lower bound (inclusive) of active_mid.
	ActiveMidMin = 0
	// ActiveMidMax is the upper bound (inclusive) of active_mid.
	ActiveMidMax = 99
	// ActiveMidDefault is component.json props.active_mid.default.
	ActiveMidDefault = 0
)

// PageTypes are the component.json context.pageTypes for member_filter_tabs.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: member_filter_tabs reads only the request
// param.mid and the module labels, which are always present.
var Requires = []string{}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, values (enums),
// min/max, trait and the designer default. The runtime default chain (preset
// falls back to "", active_mid to 0) is applied by Render/normalizeConfig, not
// by the schema — the same split as the pagebuilder sanitizer (kitdata.go
// componentSchemas carries no defaults, the scaffold carries them).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The preset enum values/trait and the active_mid min/max
// match server/service/builder/pagebuilder kitdata.go
// componentSchemas["member_filter_tabs"].
func Schema() map[string]PropSchema {
	min := ActiveMidMin
	max := ActiveMidMax
	return map[string]PropSchema{
		"preset":     {Type: "enum", Default: PresetDefault, Values: PresetValues, Trait: "preset"},
		"active_mid": {Type: "number", Default: ActiveMidDefault, Min: &min, Max: &max},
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
