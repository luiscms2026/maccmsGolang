package usermemberhub

// Component identity, mirroring v11
// page-builder-kit/components/member/user_member_hub/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "user_member_hub"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_user_member_hub"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/member/user_member_hub/template.twig"
)

// PageTypes are the component.json context.pageTypes for user_member_hub.
// The block is only mounted on member pages (the v11 component.json declares
// context.pageTypes: ["member"]).
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: user_member_hub reads only the runtime
// user object (a zero user_id renders the guest branch), which the SSR layer
// always provides.
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for user_member_hub).
var PeerStyles = []string{}

// PropSchema is one component.json props entry. user_member_hub declares an
// empty props object (no designer-configurable props), so the schema is empty
// by construction — the block is driven solely by the runtime user object.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field (an empty object). The pagebuilder sanitizer registers
// componentSchemas["user_member_hub"] = {} (kitdata.go), so no typed props
// exist at either layer.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (id / label_key / category / kind /
// palette / peer_styles / assets / props / context), so marshaling Meta yields
// a catalog entry comparable to the v11 component.json. The v11 component.json
// also carries a styleMode: "component" presentation hint; like the sibling
// member components it is a designer-only field not captured by this catalog.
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
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
