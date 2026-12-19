package mediarelatedpanel

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	// ComponentID is the component id ("media_related_panel").
	ComponentID = "media_related_panel"
	// LabelKey is the admin i18n key for the component label
	// (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_media_related_panel"
	// Category is the component category (component.json category).
	Category = "detail"
	// Kind is the component kind (component.json kind).
	Kind = "detail"
	// AssetCSS is the component stylesheet filename (component.json assets.css).
	AssetCSS = "style.css"
	// AssetJS is the component script filename (component.json assets.js).
	AssetJS = "script.js"
)

// bind values (component.json props.bind.values).
const (
	BindVod   = "vod"
	BindArt   = "art"
	BindManga = "manga"
)

// BindValues are the allowed bind enum values, in declaration order.
var BindValues = []string{BindVod, BindArt, BindManga}

// by values (component.json props.by.values).
const (
	ByHits  = "hits"
	ByTime  = "time"
	ByScore = "score"
)

// ByValues are the allowed by enum values, in declaration order.
var ByValues = []string{ByHits, ByTime, ByScore}

// layout values (component.json props.layout.values).
const (
	LayoutGrid = "grid"
	LayoutRows = "rows"
)

// LayoutValues are the allowed layout enum values, in declaration order.
var LayoutValues = []string{LayoutGrid, LayoutRows}

// context values (component.json props.context.values).
const (
	ContextDetail = "detail"
	ContextPlay   = "play"
)

// ContextValues are the allowed context enum values, in declaration order.
var ContextValues = []string{ContextDetail, ContextPlay}

// card values (component.json props.card.values).
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values, in declaration order.
var CardValues = []string{CardPosterH, CardPosterV}

// num bounds (component.json props.num.min/max).
const (
	NumMin = 4
	NumMax = 24
)

// Default string props (component.json defaults).
const (
	DefaultTitle     = "相关推荐"
	DefaultTitleLang = "string_xgtj"
	DefaultRatio     = "default"
	// EmptyTitleLang is the fixed empty-state title_lang the template passes
	// to the shared empty_state partial.
	EmptyTitleLang = "string_no_have"
)

// PropSchema is one component.json props entry. Only the fields the component
// definition and sanitizer read are kept: type, min/max (numbers), values
// (enums), trait, and mid (category mid). Defaults live in DefaultProps, not in
// the schema — the same split as v11 (component.json vs scaffold defaults).
type PropSchema struct {
	Type   string   `json:"type"`             // enum|category|number|string|boolean
	Min    *int     `json:"min,omitempty"`    // number lower bound
	Max    *int     `json:"max,omitempty"`    // number upper bound
	Values []string `json:"values,omitempty"` // enum allowed values
	Trait  string   `json:"trait,omitempty"`  // bind|category|count|by|title|...
	Mid    int      `json:"mid,omitempty"`    // category mid (0 = absent)
}

func intPtr(v int) *int { return &v }

// Props is the typed props for media_related_panel, mirroring component.json
// props plus its defaults. Booleans are already-defaulted scalar fields (the
// sanitizer/scaffold applies the component.json defaults before Render; callers
// start from DefaultProps and override fields rather than from a zero struct,
// whose Relation would otherwise read false instead of the default true).
type Props struct {
	// Title is the panel heading (default "相关推荐").
	Title string `json:"title"`
	// TitleLang is the i18n key for the title (default "string_xgtj").
	TitleLang string `json:"title_lang"`
	// Num is the item count, clamped to [4,24] (default 10).
	Num int `json:"num"`
	// Relation toggles relation-first selection (default true).
	Relation bool `json:"relation"`
	// Bind selects the feed entity: vod|art|manga (default vod).
	Bind string `json:"bind"`
	// Type is the category filter. It is either a non-negative category id or
	// the literal "current" (the sanitizer keeps the string "current" to mean
	// "follow the subject's own category"). 0 and "current" both resolve to the
	// subject's category in Query.
	Type any `json:"type"`
	// Layout selects the list presentation: grid|rows (default grid, or rows
	// when bind==art).
	Layout string `json:"layout"`
	// Context selects the page context: detail|play (default detail).
	Context string `json:"context"`
	// By is the sort key: hits|time|score (default hits).
	By string `json:"by"`
	// Card is the cover frame: poster-h|poster-v (default poster-h).
	Card string `json:"card"`
	// Ratio is the cover-ratio token (default "default").
	Ratio string `json:"ratio"`
	// RowCompact is forwarded to art_row as compact (default false).
	RowCompact bool `json:"row_compact"`
	// TextOnly is read by the v11 template (p.text_only) but is NOT declared in
	// component.json, so it is excluded from Schema(); it switches the art rows
	// to text-only and adds rows--art-text (default false).
	TextOnly bool `json:"-"`
}

