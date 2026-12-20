package filmstiplayout

// Component identity, mirroring v11
// page-builder-kit/components/layout/filmstrip_layout/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "filmstrip_layout"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_filmstrip_layout"
	// Category is the component category ("layout").
	Category = "layout"
	// Kind is the component kind ("filmstrip").
	Kind = "filmstrip"
	// StyleMode is the component.json styleMode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
)

// PageTypes are the component.json context.pageTypes for filmstrip_layout
// (home and list pages).
var PageTypes = []string{"home", "list"}

// Requires are the component.json context.requires; filmstrip_layout reads no
// runtime context itself (only the resolved first top-level vod category), so
// the list is empty.
var Requires = []string{}

// Slot names (component.json slots keys).
const (
	// SlotBanner is the left carousel slot (accepts vod_carousel, max 1).
	SlotBanner = "banner"
	// SlotFeed is the right list slot (accepts vod_list, max 1).
	SlotFeed = "feed"
)

// Child component ids (component.json slots accept plus the template's
// content_feed include branch).
const (
	// ChildCarousel is the vod_carousel child component.
	ChildCarousel = "vod_carousel"
	// ChildList is the vod_list child component (feed slot default).
	ChildList = "vod_list"
	// ChildFeed is the content_feed child component (feed slot alternative).
	ChildFeed = "content_feed"
)

// PropSchema is one component.json props entry. Only the fields the component
// definition reads are kept: type, mid (category mid), trait, allow_all, and
// the default (carried as data, applied by DefaultProps/Render, same split as
// the other component packages).
type PropSchema struct {
	Type     string `json:"type"`
	Default  any    `json:"default,omitempty"`
	Mid      int    `json:"mid,omitempty"`
	Trait    string `json:"trait,omitempty"`
	AllowAll bool   `json:"allow_all,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The single prop "type" is a mid-1 category selector with
// default 0 and allow_all false.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"type": {Type: "category", Default: 0, Mid: 1, Trait: "category", AllowAll: false},
	}
}

// SlotSchema is one component.json slots entry: a named slot with the accepted
// child component ids and the maximum child count.
type SlotSchema struct {
	Accept []string `json:"accept,omitempty"`
	Max    int      `json:"max,omitempty"`
}

// Slots returns the component.json slots schema: banner accepts only
// vod_carousel (max 1), feed accepts only vod_list (max 1). The content_feed
// alternative handled by the template is intentionally absent from the accept
// list (it matches the v11 component.json, which lists only vod_list even
// though template.twig also includes content_feed).
func Slots() map[string]SlotSchema {
	return map[string]SlotSchema{
		SlotBanner: {Accept: []string{ChildCarousel}, Max: 1},
		SlotFeed:   {Accept: []string{ChildList}, Max: 1},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (style_mode / peer_styles / slots /
// assets / props / context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"style_mode"`
	PeerStyles []string              `json:"peer_styles"`
	Slots      map[string]SlotSchema `json:"slots"`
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
		StyleMode:  StyleMode,
		PeerStyles: []string{},
		Slots:      Slots(),
		Assets:     map[string]string{"css": CSSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
