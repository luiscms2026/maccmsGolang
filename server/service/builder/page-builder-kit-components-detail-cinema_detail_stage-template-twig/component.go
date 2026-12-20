package cinemadetailstage

// Component identity, mirrored from v11
// page-builder-kit/components/detail/cinema_detail_stage/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "cinema_detail_stage"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_cinema_detail_stage"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/detail/cinema_detail_stage/template.twig"
)

// PageTypes are the component.json context.pageTypes. cinema_detail_stage is a
// detail-page hero, so it is only offered on detail pages.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires. The template reads
// obj.vod_id as its guard (and obj.*), so the render contract requires the
// vod detail object.
var Requires = []string{"obj.vod_id"}

// PropSchema is one component.json props entry. cinema_detail_stage declares
// no designer props ("props": {}), so no entries are ever populated; the type
// is kept so Component().Props has a stable, non-nil Go type.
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

// Meta mirrors the v11 component.json for cinema_detail_stage.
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

// Schema returns the component.json props schema. It is empty by construction:
// v11 component.json declares "props": {} — the block has no designer-
// configurable props (all render inputs are the vod detail object and the
// resolved URLs). The empty map is returned (never nil) so consumers can range
// over it safely.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{}
}

// Component returns the full component.json-equivalent metadata. Palette is
// false and StyleMode is "component" (mirroring the v11 component.json), and
// PeerStyles is empty.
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
