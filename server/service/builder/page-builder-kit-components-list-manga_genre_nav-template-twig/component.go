// Package mangagenrenav is the Go rendering component for the v11
// page-builder-kit manga_genre_nav list block (PB50). manga_genre_nav renders
// the manga genre capsule strip: a nav of genre pills (one per manga type) plus
// a trailing "全部 ›" more pill. The genre list (mac_type, child → parent
// fallback) and the "全部" href (mac_top_types → mac_url_type / mac_url) are
// runtime concerns injected through Items and Resolvers; nil seams degrade to
// no output rather than fabricating data. See doc.go for scope and W07 gaps.
package mangagenrenav

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "manga_genre_nav"
	LabelKey    = "admin/themedesign/pb_block_manga_genre_nav"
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
	DefaultMoreURL = "manga/show"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// TypeItem is one manga genre entry (mac_type list element).
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// Props is the typed component.json "props" schema for manga_genre_nav.
type Props struct {
	// Num is the genre count (number, default 16, min 4, max 24).
	Num int `json:"num"`
	// MoreURL is the "全部" fallback route (default manga/show).
	MoreURL string `json:"more_url"`
}

// DefaultProps returns the component.json defaults (num 16, more_url
// manga/show).
func DefaultProps() Props {
	return Props{Num: DefaultNum, MoreURL: DefaultMoreURL}
}

// Normalize applies the render-time default chain (`props.x|default(...)`).
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.MoreURL == "" {
		p.MoreURL = DefaultMoreURL
	}
	return p
}

// Validate performs a strict schema check. num is 4..24; an out-of-range value
// is dropped by the sanitizer (a data-loss signal), so it is reported as an
// error.
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("manga_genre_nav: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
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
		"num":      {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"more_url": {Type: "string", Default: DefaultMoreURL},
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
