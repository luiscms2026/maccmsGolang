package membershell

// Component identity, mirroring v11
// page-builder-kit/components/member/member_shell/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "member_shell"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_member_shell"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/member/member_shell/template.twig"
)

// Prop defaults (component.json props).
const (
	// TitleDefault is component.json props.title.default.
	TitleDefault = "个人中心"
	// ShowHubDefault is component.json props.show_hub.default.
	ShowHubDefault = true
	// RequireLoginDefault is component.json props.require_login.default.
	RequireLoginDefault = true
	// ActiveDefault is component.json props.active.default.
	ActiveDefault = "index"
)

// PageTypes are the component.json context.pageTypes for member_shell.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array: member_shell reads only the user object
// and the designer slots, which the SSR layer always provides (a zero user_id
// renders the guest branch).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for member_shell).
var PeerStyles = []string{}

// SlotNames are the component.json slots keys (the single "body" slot).
var SlotNames = []string{"body"}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, the designer
// default and the trait. The runtime default chain is applied by Render, not
// by the schema — the same split as the pagebuilder sanitizer (kitdata.go
// componentSchemas carries no defaults, the scaffold carries them).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field (title / show_hub / require_login / active). The string and
// boolean types and the traits match server/service/builder/pagebuilder
// kitdata.go componentSchemas["member_shell"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":         {Type: "string", Default: TitleDefault, Trait: "title"},
		"show_hub":      {Type: "boolean", Default: ShowHubDefault, Trait: "show_hub"},
		"require_login": {Type: "boolean", Default: RequireLoginDefault, Trait: "require_login"},
		"active":        {Type: "string", Default: ActiveDefault, Trait: "member_active"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / peer_styles / slots / assets /
// props / context), so marshaling Meta yields a catalog entry comparable to the
// v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Slots      map[string][]any      `json:"slots"`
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
		Slots:      map[string][]any{"body": {}},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
