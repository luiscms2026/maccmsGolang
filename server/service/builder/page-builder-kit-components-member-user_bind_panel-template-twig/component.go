package userbindpanel

// Component identity, mirroring v11
// page-builder-kit/components/member/user_bind_panel/component.json.
const (
	// ComponentID is the component id ("user_bind_panel").
	ComponentID = "user_bind_panel"
	// LabelKey is the admin i18n key for the component label
	// (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_user_bind_panel"
	// Category is the component category (component.json category).
	Category = "member"
	// Kind is the component kind (component.json kind).
	Kind = "member"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// CSSAsset is the component stylesheet filename (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the component script filename (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/member/user_bind_panel/template.twig"
)

// PeerStyles are the component.json peer_styles (empty for user_bind_panel).
var PeerStyles = []string{}

// PageTypes are the component.json context.pageTypes for user_bind_panel.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty for user_bind_panel:
// the bind state / channels are controller-assigned, not an object guard).
var Requires = []string{}

// Props is the typed v11 component.json "props" schema for user_bind_panel.
// The v11 component.json declares no designer props (`"props": {}`), so this is
// an empty struct. The bind channel (ac), the read-only bound state, the
// current user and the msg channel availability are controller/SSR-assigned
// render inputs (see Config), not designer props.
type Props struct{}

// DefaultProps returns the v11 component.json default props (none).
func DefaultProps() Props { return Props{} }

// Normalize applies the render-time defaults. There are no props, so it is the
// identity.
func (p Props) Normalize() Props { return p }

// Validate performs a strict schema check. There are no props, so any Props is
// valid.
func (p Props) Validate() error { return nil }

// PropSchema is one component.json props entry. user_bind_panel declares none,
// so the type exists only for API parity with the other page-builder
// components.
type PropSchema struct {
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	Trait  string   `json:"trait,omitempty"`
}

// Schema returns the component.json props schema as data. user_bind_panel
// declares no props, so it is empty (matching kitdata.go
// componentSchemas["user_bind_panel"] = {}).
func Schema() map[string]PropSchema { return map[string]PropSchema{} }

// Meta mirrors the component.json for user_bind_panel.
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
	// Context mirrors component.json context.
	PageTypes []string `json:"page_types"`
	Requires  []string `json:"requires"`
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
		PageTypes:  append([]string{}, PageTypes...),
		Requires:   append([]string{}, Requires...),
	}
}
