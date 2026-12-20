package actorlist

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Component identity, mirroring v11
// page-builder-kit/components/list/actor_list/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "actor_list"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_actor_list"
	// Category is the component category ("list").
	Category = "list"
	// Kind is the component kind ("content").
	Kind = "content"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// by values (component.json props.by.values), in declaration order.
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

// order values (component.json props.order.values).
const (
	OrderDesc = "desc"
	OrderAsc  = "asc"
)

// OrderValues are the allowed order enum values.
var OrderValues = []string{OrderDesc, OrderAsc}

// card values (component.json props.card.values).
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values.
var CardValues = []string{CardPosterH, CardPosterV}

// num bounds (component.json props.num.min/max).
const (
	NumMin = 1
	NumMax = 50
)

// Default string/primitive props (component.json defaults and the template's
// `|default` chain).
const (
	// NumSchemaDefault is component.json props.num.default (the designer
	// default a fresh block gets; the scaffolder also passes num=12).
	NumSchemaDefault = 12
	// NumRenderDefault is template.twig's `props.num|default(24)` fallback,
	// applied only when the num prop is absent/empty (an older saved block).
	NumRenderDefault = 24
	// DefaultBy is component.json props.by.default and the render fallback.
	DefaultBy = ByTime
	// DefaultOrder is component.json props.order.default and the render
	// fallback.
	DefaultOrder = OrderDesc
	// DefaultPaging is component.json props.paging.default.
	DefaultPaging = false
	// DefaultPageURL is component.json props.pageurl.default and the render
	// fallback (actor/show). The fixtures/default.json "vod\/show" value is a
	// copy-paste artefact and is not reproduced.
	DefaultPageURL = "actor/show"
	// DefaultCard is component.json props.card.default and the render fallback.
	DefaultCard = CardPosterH
	// DefaultRatio is component.json props.ratio.default and the render
	// fallback.
	DefaultRatio = "default"
	// CategoryMid is component.json props.type.mid (the actor category mid).
	CategoryMid = 8
)

// PageTypes are the component.json context.pageTypes for actor_list.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty for actor_list).
var Requires = []string{}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Normalize, not by the schema (the same split as the pagebuilder sanitizer,
// where defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string   `json:"type"`              // category|number|enum|boolean|string
	Default any      `json:"default,omitempty"` // component.json default
	Min     *int     `json:"min,omitempty"`     // number lower bound
	Max     *int     `json:"max,omitempty"`     // number upper bound
	Values  []string `json:"values,omitempty"`  // enum allowed values
	Trait   string   `json:"trait,omitempty"`   // category|count|sort|paging|pageurl|card|cover_ratio
	Mid     int      `json:"mid,omitempty"`     // category mid (0 = absent)
}

