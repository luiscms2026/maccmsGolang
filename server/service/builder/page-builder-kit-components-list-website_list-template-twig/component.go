// Package websitelist is the Go rendering component for the v11 page-builder-kit
// website_list list block (PB66). website_list renders a website row list (rows
// wrapper with cover classes/style + one site_row per website) plus the shared
// list_footer (empty state or paging). The website data (mac_website), the cover
// macros and the shared card/footer partials are injected through Items and
// Resolvers; nil seams degrade rather than fabricating data. See doc.go for
// scope and W07 gaps.
package websitelist

import (
	"fmt"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "website_list"
	LabelKey    = "admin/themedesign/pb_block_website_list"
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

// Card values.
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values.
var CardValues = []string{CardPosterH, CardPosterV}

// Defaults and bounds (component.json).
const (
	DefaultNum     = 8
	NumMin         = 1
	NumMax         = 50
	DefaultPageURL = "website/show"
	DefaultCard    = CardPosterH
	DefaultRatio   = "default"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one already-fetched website row, passed opaquely to the card partial.
type Item = any

// TypeCover is one mac_type_cover result.
type TypeCover struct {
	Orient string `json:"orient"` // "h" | "v"
	Ratio  string `json:"ratio"`
}

// Props is the typed component.json "props" schema for website_list.
type Props struct {
	Type    any    `json:"type,omitempty"`
	Num     int    `json:"num"`
	By      string `json:"by"`
	Order   string `json:"order"`
	Paging  bool   `json:"paging"`
	PageURL string `json:"pageurl"`
	Card    string `json:"card"`
	Ratio   string `json:"ratio"`
}

// DefaultProps returns the component.json defaults (num 8, by hits, order desc,
// card poster-h, ratio default, pageurl website/show).
func DefaultProps() Props {
	return Props{
		Type:    0,
		Num:     DefaultNum,
		By:      ByHits,
		Order:   OrderDesc,
		PageURL: DefaultPageURL,
		Card:    DefaultCard,
		Ratio:   DefaultRatio,
	}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.By == "" {
		p.By = ByHits
	}
	if p.Order == "" {
		p.Order = OrderDesc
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

// Validate performs a strict schema check (num 1..50, by/order/card enums).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("website_list: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("website_list: by %q not in %v", p.By, ByValues)
	}
	if p.Order != "" && !containsString(OrderValues, p.Order) {
		return fmt.Errorf("website_list: order %q not in %v", p.Order, OrderValues)
	}
	if p.Card != "" && !containsString(CardValues, p.Card) {
		return fmt.Errorf("website_list: card %q not in %v", p.Card, CardValues)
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
		"type":    {Type: "category", Mid: 1, Default: 0, Trait: "category"},
		"num":     {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"by":      {Type: "enum", Default: ByHits, Values: toAny(ByValues), Trait: "sort"},
		"order":   {Type: "enum", Default: OrderDesc, Values: toAny(OrderValues)},
		"paging":  {Type: "boolean", Default: false, Trait: "paging"},
		"pageurl": {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
		"card":    {Type: "enum", Default: DefaultCard, Values: toAny(CardValues), Trait: "card"},
		"ratio":   {Type: "string", Default: DefaultRatio, Trait: "cover_ratio"},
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
		StyleMode:  "peer_only",
		PeerStyles: []string{"_shared/css/peers.css"},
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
