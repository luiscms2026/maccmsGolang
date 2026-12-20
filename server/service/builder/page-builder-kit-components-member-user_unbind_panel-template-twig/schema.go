package userunbindpanel

// Component identity, mirroring v11
// page-builder-kit/components/member/user_unbind_panel/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "user_unbind_panel"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_user_unbind_panel"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// StyleMode is the component.json "styleMode" ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/member/user_unbind_panel/template.twig"
)

// PageTypes are the component.json context.pageTypes for user_unbind_panel.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: the panel reads only the user object and
// the msg_channels() verification-channel flags, which the SSR layer always
// provides (empty/disabled values simply hide the corresponding row).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for user_unbind_panel).
var PeerStyles = []string{}

// PropSchema is one component.json props entry. user_unbind_panel declares no
// props ("props": {}), so the type exists only for the Meta shape parity with
// the sibling components.
type PropSchema struct {
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	Trait  string   `json:"trait,omitempty"`
}

// Schema returns the component.json props schema as data. It is empty —
// user_unbind_panel declares "props": {} in component.json, matching the shared
// sanitizer entry componentSchemas["user_unbind_panel"] = {} (kitdata.go).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / style_mode / peer_styles /
// assets / props / context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"style_mode"`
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
		StyleMode:  StyleMode,
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
