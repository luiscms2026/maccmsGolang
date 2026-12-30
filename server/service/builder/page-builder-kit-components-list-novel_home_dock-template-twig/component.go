// Package novelhomedock is the Go rendering component for the v11
// page-builder-kit novel_home_dock list block (PB55). novel_home_dock renders
// the novel home quick-entry dock: a 排行榜 card (anchor to #nv-rank) and a
// 分类 card (href resolved from mac_top_types → mac_url_type / mac_url). It has
// no designer props. The 分类 href is injected through Resolvers; nil degrades
// to an empty href. See doc.go for scope and W07 gaps.
package novelhomedock

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_home_dock"
	LabelKey    = "admin/themedesign/pb_block_novel_home_dock"
	Category    = "list"
	Kind        = "content"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Props is empty: novel_home_dock has no designer props.
type Props struct{}

// DefaultProps returns the (empty) component.json defaults.
func DefaultProps() Props { return Props{} }

// Validate performs a strict schema check (no props → always valid).
func (Props) Validate() error { return nil }

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID         string              `json:"id"`
	LabelKey   string              `json:"label_key"`
	Category   string              `json:"category"`
	Kind       string              `json:"kind"`
	StyleMode  string              `json:"style_mode"`
	PeerStyles []string            `json:"peer_styles"`
	Assets     map[string]string   `json:"assets"`
	Props      map[string]struct{} `json:"props"`
	Context    struct {
		PageTypes []string `json:"pageTypes"`
		Requires  []string `json:"requires"`
	} `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		StyleMode:  "component",
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      map[string]struct{}{},
		Context: struct {
			PageTypes []string `json:"pageTypes"`
			Requires  []string `json:"requires"`
		}{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
