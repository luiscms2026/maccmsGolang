package artdetailnoveltemplate

// Component identity, mirrored from v11
// page-builder-kit/components/detail/art_detail_novel/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "art_detail_novel"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_art_detail_novel"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// SourcePath is the v11 template path.
	SourcePath = "page-builder-kit/components/detail/art_detail_novel/template.twig"
)

// PageTypes are the component.json context.pageTypes for art_detail_novel: the
// block renders only on the novel detail page.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// PropSchema is one component.json props entry (type/default/trait). The v11
// props sanitizer already mirrors these fields in pagebuilder/kitdata.go
// componentSchemas["art_detail_novel"]; this package is the render/schema twin.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field: show_toc / show_intro, both boolean with default true.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_toc":   {Type: "boolean", Default: true, Trait: "show_toc"},
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for art_detail_novel field-for-field
// (id / label_key / category / kind / palette / peer_styles / assets / props /
// context).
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
