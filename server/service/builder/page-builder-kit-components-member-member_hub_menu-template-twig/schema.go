package memberhubmenu

// Component identity, mirroring v11
// page-builder-kit/components/member/member_hub_menu/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "member_hub_menu"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_member_hub_menu"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for member_hub_menu.
// The block is only mounted on member pages (the v11 component.json declares
// context.pageTypes: ["member"]).
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: member_hub_menu reads only the props.active
// (plus the fixed nine-entry menu table), both of which are always present.
var Requires = []string{}

// Prop schema defaults (component.json props.active).
const (
	// ActiveDefault is component.json props.active.default ("").
	ActiveDefault = ""
	// ActiveTrait is component.json props.active.trait.
	ActiveTrait = "member_active"
)

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, trait and the
// designer default. The runtime default chain (props.active → legacy active →
// "") is applied by Render/effectiveActive, not by the schema — the same split
// as the pagebuilder sanitizer (kitdata.go componentSchemas carries no
// defaults, the scaffold carries them).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The active type/trait match
// server/service/builder/pagebuilder kitdata.go
// componentSchemas["member_hub_menu"] (which carries {Type: "string",
// Trait: "member_active"}), plus the component.json default "".
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"active": {Type: "string", Default: ActiveDefault, Trait: ActiveTrait},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (id / label_key / category / kind /
// palette / peer_styles / assets / props / context), so marshaling Meta yields
// a catalog entry comparable to the v11 component.json.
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
