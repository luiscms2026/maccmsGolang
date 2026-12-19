package channelstrip

// Component identity, mirroring v11
// page-builder-kit/components/chrome/channel_strip/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "channel_strip"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_channel_strip"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for channel_strip.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires. channel_strip reads only
// the maccms globals, which are always present, so the list is empty (the v11
// component.json declares an empty requires array).
var Requires = []string{}

// Prop schema bounds for chip_limit (component.json props.chip_limit min/max).
const (
	// ChipLimitMin is the lower bound (inclusive) of chip_limit.
	ChipLimitMin = 3
	// ChipLimitMax is the upper bound (inclusive) of chip_limit.
	ChipLimitMax = 20
	// ChipLimitDefault is the component.json default chip count.
	ChipLimitDefault = 11
)

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render/normalizeConfig, not by the schema (same split as the pagebuilder
// sanitizer, where defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The runtime-injected type_ids prop is intentionally absent:
// it is not a designer-facing prop in component.json (it is bound from the
// theme-design navbar by the compiler, see resolveChromeBlocks default
// type_ids => []), so it lives on Props but not in this schema. The type/trait/
// min/max fields match server/service/builder/pagebuilder kitdata.go
// componentSchemas["channel_strip"].
func Schema() map[string]PropSchema {
	min := ChipLimitMin
	max := ChipLimitMax
	return map[string]PropSchema{
		"compact":    {Type: "boolean", Default: false, Trait: "channel_compact"},
		"chip_limit": {Type: "number", Default: ChipLimitDefault, Min: &min, Max: &max, Trait: "channel_chips"},
		"show_icons": {Type: "boolean", Default: true, Trait: "channel_icons"},
		"show_more":  {Type: "boolean", Default: true, Trait: "channel_more"},
		"show_live":  {Type: "boolean", Default: false, Trait: "channel_live"},
		"show_gbook": {Type: "boolean", Default: true, Trait: "channel_gbook"},
		"show_map":   {Type: "boolean", Default: true, Trait: "channel_map"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / assets / props / context), so
// marshaling Meta yields a catalog entry comparable to the v11 component.json.
type Meta struct {
	ID       string                `json:"id"`
	LabelKey string                `json:"label_key"`
	Category string                `json:"category"`
	Kind     string                `json:"kind"`
	Palette  bool                  `json:"palette"`
	Assets   map[string]string     `json:"assets"`
	Props    map[string]PropSchema `json:"props"`
	Context  MetaContext           `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:       ComponentID,
		LabelKey: LabelKey,
		Category: Category,
		Kind:     Kind,
		Palette:  true,
		Assets:   map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:    Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
