// Package sitemap is the Go rendering component for the v11 page-builder-kit
// site_map list block (PB62). site_map renders the site map: channel panels
// (影视/漫画/小说栏目 + 站点导航 + custom navbar links) as chip links, plus a
// 最近更新 media list. All channel/link/media data (mac_type / mac_vod /
// mac_theme_design navbar) and the shared theme_ads / lazy_img / vod_paytag
// partials are injected through Resolvers; nil seams degrade rather than
// fabricating data. See doc.go for scope and W07 gaps.
package sitemap

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "site_map"
	LabelKey    = "admin/themedesign/pb_block_site_map"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// DefaultRecentNum is the component.json props.recent_num default.
const DefaultRecentNum = 24

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"list", "home", "special", "map"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// TypeItem is one channel type entry (mac_type list element).
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// RecentItem is one recent media entry (mac_vod list element).
type RecentItem struct {
	VodID   int    `json:"vod_id"`
	VodName string `json:"vod_name"`
	VodPic  string `json:"vod_pic"` // already resolved (vod_pic_slide ?: vod_pic)
}

// NavLink is one custom navbar link (mac_theme_design().navbar.links).
type NavLink struct {
	Text     string    `json:"text"`
	URL      string    `json:"url"`
	Children []NavLink `json:"children,omitempty"`
}

// Props is the typed component.json "props" schema for site_map.
type Props struct {
	// RecentNum is the recent media count (default 24).
	RecentNum int `json:"recent_num"`
}

// DefaultProps returns the component.json defaults (recent_num 24).
func DefaultProps() Props {
	return Props{RecentNum: DefaultRecentNum}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.RecentNum == 0 {
		p.RecentNum = DefaultRecentNum
	}
	return p
}

// Validate performs a strict schema check (recent_num has no min/max → valid).
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"recent_num": {Type: "number", Default: DefaultRecentNum},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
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