func intPtr(v int) *int { return &v }

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The type/min/max/values/trait/mid fields match
// server/service/builder/pagebuilder kitdata.go componentSchemas["actor_list"]
// (which additionally drops mid and defaults, because the sanitizer does not
// read them).
func Schema() map[string]PropSchema {
	min := NumMin
	max := NumMax
	return map[string]PropSchema{
		"type":    {Type: "category", Default: 0, Mid: CategoryMid, Trait: "category"},
		"num":     {Type: "number", Default: NumSchemaDefault, Min: &min, Max: &max, Trait: "count"},
		"by":      {Type: "enum", Default: DefaultBy, Values: ByValues, Trait: "sort"},
		"order":   {Type: "enum", Default: DefaultOrder, Values: OrderValues},
		"paging":  {Type: "boolean", Default: DefaultPaging, Trait: "paging"},
		"pageurl": {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
		"card":    {Type: "enum", Default: DefaultCard, Values: CardValues, Trait: "card"},
		"ratio":   {Type: "string", Default: DefaultRatio, Trait: "cover_ratio"},
	}
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (id/label_key/category/kind/palette/
// peer_styles/assets/props/context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    MetaContext           `json:"context"`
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
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Props is the typed v11 component.json "props" schema for actor_list. Paging
// is a plain bool (default false, an explicit false is identical); the other
// scalars follow the template's `|default` chain in Normalize.
type Props struct {
	// Type is the category filter. It is either a non-negative category id or
	// the literal "current" (the sanitizer keeps "current" to mean "follow the
	// subject's own category"). 0 and "current" both resolve to the subject's
	// category in typeID.
	Type any `json:"type"`
	// Num is the item count (the mac_actor limit). The designer default is 12;
	// the template falls back to 24 when num is absent/empty.
	Num int `json:"num"`
	// By is the sort key: time|hits|hits_day|hits_week|hits_month|score.
	By string `json:"by"`
	// Order is the sort direction: desc|asc.
	Order string `json:"order"`
	// Paging toggles the paging footer and the grid-rounding of num.
	Paging bool `json:"paging"`
	// PageURL is the paging target route (only used when Paging is on).
	PageURL string `json:"pageurl"`
	// Card is the cover frame: poster-h|poster-v.
	Card string `json:"card"`
	// Ratio is the cover-ratio token (default "default").
	Ratio string `json:"ratio"`
}

// DefaultProps returns the component.json props defaults (type 0, num 12, by
// time, order desc, paging false, pageurl actor/show, card poster-h, ratio
// default), mirroring component.json and fixtures/default.json.
func DefaultProps() Props {
	return Props{
		Type:    0,
		Num:     NumSchemaDefault,
		By:      DefaultBy,
		Order:   DefaultOrder,
		Paging:  DefaultPaging,
		PageURL: DefaultPageURL,
		Card:    DefaultCard,
		Ratio:   DefaultRatio,
	}
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `props.x|default(...)` set-chain. Empty enum/string values fall back to their
// defaults; num below 1 falls back to 24 (the template's `props.num|default(24)`,
// distinct from the component.json designer default 12); an empty/unknown type
// falls back to 0 (follow the subject's category). Non-empty values are kept
// verbatim — the strict counterpart is Validate. It never returns an error and
// never mutates the receiver.
func (p Props) Normalize() Props {
	p.By = normalizeString(strings.TrimSpace(p.By), DefaultBy)
	p.Order = normalizeString(strings.TrimSpace(p.Order), DefaultOrder)
	p.Card = normalizeString(strings.TrimSpace(p.Card), DefaultCard)
	p.Ratio = normalizeString(strings.TrimSpace(p.Ratio), DefaultRatio)
	p.PageURL = normalizeString(strings.TrimSpace(p.PageURL), DefaultPageURL)
	if p.Num < 1 {
		p.Num = NumRenderDefault
	}
	p.Type = normalizeType(p.Type)
	return p
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer: an unknown enum
// value, an out-of-range num ([1,50]) or an invalid category value is dropped
// by the sanitizer (a data-loss signal), so it is reported as an error rather
// than silently coerced. Note the render-time num fallback (24) is applied by
// Normalize, not by Validate — the sanitizer drops an absent/zero num, and the
// template then defaults it to 24.
func (p Props) Validate() error {
	if !contains(ByValues, p.By) {
		return fmt.Errorf("actor_list: props.by %q not in %v", p.By, ByValues)
	}
	if !contains(OrderValues, p.Order) {
		return fmt.Errorf("actor_list: props.order %q not in %v", p.Order, OrderValues)
	}
	if !contains(CardValues, p.Card) {
		return fmt.Errorf("actor_list: props.card %q not in %v", p.Card, CardValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("actor_list: props.num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if err := validateType(p.Type); err != nil {
		return err
	}
	return nil
}

// typeID resolves the category prop, mirroring macros.twig pb_list_type_id:
// "current" or 0 (or any non-positive value) follows the subject's category
// when it is positive; a positive id is used verbatim.
func (p Props) typeID(cur int) int {
	return listTypeID(p.Type, cur)
}

// listTypeID reproduces macros.twig pb_list_type_id(type_raw, cur_tid):
// "current" -> cur; (0 or "0") with cur > 0 -> cur; otherwise type_raw.
func listTypeID(typeRaw any, cur int) int {
	if s, ok := typeRaw.(string); ok && s == "current" {
		return cur
	}
	n := 0
	switch t := typeRaw.(type) {
	case int:
		n = t
	case int64:
		n = int(t)
	case float64:
		n = int(t)
	}
	if n == 0 && cur > 0 {
		return cur
	}
	return n
}

func validateType(v any) error {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if t == "current" {
			return nil
		}
		return fmt.Errorf("actor_list: props.type %q must be a non-negative integer or %q", t, "current")
	case int:
		if t < 0 {
			return fmt.Errorf("actor_list: props.type %d must be >= 0", t)
		}
		return nil
	case int64:
		if t < 0 {
			return fmt.Errorf("actor_list: props.type %d must be >= 0", t)
		}
		return nil
	case float64:
		if t < 0 || t != math.Trunc(t) {
			return fmt.Errorf("actor_list: props.type %v must be a non-negative integer", t)
		}
		return nil
	default:
		return fmt.Errorf("actor_list: props.type %v (%T) must be a non-negative integer or %q", v, v, "current")
	}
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
