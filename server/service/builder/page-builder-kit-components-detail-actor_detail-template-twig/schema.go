package actordetail

// Component identity, mirroring v11
// page-builder-kit/components/detail/actor_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "actor_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_actor_detail"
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

// PageTypes are the component.json context.pageTypes for actor_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires. actor_detail reads only the
// current actor object (obj.actor_*), so the list is empty (the v11
// component.json declares an empty requires array).
var Requires = []string{}

// Prop schema bounds/defaults for num (component.json props.num min/max/default).
const (
	// NumMin is the lower bound (inclusive) of num.
	NumMin = 4
	// NumMax is the upper bound (inclusive) of num.
	NumMax = 48
	// NumDefault is the component.json default item count.
	NumDefault = 12
	// SchemaVodTitleDefault is component.json props.vod_title.default (the
	// empty designer default). The template's `p.vod_title|default('相关推荐')`
	// resolves an empty title to the effective default, DefaultVodTitle.
	SchemaVodTitleDefault = ""
	// DefaultVodTitleLang is component.json props.vod_title_lang.default and
	// the effective default (string_xgtj → 相关推荐).
	DefaultVodTitleLang = "string_xgtj"
)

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
// field-for-field. The type/min/max/trait fields match
// server/service/builder/pagebuilder kitdata.go componentSchemas["actor_detail"].
func Schema() map[string]PropSchema {
	min := NumMin
	max := NumMax
	return map[string]PropSchema{
		"show_intro":     {Type: "boolean", Default: true, Trait: "show_intro"},
		"num":            {Type: "number", Default: NumDefault, Min: &min, Max: &max, Trait: "count"},
		"vod_title":      {Type: "string", Default: SchemaVodTitleDefault, Trait: "title"},
		"vod_title_lang": {Type: "string", Default: DefaultVodTitleLang, Trait: "title_lang"},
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
