package pagehero

// Component identity, mirroring v11
// page-builder-kit/components/layout/page_hero/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "page_hero"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_page_hero"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("heading").
	Kind = "heading"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for page_hero.
var PageTypes = []string{"home", "list", "detail", "play", "special", "member", "gbook"}

// Requires are the component.json context.requires. page_hero reads only its
// own designer props (plus the shared mac_i18n_key helper), so the list is
// empty (the v11 component.json declares an empty requires array).
var Requires = []string{}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render (the template's `|default` set expressions), not by the schema — the
// same split as the other component packages.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. page_hero has no numeric bounds or enum values: all seven
// props are free strings (plus the actions array), so only type/default/trait
// are populated. This matches server/service/builder/pagebuilder kitdata.go
// componentSchemas["page_hero"] (which declares the same seven keys, with the
// title trait and no bounds).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"kicker":      {Type: "string", Default: ""},
		"kicker_lang": {Type: "string", Default: ""},
		"title":       {Type: "string", Default: "", Trait: "title"},
		"title_lang":  {Type: "string", Default: ""},
		"title_id":    {Type: "string", Default: ""},
		"desc":        {Type: "string", Default: ""},
		"actions":     {Type: "array", Default: []any{}},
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
