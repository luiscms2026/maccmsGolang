// Package mangalist is the Go rendering component for the v11 page-builder-kit
// manga_list list block (PB52). manga_list renders a manga cover grid (or a
// slider row), optionally with a search-count header, plus the shared
// list_footer (empty state or paging). The manga data (mac_manga), the card
// (manga_card), the cover macros (pb_cover_classes / pb_cover_style), the
// type-cover override (mac_type_cover) and the footer (list_footer) are injected
// through Items and Resolvers; nil seams degrade rather than fabricating data.
// See doc.go for scope and W07 gaps.
package mangalist

import (
	"fmt"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "manga_list"
	LabelKey    = "admin/themedesign/pb_block_manga_list"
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
	RenderGrid   = "grid"
	RenderSlider = "slider"
)

// RenderValues are the allowed render enum values.
var RenderValues = []string{RenderGrid, RenderSlider}

// Card values.
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values.
var CardValues = []string{CardPosterH, CardPosterV}

// Defaults and bounds (component.json + scaffold_defaults). NOTE: the v11
// template.twig uses `props.num|default(12)` and `props.render|default('slider')`
// (and fixtures/default.json reflects that), which diverges from component.json
// (num 10, render grid) and this tree's scaffold_defaults (num 10, render grid).
// We follow component.json + scaffold_defaults (the sanitizer/seed contract);
// the template divergence is flagged for W07.
const (
	DefaultNum       = 10
	NumMin           = 1
	NumMax           = 50
	DefaultPageURL   = "manga/show"
	DefaultCard      = CardPosterV
	DefaultRatio     = "3-4"
	DefaultEmptyLang = "string_no_have"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one already-fetched manga row (mac_manga list element) passed
// opaquely to the card partial. The component never reads row fields, so the
// concrete row type is owned by the card component and passed through as-is.
type Item = any

// TypeCover is one mac_type_cover result (the subset the template reads:
// orient + ratio for the cover override).
type TypeCover struct {
	Orient string `json:"orient"` // "h" (w > h) or "v" (w <= h)
	Ratio  string `json:"ratio"`
}

// Props is the typed component.json "props" schema for manga_list. UniformCover
// is the runtime-injected props.uniform_cover override.
type Props struct {
	Num            int    `json:"num"`
	Type           any    `json:"type,omitempty"`
	By             string `json:"by"`
	Order          string `json:"order"`
	Render         string `json:"render"`
	Paging         bool   `json:"paging"`
	PageURL        string `json:"pageurl"`
	Card           string `json:"card"`
	Ratio          string `json:"ratio"`
	EmptyTitle     string `json:"empty_title"`
	EmptyTitleLang string `json:"empty_title_lang"`
	// UniformCover locks the container ratio (props.uniform_cover).
	UniformCover bool `json:"uniform_cover,omitempty"`
}

// DefaultProps returns the component.json defaults (num 10, by time, order
// desc, render grid, card poster-v, ratio 3-4, pageurl manga/show,
// empty_title_lang string_no_have).
func DefaultProps() Props {
	return Props{
		Num:            DefaultNum,
		Type:           0,
		By:             ByTime,
		Order:          OrderDesc,
		Render:         RenderGrid,
		PageURL:        DefaultPageURL,
		Card:           DefaultCard,
		Ratio:          DefaultRatio,
		EmptyTitleLang: DefaultEmptyLang,
	}
}

// Normalize applies the render-time default chain (enum/string defaults).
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
	if p.EmptyTitleLang == "" {
		p.EmptyTitleLang = DefaultEmptyLang
	}
	return p
}

// Validate performs a strict schema check (enum + num range).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("manga_list: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("manga_list: by %q not in %v", p.By, ByValues)
	}
	if p.Order != "" && !containsString(OrderValues, p.Order) {
		return fmt.Errorf("manga_list: order %q not in %v", p.Order, OrderValues)
	}
	if p.Render != "" && !containsString(RenderValues, p.Render) {
		return fmt.Errorf("manga_list: render %q not in %v", p.Render, RenderValues)
	}
	if p.Card != "" && !containsString(CardValues, p.Card) {
		return fmt.Errorf("manga_list: card %q not in %v", p.Card, CardValues)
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
		"num":              {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"type":             {Type: "category", Mid: 12, Default: 0, Trait: "category"},
		"by":               {Type: "enum", Default: ByTime, Values: toAny(ByValues), Trait: "sort"},
		"order":            {Type: "enum", Default: OrderDesc, Values: toAny(OrderValues)},
		"render":           {Type: "enum", Default: RenderGrid, Values: toAny(RenderValues), Trait: "layout"},
		"paging":           {Type: "boolean", Default: false, Trait: "paging"},
		"pageurl":          {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
		"card":             {Type: "enum", Default: DefaultCard, Values: toAny(CardValues), Trait: "card"},
		"ratio":            {Type: "string", Default: DefaultRatio, Trait: "cover_ratio"},
		"empty_title":      {Type: "string", Default: "", Trait: "empty_title"},
		"empty_title_lang": {Type: "string", Default: DefaultEmptyLang, Trait: "empty_title_lang"},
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
		PeerStyles: []string{},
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

// gridPagingNum reproduces pb_grid_paging_num: round up to a multiple of 60
// (min 60) so the last grid row is never short.
func gridPagingNum(num int) int {
	if num < 60 {
		return 60
	}
	return ((num + 59) / 60) * 60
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
