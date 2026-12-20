package membershellsheet

// Component identity, mirroring v11
// page-builder-kit/components/member/member_shell_sheet/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "member_shell_sheet"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_member_shell_sheet"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Prop defaults (component.json props).
const (
	// TitleDefault is component.json props.title.default ("个人中心").
	TitleDefault = "个人中心"
	// ShowHubDefault is component.json props.show_hub.default (true).
	ShowHubDefault = true
	// RequireLoginDefault is component.json props.require_login.default (true).
	RequireLoginDefault = true
	// ActiveDefault is component.json props.active.default ("index").
	ActiveDefault = "index"
)

// TitleLangKey is the default title_lang i18n key emitted when neither
// props.title nor the legacy title is defined (the default Chinese "个人中心"
// is then localizable via data-lang="user_grzx").
const TitleLangKey = "user_grzx"

// PageTypes are the component.json context.pageTypes for member_shell_sheet.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// SlotNames are the component.json slots keys (the single "body" slot).
var SlotNames = []string{"body"}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, values (enums),
// min/max, trait and the designer default. The runtime default chain is applied
// by Render/normalize, not by the schema — the same split as the pagebuilder
// sanitizer (kitdata.go componentSchemas carries no defaults).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. None of the four props carries an enum/min/max (the shared
// sanitizer has no drop condition for member_shell_sheet), matching kitdata.go
// componentSchemas["member_shell_sheet"].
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
		PeerStyles: []string{},
		Slots:      map[string][]any{"body": {}},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
