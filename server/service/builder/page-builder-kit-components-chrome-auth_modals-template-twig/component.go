package authmodals

// Component identity, mirrored from v11
// page-builder-kit/components/chrome/auth_modals/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "auth_modals"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_auth_modals"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// StyleMode is the style mode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
)

// PageTypes are the component.json context.pageTypes for auth_modals.
var PageTypes = []string{"home", "list", "detail", "play", "member"}

// Props is the typed props for auth_modals. component.json declares an empty
// props block — auth_modals has no designer-configurable props; its visible
// text comes from the runtime auth-modal config (Config), not designer props.
type Props struct{}

// DefaultProps returns the (empty) component props defaults.
func DefaultProps() Props { return Props{} }

// PropSchema is one component.json props entry. It is kept only so the schema
// shape is uniform across the kit; auth_modals has no props.
type PropSchema struct {
	Type   string   `json:"type"`
	Min    *int     `json:"min,omitempty"`
	Max    *int     `json:"max,omitempty"`
	Values []string `json:"values,omitempty"`
	Trait  string   `json:"trait,omitempty"`
	Mid    int      `json:"mid,omitempty"`
}

// Schema returns the props schema as data. It is empty, mirroring
// component.json "props": {}.
func Schema() map[string]PropSchema { return map[string]PropSchema{} }

// Validate performs a strict schema check. There are no props to validate.
func (p Props) Validate() error { return nil }

// Meta is the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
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
		StyleMode:  StyleMode,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset},
		Props:      Schema(),
		PageTypes:  append([]string{}, PageTypes...),
		Requires:   []string{},
	}
}
