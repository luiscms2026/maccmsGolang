package playslisttemplate

// Component identity, mirroring v11
// page-builder-kit/components/member/plays_list/component.json.
const (
	// ComponentID is the page-builder-kit component id ("plays_list").
	ComponentID = "plays_list"
	// LabelKey is the designer label translation key (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_plays_list"
	// Category is the component category (component.json category).
	Category = "member"
	// Kind is the component kind (component.json kind).
	Kind = "member"
	// CSSAsset is the component stylesheet filename (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the component script filename (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/member/plays_list/template.twig"
)

// PeerStyles are the component.json peer_styles (empty for plays_list).
var PeerStyles = []string{}

// PageTypes are the component.json context.pageTypes for plays_list.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty for plays_list).
var Requires = []string{}

// DefaultShowClear is the component.json props.show_clear default (true).
const DefaultShowClear = true

func boolPtr(v bool) *bool { return &v }

// Props is the typed v11 component.json "props" schema for plays_list. The
// single boolean is a pointer so an explicit false is distinguished from
// "unset": the v11 template reads `p.show_clear is defined ? p.show_clear :
// true` (not `|default`), so a designer can hide the clear-all button while the
// absent key falls back to true.
type Props struct {
	// ShowClear toggles the clear-all button; nil means unset (default true).
	ShowClear *bool `json:"show_clear,omitempty"`
}

// DefaultProps returns the v11 component.json props defaults (show_clear true),
// mirroring fixtures/default.json {"show_clear": true}.
func DefaultProps() Props {
	return Props{ShowClear: boolPtr(DefaultShowClear)}
}

// Normalize applies the render-time defaults. An unset show_clear (nil) falls
// back to true, matching the template's `p.show_clear is defined ? … : true`.
func (p Props) Normalize() Props {
	if p.ShowClear == nil {
		p.ShowClear = boolPtr(DefaultShowClear)
	}
	return p
}

// Validate performs a strict schema check. show_clear is a boolean and carries
// no constraint beyond its type, so any Props value is valid.
func (p Props) Validate() error { return nil }

// PropSchema is one component.json props entry (type/default/values/trait).
// The default lives here (and in DefaultProps) mirroring component.json
// props.show_clear.default = true; the pagebuilder sanitizer (kitdata.go
// componentSchemas) carries no default, the scaffold carries it.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Values  []any  `json:"values,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json for plays_list field-for-field.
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

// Schema returns the component.json props schema as data: the single
// show_clear boolean toggle (default true, trait "show_clear"), matching the
// v11 component.json and kitdata.go componentSchemas["plays_list"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_clear": {Type: "boolean", Default: DefaultShowClear, Trait: "show_clear"},
	}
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
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
