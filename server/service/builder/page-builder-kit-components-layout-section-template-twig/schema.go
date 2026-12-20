package section

// Component identity, mirroring v11
// page-builder-kit/components/layout/section/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "section"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_section"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("section").
	Kind = "section"
	// StyleMode mirrors component.json styleMode: the component ships its own
	// stylesheet (style.css), not a peer stylesheet.
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js). It is a
	// static `(function(){})()` stub, never executed server-side.
	JSAsset = "script.js"
)

// Palette is false in component.json: section is a structural layout block
// placed via the scaffold/preset, not a block the designer drags from the
// palette.
const Palette = false

// PeerStyles are the component.json peer_styles (empty: styleMode "component").
var PeerStyles = []string{}

// Slots are the component.json "slots" named-child-slot definitions. section
// declares a single "body" slot that receives the child blocks.
var Slots = map[string][]any{"body": {}}

// PageTypes are the component.json context.pageTypes for section.
var PageTypes = []string{"home", "list", "detail", "member", "rank", "gbook", "play", "special"}

// Requires are the component.json context.requires. section reads only the
// maccms/obj/param globals and its body children, so the list is empty.
var Requires = []string{}

// Enum values for the designer props (component.json props.*.values).
const (
	TitleModeCustom   = "custom"
	TitleModeTypeName = "type_name"

	IconFire       = "fire"
	IconBook       = "book"
	IconCollection = "collection"
	IconBarChart   = "bar-chart"
	IconNewspaper  = "newspaper"
	IconBroadcast  = "broadcast"

	VariantPlain = "plain"
	VariantCard  = "card"

	HeadSortVodShow     = "vod_show"
	HeadSortVodIndex    = "vod_index"
	HeadSortContentShow = "content_show"

	SortRouteIndex = "index"
	SortRouteType  = "type"
	SortRouteShow  = "show"
)

// TitleModeValues are the allowed title_mode enum values (component.json
// props.title_mode.values, in declaration order).
var TitleModeValues = []string{TitleModeCustom, TitleModeTypeName}

// IconValues are the allowed icon enum values (component.json props.icon.values,
// in declaration order). "" is a valid value (no icon).
var IconValues = []string{"", IconFire, IconBook, IconCollection, IconBarChart, IconNewspaper, IconBroadcast}

// VariantValues are the allowed variant enum values (component.json
// props.variant.values, in declaration order).
var VariantValues = []string{VariantPlain, VariantCard}

// HeadSortValues are the allowed head_sort enum values (component.json
// props.head_sort.values, in declaration order). "" is a valid value (no sort).
var HeadSortValues = []string{"", HeadSortVodShow, HeadSortVodIndex, HeadSortContentShow}

// SortRouteValues are the allowed sort_route enum values (component.json
// props.sort_route.values, in declaration order).
var SortRouteValues = []string{SortRouteIndex, SortRouteType, SortRouteShow}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render/buildView (the same split as the pagebuilder sanitizer, where defaults
// live in scaffoldDefaults).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The type/values/trait fields match
// server/service/builder/pagebuilder kitdata.go componentSchemas["section"].
// The runtime-only sort_aria prop (read by the template but absent from
// component.json) is intentionally not declared here.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":      {Type: "string", Default: "", Trait: "title"},
		"title_mode": {Type: "enum", Default: TitleModeCustom, Values: TitleModeValues, Trait: "title_mode"},
		"title_key":  {Type: "string", Default: ""},
		"icon":       {Type: "enum", Default: "", Values: IconValues, Trait: "icon"},
		"variant":    {Type: "enum", Default: VariantPlain, Values: VariantValues, Trait: "variant"},
		"more_url":   {Type: "string", Default: ""},
		"show_more":  {Type: "boolean", Default: true},
		"head_sort":  {Type: "enum", Default: "", Values: HeadSortValues, Trait: "section_head_sort"},
		"sort_route": {Type: "enum", Default: SortRouteShow, Values: SortRouteValues, Trait: "section_sort_route"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / styleMode / peer_styles / slots
// / assets / props / context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"styleMode,omitempty"`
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
		Palette:    Palette,
		StyleMode:  StyleMode,
		PeerStyles: append([]string{}, PeerStyles...),
		Slots:      map[string][]any{"body": {}},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
