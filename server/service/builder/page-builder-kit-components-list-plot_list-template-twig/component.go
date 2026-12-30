// Package plotlist is the Go rendering component for the v11 page-builder-kit
// plot_list list block (PB60). plot_list renders a grid of plot cards (thumb +
// episode badge + title) with optional paging, or an empty state. The plot data
// (mac_vod), the card URL (mac_url_plot_detail), the lazy-img / episode-remarks
// shared partials and the empty-state / paging partials are injected through
// Items and Resolvers; nil seams degrade rather than fabricating data. See
// doc.go for scope and W07 gaps.
package plotlist

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "plot_list"
	LabelKey    = "admin/themedesign/pb_block_plot_list"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Defaults (component.json).
const (
	DefaultNum     = 30
	DefaultPageURL = "plot/index"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"list", "home"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one plot entry (mac_vod list element; the subset the card reads).
type Item struct {
	VodID      int    `json:"vod_id"`
	VodName    string `json:"vod_name"`
	VodPic     string `json:"vod_pic"`
	VodRemarks string `json:"vod_remarks"`
}

// Props is the typed component.json "props" schema for plot_list. Paging is a
// pointer so an explicit false is distinguished from "unset" (the template uses
// `p.paging is defined ? p.paging : true`).
type Props struct {
	// Num is the page size (default 30).
	Num int `json:"num"`
	// Paging toggles paging; nil means unset (default true).
	Paging *bool `json:"paging,omitempty"`
	// PageURL is the paging target route (default plot/index).
	PageURL string `json:"pageurl"`
}

// BoolPtr returns a pointer to v, for building explicit-false props.
func BoolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults (num 30, paging true,
// pageurl plot/index).
func DefaultProps() Props {
	return Props{Num: DefaultNum, Paging: BoolPtr(true), PageURL: DefaultPageURL}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.PageURL == "" {
		p.PageURL = DefaultPageURL
	}
	return p
}

// Validate performs a strict schema check (num has no min/max, paging boolean,
// pageurl free string → any Props valid).
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":     {Type: "number", Default: DefaultNum},
		"paging":  {Type: "boolean", Default: true},
		"pageurl": {Type: "string", Default: DefaultPageURL},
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

// usePaging mirrors `p.paging is defined ? p.paging : true`.
func usePaging(p Props) bool {
	if p.Paging != nil {
		return *p.Paging
	}
	return true
}
