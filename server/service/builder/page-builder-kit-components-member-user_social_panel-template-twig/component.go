package usersocialpanel

// Component identity, mirroring v11
// page-builder-kit/components/member/user_social_panel/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "user_social_panel"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_user_social_panel"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for user_social_panel.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty for user_social_panel).
var Requires = []string{}

// Props is the typed v11 component.json "props" schema for user_social_panel.
// It is empty by construction: the v11 component.json declares "props": {} and
// the template reads no designer props — the dynamics/following/messages
// workspace is hydrated client-side by script.js, so there is nothing to
// configure.
type Props struct{}

// DefaultProps returns the v11 component.json default props (none). It exists
// so the component follows the same Props/DefaultProps/Validate shape as the
// sibling components, even though the props set is empty.
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check on the designer-facing props. There
// are no props and no constraints, so it always returns nil.
func (p Props) Validate() error { return nil }

// PropSchema is one component.json props entry (the fields the designer and
// sanitizer read). user_social_panel declares no props, so this type exists
// only for Meta shape parity with the sibling components.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for user_social_panel.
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
	Context    ContextSchema         `json:"context"`
}

// Schema returns the component.json props schema as data. It is empty —
// user_social_panel declares "props": {} in component.json, matching the
// shared sanitizer entry componentSchemas["user_social_panel"] = {}
// (pagebuilder/kitdata.go).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{}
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
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
