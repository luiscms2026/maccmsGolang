// Package vodlistnp2 is the Go rendering component for the v11 page-builder-kit
// vod_list_np2 list block (PB65). vod_list_np2 is the np2-theme "热门推荐" row:
// a section head (title + icon + 查看更多) and a card grid/hscroll/cols3 layout,
// with an optional 换一换 shuffle button. It is palette-visible. The video data
// (mac_vod), the category pick (mac_top_types / pb_list_type_id), and the card
// helpers (mac_url_vod_click / mac_url_img / mac_friend_date / vod_paytag) are
// injected through Resolvers; the title/icon/more logic and the component-local
// icon SVG + card markup are component-owned. See doc.go for scope and W07 gaps.
package vodlistnp2

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "vod_list_np2"
	LabelKey    = "admin/themedesign/pb_block_vod_list_np2"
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

// Order values.
const (
	OrderDesc = "desc"
	OrderAsc  = "asc"
)

// OrderValues are the allowed order enum values.
var OrderValues = []string{OrderDesc, OrderAsc}

// Layout values.
const (
	LayoutGrid2   = "grid2"
	LayoutHScroll = "hscroll"
	LayoutCols3   = "cols3"
)

// LayoutValues are the allowed layout enum values.
var LayoutValues = []string{LayoutGrid2, LayoutHScroll, LayoutCols3}

// Title mode values.
const (
	TitleModeCustom   = "custom"
	TitleModeTypeName = "type_name"
)

// TitleModeValues are the allowed title_mode enum values.
var TitleModeValues = []string{TitleModeCustom, TitleModeTypeName}

// Type pick values.
const (
	TypePickAll      = "all"
	TypePickCategory = "category"
	TypePickTopTypes = "top_types"
)

// TypePickValues are the allowed type_pick enum values.
var TypePickValues = []string{TypePickAll, TypePickCategory, TypePickTopTypes}

// Icon values.
var IconValues = []string{"", "none", "auto", "spark", "film", "heart", "clapper", "fire", "tv", "star"}

