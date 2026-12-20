package novelhomebanner

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	// ComponentID is the component id ("novel_home_banner").
	ComponentID = "novel_home_banner"
	// LabelKey is the admin i18n key for the component label
	// (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_novel_home_banner"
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

// Props defaults and bounds (component.json).
const (
	DefaultBind = BindArt // note: art, unlike most carousels which default to vod
	DefaultType = 0
	TypeMid     = 2 // category mid (component.json props.type.mid)
	DefaultNum  = 6
	NumMin      = 1
	NumMax      = 12
	DefaultBy   = ByHitsWeek
)

// CTA labels and their i18n keys, derived from bind (v11 template.twig's
// `{% set cta %}...{% set cta_lang %}...` chain).
const (
	CtaArt       = "立即阅读"
	CtaManga     = "开始阅读"
	CtaVod       = "立即观看"
	CtaLangArt   = "manga_spot_read"
	CtaLangManga = "manga_read_now"
	CtaLangVod   = "novel_banner_cta_watch"
)

// PropSchema is one component.json props entry. Only the fields the component
// definition and sanitizer read are kept: type, min/max (numbers), values
// (enums), trait, and mid (category mid). Defaults live in DefaultProps, not in
// the schema — the same split as v11 (component.json vs PageBuilderKitScaffoldDefaults).
type PropSchema struct {
	Type   string   `json:"type"`             // enum|category|number
	Min    *int     `json:"min,omitempty"`    // number lower bound
	Max    *int     `json:"max,omitempty"`    // number upper bound
	Values []string `json:"values,omitempty"` // enum allowed values
	Trait  string   `json:"trait,omitempty"`  // bind|category|count|sort
	Mid    int      `json:"mid,omitempty"`    // category mid (0 = absent)
}

func intPtr(v int) *int { return &v }

// Props is the typed props for novel_home_banner, mirroring component.json
// props plus their defaults.
type Props struct {
	// Bind selects the feed entity: vod|manga|art (default art).
	Bind string `json:"bind"`
	// Type is the category filter; 0 = all (component.json props.type, mid 2).
	Type int `json:"type"`
	// Num is the item count (default 6). The v11 template only defaults an
	// empty value to 6; the schema bounds [1,12] are enforced by Validate, not
	// by the render-time Normalize.
	Num int `json:"num"`
	// By is the sort key: time|hits|hits_day|hits_week|hits_month|score
	// (default hits_week).
	By string `json:"by"`
}

// DefaultProps returns the component defaults, mirroring component.json
// defaults and template.twig's `|default(...)` chain.
func DefaultProps() Props {
	return Props{Bind: DefaultBind, Type: DefaultType, Num: DefaultNum, By: DefaultBy}
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"bind": {Type: "enum", Values: BindValues, Trait: "bind"},
		"type": {Type: "category", Mid: TypeMid, Trait: "category"},
		"num":  {Type: "number", Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"by":   {Type: "enum", Values: SortValues, Trait: "sort"},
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
// the opposite of Normalize's silent coercion.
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
	if p.Type < 0 {
		return fmt.Errorf("props.type: %d must be >= 0", p.Type)
	}
	return nil
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `props.x|default(...)` chain. Empty or unknown enum values fall back to the
// component defaults; num is defaulted when zero and raised to 1 when negative
// (the template has no upper clamp); type is passed through (the template's
// `|default(0)` is a no-op for 0, which is already the default). It never
// returns an error — the strict counterpart is Validate.
func (p Props) Normalize() Props {
	p.Bind = normalizeEnum(strings.TrimSpace(p.Bind), DefaultBind, BindValues)
	p.By = normalizeEnum(strings.TrimSpace(p.By), DefaultBy, SortValues)
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.Num < NumMin {
		p.Num = NumMin
	}
	return p
}

// Query builds the feed query for these props (v11
// mac_pb_feed({bind, num, by, type})), using the normalized values.
func (p Props) Query() FeedQuery {
	p = p.Normalize()
	return FeedQuery{Bind: p.Bind, Num: p.Num, By: p.By, Type: p.Type}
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
