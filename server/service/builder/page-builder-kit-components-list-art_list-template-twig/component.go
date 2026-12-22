package artlist

import (
	"fmt"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "art_list"
	LabelKey    = "admin/themedesign/pb_block_art_list"
	Category    = "list"
	Kind        = "content"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Render values (component.json props.render.values).
const (
	RenderGrid   = "grid"
	RenderList   = "list"
	RenderSlider = "slider"
)

// RenderValues are the allowed render enum values.
var RenderValues = []string{RenderGrid, RenderList, RenderSlider}

// Sort (by) values.
const (
	ByTime      = "time"
	ByHits      = "hits"
	ByHitsDay   = "hits_day"
	ByHitsWeek  = "hits_week"
	ByHitsMonth = "hits_month"
	ByScore     = "score"
)

// SortValues are the allowed by enum values.
var SortValues = []string{ByTime, ByHits, ByHitsDay, ByHitsWeek, ByHitsMonth, ByScore}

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

// ListVariant values.
const (
	ListVariantPlain     = ""
	ListVariantNovelHome = "novel-home"
)

// ListVariantValues are the allowed list_variant enum values.
var ListVariantValues = []string{ListVariantPlain, ListVariantNovelHome}

// num bounds (component.json props.num.min/max).
const (
	NumMin = 1
	NumMax = 50
)

// Defaults (component.json / template fallbacks).
const (
	DefaultNum        = 8
	NumRenderFallback = 8
	DefaultBy         = ByTime
	DefaultOrder      = OrderDesc
	DefaultRender     = RenderGrid
	DefaultPageURL    = "art/show"
	DefaultCard       = CardPosterV
	DefaultRatio      = "3-4"
	DefaultEmptyLang  = "string_no_have"
	EmptyLangFilter   = "pb_art_empty_filter"
	EmptyLangDefault  = "string_empty_default"
	EmptyTitleFilter  = "暂无符合条件的文章"
	EmptyTitleDefault = "暂无内容"
	DefaultColNum     = 4
)

// gridStep mirrors pb_grid_paging_num: round num up to a multiple of 60 with a
// floor of 60.
const gridStep = 60

// Props is the typed v11 component.json "props" schema for art_list. Type is
// the raw category filter (int id or "current"); TextOnly is a pointer because
// the template uses `props.text_only is defined ? … : (render == 'list')`.
type Props struct {
	Num            int    `json:"num"`
	Type           any    `json:"type,omitempty"`
	By             string `json:"by"`
	Order          string `json:"order"`
	Render         string `json:"render"`
	TextOnly       *bool  `json:"text_only,omitempty"`
	ListVariant    string `json:"list_variant"`
	Paging         bool   `json:"paging"`
	PageURL        string `json:"pageurl"`
	Card           string `json:"card"`
	Ratio          string `json:"ratio"`
	EmptyTitle     string `json:"empty_title"`
	EmptyTitleLang string `json:"empty_title_lang"`
	// ColNum is the runtime col_num prop (v11 props.col_num|default(4), read by
	// the text-columns split; NOT declared in component.json).
	ColNum int `json:"-"`
}

// DefaultProps returns the component.json defaults (num 8, type 0, by time,
// order desc, render grid, paging false, pageurl art/show, card poster-v,
// ratio 3-4, empty_title_lang string_no_have).
func DefaultProps() Props {
	return Props{
		Num:            DefaultNum,
		Type:           0,
		By:             DefaultBy,
		Order:          DefaultOrder,
		Render:         DefaultRender,
		Paging:         false,
		PageURL:        DefaultPageURL,
		Card:           DefaultCard,
		Ratio:          DefaultRatio,
		EmptyTitleLang: DefaultEmptyLang,
		ColNum:         DefaultColNum,
	}
}

// Normalize applies the render-time default chain (the template's
// `props.x|default(...)`). Empty enum/string values fall back to their defaults;
// num below 1 falls back to 8; type resolves "current"/0 to the raw value
// (follow the subject's category) via normalizeType.
func (p Props) Normalize() Props {
	p.By = normalizeString(strings.TrimSpace(p.By), DefaultBy)
	p.Order = normalizeString(strings.TrimSpace(p.Order), DefaultOrder)
	p.Render = normalizeString(strings.TrimSpace(p.Render), DefaultRender)
	p.Card = normalizeString(strings.TrimSpace(p.Card), DefaultCard)
	p.Ratio = normalizeString(strings.TrimSpace(p.Ratio), DefaultRatio)
	p.PageURL = normalizeString(strings.TrimSpace(p.PageURL), DefaultPageURL)
	p.ListVariant = normalizeString(strings.TrimSpace(p.ListVariant), ListVariantPlain)
	p.EmptyTitleLang = normalizeString(strings.TrimSpace(p.EmptyTitleLang), DefaultEmptyLang)
	if p.Num < 1 {
		p.Num = NumRenderFallback
	}
	p.Type = normalizeType(p.Type)
	return p
}

// Validate performs a strict schema check, mirroring the drop conditions of the
// v11 props sanitizer: unknown enum values, out-of-range num, or an invalid
// category value are reported as errors.
func (p Props) Validate() error {
	if !contains(SortValues, p.By) {
		return fmt.Errorf("art_list: props.by %q not in %v", p.By, SortValues)
	}
	if !contains(OrderValues, p.Order) {
		return fmt.Errorf("art_list: props.order %q not in %v", p.Order, OrderValues)
	}
	if !contains(RenderValues, p.Render) {
		return fmt.Errorf("art_list: props.render %q not in %v", p.Render, RenderValues)
	}
	if !contains(CardValues, p.Card) {
		return fmt.Errorf("art_list: props.card %q not in %v", p.Card, CardValues)
	}
	if !contains(ListVariantValues, p.ListVariant) {
		return fmt.Errorf("art_list: props.list_variant %q not in %v", p.ListVariant, ListVariantValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("art_list: props.num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if err := validateType(p.Type); err != nil {
		return err
	}
	return nil
}

// typeID resolves the category prop (pb_list_type_id): "current"/0 follow the
// subject's category when positive; a positive id is verbatim.
func (p Props) typeID(cur int) int {
	return listTypeID(p.Type, cur)
}

// listTypeID reproduces macros.twig pb_list_type_id.
func listTypeID(typeRaw any, cur int) int {
	switch v := typeRaw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "current" {
			return cur
		}
		if n, err := strconv.Atoi(s); err == nil {
			if n == 0 && cur > 0 {
				return cur
			}
			return n
		}
		return 0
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

// gridPagingNum reproduces pb_grid_paging_num: round up to a multiple of 60,
// floor 60.
func gridPagingNum(num int) int {
	if num < gridStep {
		return gridStep
	}
	return ((num + gridStep - 1) / gridStep) * gridStep
}

func validateType(v any) error {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(t) == "current" {
			return nil
		}
		if _, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return nil
		}
		return fmt.Errorf("art_list: props.type %q must be a non-negative integer or %q", t, "current")
	case int:
		if t < 0 {
			return fmt.Errorf("art_list: props.type %d must be >= 0", t)
		}
		return nil
	case int64:
		if t < 0 {
			return fmt.Errorf("art_list: props.type %d must be >= 0", t)
		}
		return nil
	case float64:
		if t < 0 || t != float64(int(t)) {
			return fmt.Errorf("art_list: props.type %v must be a non-negative integer", t)
		}
		return nil
	default:
		return fmt.Errorf("art_list: props.type %v (%T) must be a non-negative integer or %q", v, v, "current")
	}
}

func normalizeType(v any) any {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "current" {
			return "current"
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			return n
		}
		return 0
	case int:
		if t < 0 {
			return 0
		}
		return t
	case int64:
		if t < 0 {
			return 0
		}
		return int(t)
	case float64:
		if t < 0 || t != float64(int(t)) {
			return 0
		}
		return int(t)
	default:
		return 0
	}
}

func normalizeString(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
	Mid     int      `json:"mid,omitempty"`
}

func intPtr(v int) *int { return &v }

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":              {Type: "number", Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"type":             {Type: "category", Mid: 2, Trait: "category"},
		"by":               {Type: "enum", Values: SortValues, Trait: "sort"},
		"order":            {Type: "enum", Values: OrderValues},
		"render":           {Type: "enum", Values: RenderValues, Trait: "layout"},
		"text_only":        {Type: "boolean"},
		"list_variant":     {Type: "enum", Values: ListVariantValues},
		"paging":           {Type: "boolean", Trait: "paging"},
		"pageurl":          {Type: "string", Trait: "pageurl"},
		"card":             {Type: "enum", Values: CardValues, Trait: "card"},
		"ratio":            {Type: "string", Trait: "cover_ratio"},
		"empty_title":      {Type: "string", Trait: "empty_title"},
		"empty_title_lang": {Type: "string", Trait: "empty_title_lang"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// DataSchema mirrors component.json data.
type DataSchema struct {
	Source        string   `json:"source"`
	ListKey       string   `json:"listKey"`
	ArgsFromProps []string `json:"argsFromProps"`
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
	Data       DataSchema            `json:"data"`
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
			PageTypes: []string{"home", "list", "detail"},
			Requires:  []string{},
		},
		Data: DataSchema{
			Source:        "mac_art",
			ListKey:       "list",
			ArgsFromProps: []string{"num", "type", "by", "order", "paging", "pageurl"},
		},
	}
}
