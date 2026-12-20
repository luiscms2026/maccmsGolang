package websitedetail

// Component identity, mirroring v11
// page-builder-kit/components/detail/website_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "website_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_website_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// StyleMode mirrors component.json styleMode: the component uses only its
	// peer stylesheet (shared/css/entity_detail.css), not an inlined block.
	StyleMode = "peer_only"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PeerStyles are the component.json peer_styles (the shared entity-detail css).
var PeerStyles = []string{"shared/css/entity_detail.css"}

// PageTypes are the component.json context.pageTypes for website_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires: the component reads the
// current website object and renders nothing without obj.website_id.
var Requires = []string{"obj.website_id"}

// IconName is the CTA icon (the channel-map glyph), rendered through the
// shared component_icon.twig wrapper in mode "img" with an empty label
// (aria-hidden). Its src is PathTpl + "page-builder-components/website_detail/
// icons/channel-map.svg".
const IconName = "channel-map"

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render/normalizeConfig (the same split as the pagebuilder sanitizer, where
// defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The type/default/trait fields match
// server/service/builder/pagebuilder kitdata.go componentSchemas["website_detail"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / styleMode / peer_styles /
// assets / props / context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"styleMode,omitempty"`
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