// DefaultProps returns the component defaults, mirroring component.json
// defaults and the v11 template's `p.x|default(...)` chain.
func DefaultProps() Props {
	return Props{
		Title:      DefaultTitle,
		TitleLang:  DefaultTitleLang,
		Num:        10,
		Relation:   true,
		Bind:       BindVod,
		Type:       0,
		Layout:     LayoutGrid,
		Context:    ContextDetail,
		By:         ByHits,
		Card:       CardPosterH,
		Ratio:      DefaultRatio,
		RowCompact: false,
		TextOnly:   false,
	}
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":       {Type: "string", Trait: "title"},
		"title_lang":  {Type: "string", Trait: "title_lang"},
		"num":         {Type: "number", Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"relation":    {Type: "boolean", Trait: "relation"},
		"bind":        {Type: "enum", Values: BindValues, Trait: "bind"},
		"type":        {Type: "category", Mid: 1, Trait: "category"},
		"layout":      {Type: "enum", Values: LayoutValues, Trait: "layout"},
		"context":     {Type: "enum", Values: ContextValues, Trait: "context"},
		"by":          {Type: "enum", Values: ByValues, Trait: "by"},
		"card":        {Type: "enum", Values: CardValues, Trait: "card"},
		"ratio":       {Type: "string", Trait: "cover_ratio"},
		"row_compact": {Type: "boolean", Trait: "row_compact"},
	}
}

// Meta is the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	// Context mirrors component.json context.
	PageTypes []string `json:"page_types"`
	Requires  []string `json:"requires"`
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
		Assets:     map[string]string{"css": AssetCSS, "js": AssetJS},
		Props:      Schema(),
		PageTypes:  []string{ContextDetail, ContextPlay},
		Requires:   []string{},
	}
}

// Validate performs a strict schema check. It returns an error for an unknown
// enum value, an out-of-range number, or an invalid category value — the
// props-schema half of the contract, the opposite of Normalize's silent
// coercion.
func (p Props) Validate() error {
	if !contains(BindValues, p.Bind) {
		return fmt.Errorf("props.bind: %q not in %v", p.Bind, BindValues)
	}
	if !contains(ByValues, p.By) {
		return fmt.Errorf("props.by: %q not in %v", p.By, ByValues)
	}
	if !contains(LayoutValues, p.Layout) {
		return fmt.Errorf("props.layout: %q not in %v", p.Layout, LayoutValues)
	}
	if !contains(ContextValues, p.Context) {
		return fmt.Errorf("props.context: %q not in %v", p.Context, ContextValues)
	}
	if !contains(CardValues, p.Card) {
		return fmt.Errorf("props.card: %q not in %v", p.Card, CardValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("props.num: %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if err := validateType(p.Type); err != nil {
		return err
	}
	return nil
}

func validateType(v any) error {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if t == "current" {
			return nil
		}
		return fmt.Errorf("props.type: %q must be a non-negative integer or %q", t, "current")
	case int:
		if t < 0 {
			return fmt.Errorf("props.type: %d must be >= 0", t)
		}
		return nil
	case int64:
		if t < 0 {
			return fmt.Errorf("props.type: %d must be >= 0", t)
		}
		return nil
	case float64:
		if t < 0 || t != math.Trunc(t) {
			return fmt.Errorf("props.type: %v must be a non-negative integer", t)
		}
		return nil
	default:
		return fmt.Errorf("props.type: %v (%T) must be a non-negative integer or %q", v, v, "current")
	}
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `props.x|default(...)` chain plus the component.json bounds. Empty or unknown
// enum values fall back to the component defaults; num below min uses the
// default and above max clamps to max; an empty/unknown type falls back to 0
// (follow the subject); an empty title/title_lang/ratio falls back to its
// default; layout defaults to rows when bind resolves to art. Booleans are
// already-defaulted fields and are left as-is. It never returns an error — the
// strict counterpart is Validate.
func (p Props) Normalize() Props {
	p.Title = normalizeString(strings.TrimSpace(p.Title), DefaultTitle)
	p.TitleLang = normalizeString(strings.TrimSpace(p.TitleLang), DefaultTitleLang)
	p.Ratio = normalizeString(strings.TrimSpace(p.Ratio), DefaultRatio)

	p.Bind = normalizeEnum(strings.TrimSpace(p.Bind), BindVod, BindValues)
	p.By = normalizeEnum(strings.TrimSpace(p.By), ByHits, ByValues)
	p.Context = normalizeEnum(strings.TrimSpace(p.Context), ContextDetail, ContextValues)
	p.Card = normalizeEnum(strings.TrimSpace(p.Card), CardPosterH, CardValues)

	defaultLayout := LayoutGrid
	if p.Bind == BindArt {
		defaultLayout = LayoutRows
	}
	p.Layout = normalizeEnum(strings.TrimSpace(p.Layout), defaultLayout, LayoutValues)

	if p.Num < NumMin {
		p.Num = DefaultProps().Num
	}
	if p.Num > NumMax {
		p.Num = NumMax
	}

	p.Type = normalizeType(p.Type)
	return p
}

func normalizeString(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func normalizeEnum(v, def string, allowed []string) string {
	if v == "" {
		return def
	}
	if contains(allowed, v) {
		return v
	}
	return def
}

func normalizeType(v any) any {
	switch t := v.(type) {
	case nil:
		return 0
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
		if t < 0 || t != math.Trunc(t) {
			return 0
		}
		return int(t)
	default:
		return 0
	}
}

// typeID resolves the category prop for the feed query, mirroring macros.twig
// pb_list_type_id: "current" or 0 (or any non-positive value) follows the
// subject's category; a positive id is used verbatim.
func (p Props) typeID(cur int) int {
	if t, ok := p.Type.(int); ok && t > 0 {
		return t
	}
	return cur
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
