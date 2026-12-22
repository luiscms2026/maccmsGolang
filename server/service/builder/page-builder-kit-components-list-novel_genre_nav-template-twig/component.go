// Package novelgenrenav is the Go rendering component for the v11
// page-builder-kit novel_genre_nav list block (PB54). novel_genre_nav renders
// the novel channel capsule tab strip: by default a 全部 / 小说 pair, or — when
// tabs_from_types is on and there are ≥2 top-level types — one tab per type. The
// top-type data (mac_top_types), tab URLs (mac_url_type / mac_url), the 全部
// href and the module label (mac_module_label) are injected through Resolvers;
// nil seams degrade to the default pair. See doc.go for scope and W07 gaps.
package novelgenrenav

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_genre_nav"
	LabelKey    = "admin/themedesign/pb_block_novel_genre_nav"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Defaults and bounds (component.json).
const (
	DefaultNum     = 16
	NumMin         = 4
	NumMax         = 24
	DefaultMoreURL = "art/type"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// TypeItem is one top-level novel type entry.
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// Props is the typed component.json "props" schema for novel_genre_nav. Active
// is the runtime-injected props.active (default novel).
type Props struct {
	// Num is the tabs_max count (number, default 16, min 4, max 24).
	Num int `json:"num"`
	// MoreURL is the 全部 fallback route (default art/type).
	MoreURL string `json:"more_url"`
	// TabsFromTypes renders tabs from top-level types (default false).
	TabsFromTypes bool `json:"tabs_from_types"`
	// Active is the default-tab active state ("all" | "novel", default novel).
	Active string `json:"active,omitempty"`
}

// DefaultProps returns the component.json defaults (num 16, more_url art/type).
func DefaultProps() Props {
	return Props{Num: DefaultNum, MoreURL: DefaultMoreURL, Active: "novel"}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.MoreURL == "" {
		p.MoreURL = DefaultMoreURL
	}
	if p.Active == "" {
		p.Active = "novel"
	}
	return p
}

// Validate performs a strict schema check (num 4..24).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("novel_genre_nav: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":             {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"more_url":        {Type: "string", Default: DefaultMoreURL},
		"tabs_from_types": {Type: "boolean", Default: false},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID            string                `json:"id"`
	LabelKey      string                `json:"label_key"`
	Category      string                `json:"category"`
	Kind          string                `json:"kind"`
	Palette       bool                  `json:"palette"`
	PaletteInject bool                  `json:"palette_inject"`
	PeerStyles    []string              `json:"peer_styles"`
	Assets        map[string]string     `json:"assets"`
	Props         map[string]PropSchema `json:"props"`
	Context       ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:            ComponentID,
		LabelKey:      LabelKey,
		Category:      Category,
		Kind:          Kind,
		Palette:       false,
		PaletteInject: true,
		PeerStyles:    []string{},
		Assets:        map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:         Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

func intPtr(v int) *int { return &v }
