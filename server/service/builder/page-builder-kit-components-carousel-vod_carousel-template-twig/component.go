package vodcarousel

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	// ComponentID is the component id ("vod_carousel").
	ComponentID = "vod_carousel"
	// LabelKey is the admin i18n key for the component label
	// (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_vod_carousel"
	// Category is the component category (component.json category).
	Category = "carousel"
	// Kind is the component kind (component.json kind).
	Kind = "carousel"
	// StyleMode is the component style mode (component.json styleMode).
	StyleMode = "component"
	// AssetCSS is the component stylesheet filename (component.json assets.css).
	AssetCSS = "style.css"
	// AssetJS is the component script filename (component.json assets.js).
	AssetJS = "script.js"
)

// Bind values (component.json props.bind.values).
const (
	BindVod   = "vod"
	BindManga = "manga"
	BindArt   = "art"
)

// BindValues are the allowed bind enum values, in declaration order.
var BindValues = []string{BindVod, BindManga, BindArt}

// Sort (by) values (component.json props.by.values).
const (
	ByTime      = "time"
	ByHits      = "hits"
	ByHitsDay   = "hits_day"
	ByHitsWeek  = "hits_week"
	ByHitsMonth = "hits_month"
	ByScore     = "score"
)

// SortValues are the allowed by enum values, in declaration order.
var SortValues = []string{ByTime, ByHits, ByHitsDay, ByHitsWeek, ByHitsMonth, ByScore}

// FillByValues are the allowed fill_by enum values, in declaration order.
// Note the order differs from by: component.json lists hits first, time last.
var FillByValues = []string{ByHits, ByHitsDay, ByHitsWeek, ByHitsMonth, ByScore, ByTime}

// Props defaults and bounds (component.json).
const (
	DefaultBind   = BindVod
	DefaultType   = 0
	DefaultNum    = 6
	NumMin        = 1
	NumMax        = 12
	DefaultBy     = ByHitsMonth
	DefaultLevel  = "9"
	DefaultFillBy = ByHitsMonth
)

// PropSchema is one component.json props entry. Only the fields the component
// definition and sanitizer read are kept: type, min/max (numbers), values
// (enums), trait, and mid (category mid). Defaults live in DefaultProps, not in
// the schema — the same split as v11 (component.json vs PageBuilderKitScaffoldDefaults).
type PropSchema struct {
	Type   string   `json:"type"`             // enum|category|number|string
	Min    *int     `json:"min,omitempty"`    // number lower bound
	Max    *int     `json:"max,omitempty"`    // number upper bound
	Values []string `json:"values,omitempty"` // enum allowed values
	Trait  string   `json:"trait,omitempty"`  // bind|category|count|sort|level
	Mid    int      `json:"mid,omitempty"`    // category mid (0 = absent)
}

func intPtr(v int) *int { return &v }

// Props is the typed props for vod_carousel, mirroring component.json props
// plus their defaults.
type Props struct {
	// Bind selects the feed entity: vod|manga|art (default vod).
	Bind string `json:"bind"`
	// Type is the category filter; 0 = all (component.json props.type, mid 1).
	Type int `json:"type"`
	// Num is the item count (default 6). The v11 template only clamps the lower
	// bound (num < 1 -> 1); the schema upper bound [1,12] is enforced by
	// Validate, not by the render-time Normalize.
	Num int `json:"num"`
	// By is the sort key: time|hits|hits_day|hits_week|hits_month|score
	// (default hits_month).
	By string `json:"by"`
	// Level is the recommend level passed to the primary feed (default "9").
	// The v11 template defaults an empty level to "9", so the level=="" branch
	// of Plan is unreachable in practice; see doc.go.
	Level string `json:"level"`
	// FillBy is the fill-pass sort key when the recommend slots are
	// under-filled: hits|hits_day|hits_week|hits_month|score|time
	// (default hits_month, following by). The v11 template collapses an
	// explicit hits/time to hits_month.
	FillBy string `json:"fill_by"`
}

// DefaultProps returns the component defaults, mirroring component.json
// defaults and template.twig's `|default(...)` chain.
func DefaultProps() Props {
	return Props{
		Bind:   DefaultBind,
		Type:   DefaultType,
		Num:    DefaultNum,
		By:     DefaultBy,
		Level:  DefaultLevel,
		FillBy: DefaultFillBy,
	}
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"bind":    {Type: "enum", Values: BindValues, Trait: "bind"},
		"type":    {Type: "category", Mid: 1, Trait: "category"},
		"num":     {Type: "number", Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"by":      {Type: "enum", Values: SortValues, Trait: "sort"},
		"level":   {Type: "string", Trait: "level"},
		"fill_by": {Type: "enum", Values: FillByValues, Trait: "sort"},
	}
}

// Meta is the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"style_mode"`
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
		StyleMode:  StyleMode,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": AssetCSS, "js": AssetJS},
		Props:      Schema(),
		PageTypes:  []string{"home", "list", "detail"},
		Requires:   []string{},
	}
}

// Validate performs a strict schema check. It returns an error for an unknown
// enum value or an out-of-range number — the props-schema half of the contract,
// the opposite of Normalize's silent coercion. Level is a free-form string and
// is not constrained here (the template passes it through).
func (p Props) Validate() error {
	if !contains(BindValues, p.Bind) {
		return fmt.Errorf("props.bind: %q not in %v", p.Bind, BindValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("props.num: %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if !contains(SortValues, p.By) {
		return fmt.Errorf("props.by: %q not in %v", p.By, SortValues)
	}
	if !contains(FillByValues, p.FillBy) {
		return fmt.Errorf("props.fill_by: %q not in %v", p.FillBy, FillByValues)
	}
	if p.Type < 0 {
		return fmt.Errorf("props.type: %d must be >= 0", p.Type)
	}
	return nil
}

// Normalize applies the render-time defaults and clamps, mirroring the v11
// template's `props.x|default(...)` chain plus its inline guards. Empty or
// unknown enum values fall back to the component defaults; num is defaulted
// when zero and raised to 1 when negative (the template has no upper clamp);
// fill_by follows by when empty and collapses hits/time to hits_month. It never
// returns an error — the strict counterpart is Validate.
func (p Props) Normalize() Props {
	p.Bind = normalizeEnum(strings.TrimSpace(p.Bind), DefaultBind, BindValues)
	p.By = normalizeEnum(strings.TrimSpace(p.By), DefaultBy, SortValues)
	p.FillBy = normalizeFillBy(strings.TrimSpace(p.FillBy), p.By)
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.Num < NumMin {
		p.Num = NumMin
	}
	if strings.TrimSpace(p.Level) == "" {
		p.Level = DefaultLevel
	}
	return p
}

// normalizeFillBy reproduces the v11 template's fill_by chain:
//
//	fill_by = props.fill_by|default(by)
//	if fill_by == 'hits' or fill_by == 'time': fill_by = 'hits_month'
//
// An unknown value (not in FillByValues) falls back to DefaultFillBy.
func normalizeFillBy(v, by string) string {
	if v == "" {
		v = by
	}
	if v == ByHits || v == ByTime {
		v = ByHitsMonth
	}
	if !contains(FillByValues, v) {
		v = DefaultFillBy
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

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
