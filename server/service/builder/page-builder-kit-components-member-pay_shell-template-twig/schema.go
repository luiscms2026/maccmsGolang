package payshell

// Component identity, mirroring v11
// page-builder-kit/components/member/pay_shell/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "pay_shell"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_pay_shell"
	// Category is the component category ("member").
	Category = "member"
	// Kind is the component kind ("member").
	Kind = "member"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// default_tab enum values (component.json props.default_tab.values).
const (
	DefaultTabRecharge = "recharge"
	DefaultTabUpgrade  = "upgrade"
)

// DefaultTabValues are the allowed default_tab enum values, in declaration order.
var DefaultTabValues = []string{DefaultTabRecharge, DefaultTabUpgrade}

// variant enum values (component.json props.variant.values).
const (
	VariantDefault = "default"
	VariantMinimal = "minimal"
)

// VariantValues are the allowed variant enum values, in declaration order.
var VariantValues = []string{VariantDefault, VariantMinimal}

// Prop schema defaults (component.json props).
const (
	// DefaultTabDefault is component.json props.default_tab.default.
	DefaultTabDefault = DefaultTabRecharge
	// VariantDefault is component.json props.variant.default.
	VariantDefaultProp = VariantDefault
)

// PageTypes are the component.json context.pageTypes for pay_shell.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires. The v11 component.json
// declares an empty requires array.
var Requires = []string{}

// PropSchema is one component.json props entry. Only the fields the component
// definition and the shared sanitizer read are kept: type, values (enums),
// trait and the designer default.
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The enum values/traits match
// server/service/builder/pagebuilder kitdata.go
// componentSchemas["pay_shell"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"default_tab": {Type: "enum", Default: DefaultTabDefault, Values: append([]string{}, DefaultTabValues...), Trait: "default_tab"},
		"variant":     {Type: "enum", Default: VariantDefaultProp, Values: append([]string{}, VariantValues...), Trait: "member_visual"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / peer_styles / assets / props /
// context), so marshaling Meta yields a catalog entry comparable to the v11
// component.json.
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
