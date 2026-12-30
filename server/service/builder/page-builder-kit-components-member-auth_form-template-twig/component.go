// Package authform is the Go rendering component for the v11 page-builder-kit
// auth_form member block (PB67). auth_form renders the unified login/register
// form (account + password + optional invite code + submit), with a csrf token.
// The csrf token is injected through Context; the chevron-down icon and the
// eye/password icons are component-local and inlined. See doc.go for scope and
// W07 gaps.
package authform

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "auth_form"
	LabelKey    = "admin/themedesign/pb_block_auth_form"
	Category    = "member"
	Kind        = "member"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Props is the typed component.json "props" schema for auth_form.
type Props struct {
	// ExpandInvite expands the invite-code field by default.
	ExpandInvite bool `json:"expand_invite"`
}

// DefaultProps returns the component.json defaults (expand_invite false).
func DefaultProps() Props {
	return Props{}
}

// Normalize applies the render-time default chain (no-op for booleans).
func (p Props) Normalize() Props {
	return p
}

// Validate performs a strict schema check (expand_invite boolean → valid).
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"expand_invite": {Type: "boolean", Default: false, Trait: "expand_invite"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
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
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Context mirrors the runtime globals the template reads.
type Context struct {
	// CSRF is csrf_token for the hidden __token__ input.
	CSRF string `json:"csrf_token"`
}

// Config is the full render input for auth_form.
type Config struct {
	Props   Props   `json:"props"`
	Context Context `json:"context"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
