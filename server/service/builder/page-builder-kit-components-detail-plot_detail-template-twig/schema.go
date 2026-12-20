package plotdetail

// Component identity, mirroring v11
// page-builder-kit/components/detail/plot_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "plot_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_plot_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for plot_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires: plot_detail reads the
// current vod object (obj.vod_plot_list / vod_pic / vod_name / vod_id), so the
// list declares "vod".
var Requires = []string{"vod"}

// PropSchema is one component.json props entry. plot_detail has no
// designer-configurable props (component.json props = {}), so the schema is
// empty by construction; the struct is kept for symmetry with the shared
// pagebuilder sanitizer contract.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Values  []any  `json:"values,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the component.json props schema as data. It is empty: the
// v11 plot_detail template reads only obj.* and param.page (no props), and the
// shared sanitizer declares componentSchemas["plot_detail"] = {}.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{}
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