// Defaults and bounds (component.json).
const (
	DefaultTitle  = "热门推荐"
	DefaultIcon   = "fire"
	DefaultNum    = 12
	NumMin        = 1
	NumMax        = 24
	DefaultTopIdx = 1
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list"}

// Requires are the component.json context.requires.
var Requires = []string{"maccms"}

// TypeItem is one top-type entry (mac_top_types).
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// Item is one video row (the subset the card reads).
type Item struct {
	VodID   int    `json:"vod_id"`
	VodName string `json:"vod_name"`
	VodPic  string `json:"vod_pic"`
	VodTime int    `json:"vod_time"`
	VodHits int    `json:"vod_hits"`
}

// Props is the typed component.json "props" schema for vod_list_np2.
type Props struct {
	Title         string `json:"title"`
	TitleMode     string `json:"title_mode"`
	Icon          string `json:"icon"`
	Layout        string `json:"layout"`
	Num           int    `json:"num"`
	By            string `json:"by"`
	Order         string `json:"order"`
	TypePick      string `json:"type_pick"`
	Type          any    `json:"type,omitempty"`
	TopTypesIndex int    `json:"top_types_index"`
	ShowShuffle   bool   `json:"show_shuffle"`
	ShowMore      bool   `json:"show_more"`
}

// DefaultProps returns the component.json defaults.
func DefaultProps() Props {
	return Props{
		Title:         DefaultTitle,
		TitleMode:     TitleModeCustom,
		Icon:          DefaultIcon,
		Layout:        LayoutGrid2,
		Num:           DefaultNum,
		By:            ByHits,
		Order:         OrderDesc,
		TypePick:      TypePickAll,
		Type:          0,
		TopTypesIndex: DefaultTopIdx,
		ShowShuffle:   true,
		ShowMore:      true,
	}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Title == "" {
		p.Title = DefaultTitle
	}
	if p.TitleMode == "" {
		p.TitleMode = TitleModeCustom
	}
	if p.Icon == "" {
		p.Icon = DefaultIcon
	}
	if p.Layout == "" {
		p.Layout = LayoutGrid2
	}
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.By == "" {
		p.By = ByHits
	}
	if p.Order == "" {
		p.Order = OrderDesc
	}
	if p.TypePick == "" {
		p.TypePick = TypePickAll
	}
	if p.TopTypesIndex == 0 {
		p.TopTypesIndex = DefaultTopIdx
	}
	return p
}

// Validate performs a strict schema check (enums + num 1..24 + top_types_index
// 1..24).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("vod_list_np2: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("vod_list_np2: by %q not in %v", p.By, ByValues)
	}
	if p.Order != "" && !containsString(OrderValues, p.Order) {
		return fmt.Errorf("vod_list_np2: order %q not in %v", p.Order, OrderValues)
	}
	if p.Layout != "" && !containsString(LayoutValues, p.Layout) {
		return fmt.Errorf("vod_list_np2: layout %q not in %v", p.Layout, LayoutValues)
	}
	if p.TitleMode != "" && !containsString(TitleModeValues, p.TitleMode) {
		return fmt.Errorf("vod_list_np2: title_mode %q not in %v", p.TitleMode, TitleModeValues)
	}
	if p.TypePick != "" && !containsString(TypePickValues, p.TypePick) {
		return fmt.Errorf("vod_list_np2: type_pick %q not in %v", p.TypePick, TypePickValues)
	}
	if p.Icon != "" && !containsString(IconValues, p.Icon) {
		return fmt.Errorf("vod_list_np2: icon %q not in %v", p.Icon, IconValues)
	}
	if p.TopTypesIndex < 1 || p.TopTypesIndex > 24 {
		return fmt.Errorf("vod_list_np2: top_types_index %d out of range [1,24]", p.TopTypesIndex)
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
	Mid     int    `json:"mid,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":           {Type: "string", Default: DefaultTitle, Trait: "title"},
		"title_mode":      {Type: "enum", Default: TitleModeCustom, Values: toAny(TitleModeValues), Trait: "title_mode"},
		"icon":            {Type: "enum", Default: DefaultIcon, Values: toAny(IconValues), Trait: "icon"},
		"layout":          {Type: "enum", Default: LayoutGrid2, Values: toAny(LayoutValues), Trait: "layout"},
		"num":             {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"by":              {Type: "enum", Default: ByHits, Values: toAny(ByValues), Trait: "sort"},
		"order":           {Type: "enum", Default: OrderDesc, Values: toAny(OrderValues), Trait: "order"},
		"type_pick":       {Type: "enum", Default: TypePickAll, Values: toAny(TypePickValues), Trait: "type_pick"},
		"type":            {Type: "category", Mid: 1, Default: 0, Trait: "category"},
		"top_types_index": {Type: "number", Default: DefaultTopIdx, Min: intPtr(1), Max: intPtr(24), Trait: "top_types_index"},
		"show_shuffle":    {Type: "boolean", Default: true, Trait: "show_shuffle"},
		"show_more":       {Type: "boolean", Default: true, Trait: "show_more"},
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
	StyleMode  string                `json:"style_mode,omitempty"`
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
		Palette:    true,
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

// resolveTypeID mirrors the template's type_pick / pb_list_type_id resolution.
func resolveTypeID(p Props, cur int, topTypes []TypeItem) (typeID int, typeRow *TypeItem) {
	switch p.TypePick {
	case TypePickTopTypes:
		idx := p.TopTypesIndex
		if idx < 1 {
			idx = 1
		}
		if idx <= len(topTypes) {
			row := topTypes[idx-1]
			return row.TypeID, &row
		}
		return 0, nil
	case TypePickCategory:
		return intOf(p.Type, cur), nil
	default:
		return 0, nil
	}
}

func intOf(raw any, cur int) int {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "current" {
			return cur
		}
		var n int
		fmt.Sscanf(s, "%d", &n)
		if n == 0 && cur > 0 {
			return cur
		}
		return n
	case int:
		if v == 0 && cur > 0 {
			return cur
		}
		return v
	case int64:
		if v == 0 && cur > 0 {
			return cur
		}
		return int(v)
	case float64:
		if v == 0 && cur > 0 {
			return cur
		}
		return int(v)
	default:
		return 0
	}
}

// resolveIcon mirrors the icon chain (p.icon / auto-guess from title).
func resolveIcon(p Props, title string) string {
	icon := p.Icon
	if icon == "auto" {
		icon = DefaultIcon
		if strings.Contains(title, "电影") || strings.Contains(title, "短片") {
			icon = "film"
		} else if strings.Contains(title, "剧") {
			icon = "clapper"
		} else if strings.Contains(title, "综艺") {
			icon = "tv"
		} else if strings.Contains(title, "动漫") {
			icon = "star"
		} else if strings.Contains(title, "伦理") {
			icon = "heart"
		}
	}
	return icon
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
