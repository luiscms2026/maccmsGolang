// Package novelhomezone is the Go rendering component for the v11
// page-builder-kit novel_home_zone list block (PB58). novel_home_zone renders
// the home novel category zone: a single section head (title + icon + 更多) and
// a body of per-category groups — cover groups (two-row book cover grid, with
// type-cover override) or text groups (multi-column numbered list). The
// per-category grouping (mac_top_types + mac_art + mac_layout_mode) is a
// data-fetch concern; the render side receives already-grouped rows and the
// shared sec_head / art_book_card / novel_home_zone_text_cols partials via
// Resolvers. See doc.go for scope and W07 gaps.
package novelhomezone

import (
	"fmt"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_home_zone"
	LabelKey    = "admin/themedesign/pb_block_novel_home_zone"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// By values.
const (
	ByTime      = "time"
	ByHits      = "hits"
	ByHitsDay   = "hits_day"
	ByHitsWeek  = "hits_week"
	ByHitsMonth = "hits_month"
	ByScore     = "score"
)

// ByValues are the allowed by enum values.
var ByValues = []string{ByTime, ByHits, ByHitsDay, ByHitsWeek, ByHitsMonth, ByScore}

// Defaults and bounds (component.json).
const (
	DefaultTypeNum  = 4
	TypeNumMin      = 1
	TypeNumMax      = 8
	DefaultRowNum   = 10
	RowNumMin       = 4
	RowNumMax       = 20
	DefaultTitle    = "最新小说"
	DefaultTitleKey = "art_index_latest_novel"
	DefaultMoreURL  = "art/index"
	DefaultColNum   = 4
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Group modes.
const (
	ModeCover = "cover"
	ModeText  = "text"
)

// Item is one already-fetched novel row, passed opaquely to the card/text
// partials.
type Item = any

// Group is one resolved category group.
type Group struct {
	TypeID int    `json:"type_id"`
	Mode   string `json:"mode"` // "cover" | "text"
	Items  []Item `json:"-"`
}

// TypeCover is one mac_type_cover result (orient + ratio).
type TypeCover struct {
	Orient string `json:"orient"` // "h" | "v"
	Ratio  string `json:"ratio"`
}

// Props is the typed component.json "props" schema plus runtime overrides.
type Props struct {
	TypeNum int    `json:"type_num"`
	RowNum  int    `json:"row_num"`
	By      string `json:"by"`
	// Runtime-injected overrides.
	Title    string `json:"title,omitempty"`
	TitleKey string `json:"title_key,omitempty"`
	MoreURL  string `json:"more_url,omitempty"`
	ColNum   int    `json:"col_num,omitempty"`
}

// DefaultProps returns the component.json defaults (type_num 4, row_num 10,
// by time).
func DefaultProps() Props {
	return Props{
		TypeNum:  DefaultTypeNum,
		RowNum:   DefaultRowNum,
		By:       ByTime,
		Title:    DefaultTitle,
		TitleKey: DefaultTitleKey,
		MoreURL:  DefaultMoreURL,
		ColNum:   DefaultColNum,
	}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.TypeNum == 0 {
		p.TypeNum = DefaultTypeNum
	}
	if p.RowNum == 0 {
		p.RowNum = DefaultRowNum
	}
	if p.By == "" {
		p.By = ByTime
	}
	if p.Title == "" {
		p.Title = DefaultTitle
	}
	if p.TitleKey == "" {
		p.TitleKey = DefaultTitleKey
	}
	if p.MoreURL == "" {
		p.MoreURL = DefaultMoreURL
	}
	if p.ColNum == 0 {
		p.ColNum = DefaultColNum
	}
	return p
}

// Validate performs a strict schema check (type_num 1..8, row_num 4..20, by
// enum).
func (p Props) Validate() error {
	if p.TypeNum < TypeNumMin || p.TypeNum > TypeNumMax {
		return fmt.Errorf("novel_home_zone: type_num %d out of range [%d,%d]", p.TypeNum, TypeNumMin, TypeNumMax)
	}
	if p.RowNum < RowNumMin || p.RowNum > RowNumMax {
		return fmt.Errorf("novel_home_zone: row_num %d out of range [%d,%d]", p.RowNum, RowNumMin, RowNumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("novel_home_zone: by %q not in %v", p.By, ByValues)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
	Values  []any  `json:"values,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"type_num": {Type: "number", Default: DefaultTypeNum, Min: intPtr(TypeNumMin), Max: intPtr(TypeNumMax), Trait: "type_count"},
		"row_num":  {Type: "number", Default: DefaultRowNum, Min: intPtr(RowNumMin), Max: intPtr(RowNumMax), Trait: "count"},
		"by":       {Type: "enum", Default: ByTime, Values: toAny(ByValues), Trait: "sort"},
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

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

func intPtr(v int) *int { return &v }
