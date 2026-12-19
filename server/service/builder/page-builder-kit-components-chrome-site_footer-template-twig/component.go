package sitefooter

import (
	"fmt"
	"strings"
)

// Component identity, mirrored from v11
// page-builder-kit/components/chrome/site_footer/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "site_footer"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_site_footer"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Props defaults (component.json props).
const (
	// VariantDefault is the component.json props.variant default.
	VariantDefault = "default"
	// VariantCompact is the only other allowed variant value.
	VariantCompact = "compact"
	// DefaultTypeLimit is the component.json props.type_limit default and the
	// template's clamp floor for values < 1.
	DefaultTypeLimit = 6
	// DefaultTagline is the template's site_description fallback
	// (`maccms.site_description|default('精选影视，随时开播')`).
	DefaultTagline = "精选影视，随时开播"
)

// PageTypes are the component.json context.pageTypes for site_footer.
var PageTypes = []string{"home", "list", "detail", "play", "member", "rank", "gbook"}

// Requires are the component.json context.requires (empty for site_footer).
var Requires = []string{}

// VariantValues are the component.json props.variant.values enum.
var VariantValues = []string{VariantDefault, VariantCompact}

// boolPtr returns a pointer to v (Props show_* booleans).
func boolPtr(v bool) *bool { return &v }

// intPtr returns a pointer to v (Props type_limit).
func intPtr(v int) *int { return &v }

// Props is the typed v11 component.json "props" schema for site_footer.
type Props struct {
	// Variant is the layout variant: "default" (full footer) or "compact"
	// (strip footer). Anything else coerces to "default" on render.
	Variant string `json:"variant,omitempty"`
	// Copyright is the explicit footer copyright text; "" falls back to the
	// theme design footer_copyright, then "© " + site name.
	Copyright string `json:"copyright,omitempty"`
	// ShowNav toggles the nav section (type links + static links). nil means
	// "use the default true" (the v11 `props.show_nav is defined ? … : true`).
	ShowNav *bool `json:"show_nav,omitempty"`
	// ShowFriends toggles the friend-links section. nil means true.
	ShowFriends *bool `json:"show_friends,omitempty"`
	// ShowLinks toggles the custom-links section. nil means true.
	ShowLinks *bool `json:"show_links,omitempty"`
	// Logo is an optional custom footer logo (image URL or relative path
	// resolved by mac_url_img). Empty or a default-logo marker renders the
	// shared brand lockup instead.
	Logo string `json:"logo,omitempty"`
	// TypeLimit caps the number of type links shown; < 1 clamps to 6 and
	// triggers the "has more" link when exceeded.
	TypeLimit *int `json:"type_limit,omitempty"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{
		Variant:     VariantDefault,
		ShowNav:     boolPtr(true),
		ShowFriends: boolPtr(true),
		ShowLinks:   boolPtr(true),
		TypeLimit:   intPtr(DefaultTypeLimit),
	}
}

// NormalizeProps applies the v11 default chain, mirroring the template's
// `props.variant|default('default')` / `props.copyright|default|trim` /
// `props.show_nav is defined ? … : true` / `props.type_limit|default(6)` set
// expressions: the variant coerces to "default"/"compact", the strings are
// trimmed, nil booleans become true and a nil or <1 type_limit becomes 6. It
// never mutates the input and never clamps/rejects here (Render does the
// variant coercion, like the Twig template).
func NormalizeProps(p Props) Props {
	out := p
	out.Variant = NormalizeVariant(p.Variant)
	out.Copyright = strings.TrimSpace(p.Copyright)
	out.Logo = strings.TrimSpace(p.Logo)
	if out.ShowNav == nil {
		out.ShowNav = boolPtr(true)
	}
	if out.ShowFriends == nil {
		out.ShowFriends = boolPtr(true)
	}
	if out.ShowLinks == nil {
		out.ShowLinks = boolPtr(true)
	}
	if out.TypeLimit == nil || *out.TypeLimit < 1 {
		out.TypeLimit = intPtr(DefaultTypeLimit)
	}
	return out
}

// NormalizeVariant mirrors template.twig lines 2-3: only exactly "compact" is
// kept, everything else ("" / "default" / "COMPACT" / any other value)
// coerces to "default".
func NormalizeVariant(v string) string {
	if strings.TrimSpace(v) == VariantCompact {
		return VariantCompact
	}
	return VariantDefault
}

// PropSchema is one component.json props entry. Defaults are handled by
// DefaultProps, not by the schema (same split as the pagebuilder sanitizer).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the component.json props schema, field by field.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"variant":      {Type: "enum", Default: VariantDefault, Values: VariantValues, Trait: "footer_variant"},
		"copyright":    {Type: "string", Default: "", Trait: "footer_copyright"},
		"show_nav":     {Type: "boolean", Default: true, Trait: "footer_show_nav"},
		"show_friends": {Type: "boolean", Default: true, Trait: "footer_show_friends"},
		"show_links":   {Type: "boolean", Default: true, Trait: "footer_show_links"},
		"logo":         {Type: "image", Default: ""},
		"type_limit":   {Type: "number", Default: DefaultTypeLimit, Trait: "footer_type_limit"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for site_footer.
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

// Validate performs a strict schema check, mirroring the drop conditions of
// v11 PageBuilderPropsSanitizer::sanitize for the site_footer schema: a
// variant outside the enum and a type_limit <= 0 are dropped by the sanitizer
// (a data-loss signal — the footer silently renders the defaults), so they are
// reported as errors here rather than silently rendered. The show_* booleans
// are coerced (filter_var), not dropped, and the string/image fields are
// filterXss + length-capped by the sanitizer, which are not reproduced here.
//
// This is deliberately stricter than Render: the v11 template coerces an
// invalid variant to "default" and a type_limit < 1 to 6 (Render reproduces
// that), while the props sanitizer — the real designer-input boundary — drops
// the field instead. Validate models the sanitizer boundary.
func (p Props) Validate() error {
	if v := strings.TrimSpace(p.Variant); v != "" && v != VariantDefault && v != VariantCompact {
		return fmt.Errorf("site_footer: variant %q not in %v", v, VariantValues)
	}
	if p.TypeLimit != nil && *p.TypeLimit <= 0 {
		return fmt.Errorf("site_footer: type_limit must be > 0, got %d", *p.TypeLimit)
	}
	return nil
}
