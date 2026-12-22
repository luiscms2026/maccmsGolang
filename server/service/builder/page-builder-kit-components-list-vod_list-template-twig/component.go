// Package vodlist is the Go rendering component for the v11 page-builder-kit
// vod_list list block (PB64). vod_list renders the video list in four layouts
// (grid / slider / list / filmstrip) with a cover-ratio override, optional
// paging, an empty state, and (on search pages) delegation to the art / manga /
// actor / website search lists. The video data (mac_vod), the cover macros, and
// the shared card / scroll-row / paging / empty partials are injected through
// Items and Resolvers; nil seams degrade rather than fabricating data. See
// doc.go for scope and W07 gaps.
package vodlist

import (
	"fmt"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "vod_list"
	LabelKey    = "admin/themedesign/pb_block_vod_list"
	Category    = "list"
	Kind        = "content"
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

// Render values.
const (
	RenderGrid      = "grid"
	RenderSlider    = "slider"
	RenderList      = "list"
	RenderFilmstrip = "filmstrip"
)

// RenderValues are the allowed render enum values.
var RenderValues = []string{RenderGrid, RenderSlider, RenderList, RenderFilmstrip}

// Card values.
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values.
var CardValues = []string{CardPosterH, CardPosterV}

// Time filter values.
const (
	TimeEmpty = ""
	TimeToday = "today"
)

// TimeValues are the allowed time enum values.
var TimeValues = []string{TimeEmpty, TimeToday}

// Defaults and bounds (component.json).
const (
	DefaultNum     = 12
	NumMin         = 1
	NumMax         = 60
	DefaultPageURL = "vod/show"
	DefaultCard    = CardPosterH
	DefaultRatio   = "default"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one already-fetched video row, passed opaquely to the card/list
// partials.
type Item = any

// TypeCover is one mac_type_cover result (orient + ratio).
type TypeCover struct {
	Orient string `json:"orient"` // "h" | "v"
	Ratio  string `json:"ratio"`
}

// Props is the typed component.json "props" schema for vod_list. ScrollArrows
// is a pointer (is-defined semantics: absent → true).
type Props struct {
	Num          int    `json:"num"`
	Type         any    `json:"type,omitempty"`
	By           string `json:"by"`
	Order        string `json:"order"`
	Render       string `json:"render"`
	ScrollRows   int    `json:"scroll_rows"`
	ScrollArrows *bool  `json:"scroll_arrows,omitempty"`
	Paging       bool   `json:"paging"`
	Relation     bool   `json:"relation"`
	PageURL      string `json:"pageurl"`
	Time         string `json:"time"`
	Card         string `json:"card"`
	Ratio        string `json:"ratio"`
	UniformCover bool   `json:"uniform_cover"`
}

// BoolPtr returns a pointer to v.
func BoolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults (num 12, type 0, by time,
// order desc, render grid, card poster-h, ratio default, pageurl vod/show).
func DefaultProps() Props {
	return Props{
		Num:          DefaultNum,
		Type:         0,
		By:           ByTime,
		Order:        OrderDesc,
		Render:       RenderGrid,
		ScrollArrows: BoolPtr(true),
		PageURL:      DefaultPageURL,
		Card:         DefaultCard,
		Ratio:        DefaultRatio,
	}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.By == "" {
		p.By = ByTime
	}
	if p.Order == "" {
		p.Order = OrderDesc
	}
	if p.Render == "" {
		p.Render = RenderGrid
	}
	if p.PageURL == "" {
		p.PageURL = DefaultPageURL
	}
	if p.Card == "" {
		p.Card = DefaultCard
	}
	if p.Ratio == "" {
		p.Ratio = DefaultRatio
	}
	return p
}

// Validate performs a strict schema check (num 1..60, by/order/render/card/time
// enums, scroll_rows 0..2).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("vod_list: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("vod_list: by %q not in %v", p.By, ByValues)
	}
	if p.Order != "" && !containsString(OrderValues, p.Order) {
		return fmt.Errorf("vod_list: order %q not in %v", p.Order, OrderValues)
	}
	if p.Render != "" && !containsString(RenderValues, p.Render) {
		return fmt.Errorf("vod_list: render %q not in %v", p.Render, RenderValues)
	}
	if p.Card != "" && !containsString(CardValues, p.Card) {
		return fmt.Errorf("vod_list: card %q not in %v", p.Card, CardValues)
	}
	if p.Time != "" && !containsString(TimeValues, p.Time) {
		return fmt.Errorf("vod_list: time %q not in %v", p.Time, TimeValues)
	}
	if p.ScrollRows < 0 || p.ScrollRows > 2 {
		return fmt.Errorf("vod_list: scroll_rows %d out of range [0,2]", p.ScrollRows)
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
		"num":           {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"type":          {Type: "category", Mid: 1, Default: 0, Trait: "category"},
		"by":            {Type: "enum", Default: ByTime, Values: toAny(ByValues), Trait: "sort"},
		"order":         {Type: "enum", Default: OrderDesc, Values: toAny(OrderValues)},
		"render":        {Type: "enum", Default: RenderGrid, Values: toAny(RenderValues), Trait: "layout"},
		"scroll_rows":   {Type: "number", Default: 0, Min: intPtr(0), Max: intPtr(2), Trait: "layout"},
		"scroll_arrows": {Type: "boolean", Default: true, Trait: "layout"},
		"paging":        {Type: "boolean", Default: false, Trait: "paging"},
		"relation":      {Type: "boolean", Default: false, Trait: "relation"},
		"pageurl":       {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
		"time":          {Type: "enum", Default: TimeEmpty, Values: toAny(TimeValues), Trait: "time_filter"},
		"card":          {Type: "enum", Default: DefaultCard, Values: toAny(CardValues), Trait: "card"},
		"ratio":         {Type: "string", Default: DefaultRatio, Trait: "cover_ratio"},
		"uniform_cover": {Type: "boolean", Default: false, Trait: "cover_ratio"},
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
		Palette:    false,
		StyleMode:  "component",
		PeerStyles: []string{"shared/js/nv-cat-cover.js"},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// resolveTypeID mirrors pb_list_type_id(raw, cur).
func resolveTypeID(raw any, cur int) int {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "current" {
			return cur
		}
		n, _ := strconv.Atoi(s)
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

// gridPagingNum reproduces pb_grid_paging_num (round up to a multiple of 60).
func gridPagingNum(num int) int {
	if num < 60 {
		return 60
	}
	return ((num + 59) / 60) * 60
}

// gridSectionNum reproduces pb_grid_section_num (round up to a multiple of 30).
func gridSectionNum(num int) int {
	if num < 30 {
		return 30
	}
	return ((num + 29) / 30) * 30
}

// useScrollArrows mirrors `scroll_arrows is defined ? : true`.
func useScrollArrows(p Props) bool {
	if p.ScrollArrows != nil {
		return *p.ScrollArrows
	}
	return true
}

// coverResult is the resolved cover override for the grid/slider wrapper.
type coverResult struct {
	PerItem bool
	Card    string
	Ratio   string
}

// effectiveCover mirrors the template's cover override chain (type-cover /
// uniform / filter-h169 / per-item).
func effectiveCover(p Props, typeID int, usePaging bool, tc *TypeCover) coverResult {
	allTypes := !p.Relation && typeID == 0 && !p.UniformCover
	filterList := usePaging && !p.Relation && (p.PageURL == "vod/show" || p.PageURL == "vod/type" || (p.PageURL == "vod/index" && typeID == 0))
	filterH169 := (filterList || allTypes) && !p.UniformCover && tc == nil

	switch {
	case tc != nil:
		card := CardPosterV
		if tc.Orient == "h" {
			card = CardPosterH
		}
		return coverResult{Card: card, Ratio: tc.Ratio}
	case p.UniformCover:
		return coverResult{Card: p.Card, Ratio: p.Ratio}
	case filterH169:
		return coverResult{Card: CardPosterH, Ratio: "16-9"}
	default:
		return coverResult{PerItem: true}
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
