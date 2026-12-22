// Package paging is the Go rendering component for the v11 page-builder-kit
// paging fragment (PB59). paging renders the shared pagination nav (edge/first
// /last, prev/next arrows, numbered pages, jump field). It reads the mac_paging
// result (Pg) and the per-page URL (mac_url_page); the chevron icons are
// inlined (the component ships its own chevron-right icon). See doc.go for
// scope and W07 gaps.
package paging

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "paging"
	LabelKey    = "admin/themedesign/pb_block_paging"
	Category    = "list"
	Kind        = "fragment"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// DefaultClass is the component.json props.class default.
const DefaultClass = "pg"

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Pg is the mac_paging result the template reads.
type Pg struct {
	RecordTotal int    `json:"record_total"`
	PageTotal   int    `json:"page_total"`
	PageCurrent int    `json:"page_current"`
	PagePrev    int    `json:"page_prev"`
	PageNext    int    `json:"page_next"`
	PageNumMin  int    `json:"page_num_min"`
	PageNumMax  int    `json:"page_num_max"`
	PageNum     []int  `json:"page_num"`
	PageURL     string `json:"page_url"`
	PageSP      string `json:"page_sp"`
}

// Props is the typed component.json "props" schema for paging.
type Props struct {
	// Class is the wrapper class (default pg).
	Class string `json:"class"`
}

// DefaultProps returns the component.json defaults (class pg).
func DefaultProps() Props {
	return Props{Class: DefaultClass}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Class == "" {
		p.Class = DefaultClass
	}
	return p
}

// Validate performs a strict schema check (class is a free string → valid).
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"class": {Type: "string", Default: DefaultClass},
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
	StyleMode  string                `json:"style_mode"`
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
		StyleMode:  "component",
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
