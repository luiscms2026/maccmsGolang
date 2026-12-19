package themeads

// Component identity, mirroring v11
// page-builder-kit/components/chrome/theme_ads/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "theme_ads"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_theme_ads"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// StyleMode is the component.json styleMode ("component").
	StyleMode = "component"
	// CSSAsset is the stylesheet asset file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the script asset file name (component.json assets.js).
	JSAsset = "script.js"
	// Path is the v11 source path of this template.
	Path = "page-builder-kit/components/chrome/theme_ads/template.twig"
)

// PageTypes are the component.json context.pageTypes for theme_ads.
var PageTypes = []string{"home", "list", "detail", "play", "member", "rank", "gbook"}

// Requires are the component.json context.requires. theme_ads reads the
// maccms/ads globals, which are always present via the theme bridge.
var Requires = []string{"maccms"}

// SlotNames is the ordered slot whitelist the template dispatches on (the
// value domain of props.slot). An empty or unknown slot renders nothing. It
// mirrors the template.twig elseif chain; the designer sanitizer (pagebuilder
// kitdata) declares slot as a free string, so this list is the render-side
// contract (and the positive/negative test fixture), not a sanitizer bound.
var SlotNames = []string{
	"all", "vod_w", "art_w", "vod_r", "art_r", "double",
	"play", "banner1", "icon1", "search_v", "bottom", "sitejs",
}

// KnownSlot reports whether s is one of the twelve dispatch slots.
func KnownSlot(s string) bool {
	for _, v := range SlotNames {
		if v == s {
			return true
		}
	}
	return false
}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json); the runtime default chain is applied by
// Render/buildView, not by the schema (same split as the pagebuilder sanitizer,
// where defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The runtime-injected variant prop is intentionally absent:
// it is not a designer-facing prop in component.json (it is bound by the page
// shell for the icon1 inline/grid layout), so it lives on Props but not in
// this schema. The type/trait fields match
// server/service/builder/pagebuilder kitdata.go componentSchemas["theme_ads"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"slot":    {Type: "string", Default: "", Trait: "theme_ads_slot"},
		"marquee": {Type: "boolean", Default: false, Trait: "theme_ads_marquee"},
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

// Component returns the full component.json-equivalent metadata. palette is
// false: theme_ads is a chrome block rendered by the page chrome, not a block
// the designer drags into a page region.
func Component() Meta {
	return Meta{
		ID:       ComponentID,
		LabelKey: LabelKey,
		Category: Category,
		Kind:     Kind,
		Palette:  false,
		Assets:   map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:    Schema(),
		Context: MetaContext{
			PageTypes: append([]string(nil), PageTypes...),
			Requires:  append([]string(nil), Requires...),
		},
	}
}
