package contentfeed

import (
	"fmt"
	"strconv"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "content_feed"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_content_feed"
	// Category is the component category ("list").
	Category = "list"
	// Kind is the component kind ("content").
	Kind = "content"
	// StyleMode is the component.json styleMode ("own").
	StyleMode = "own"
	// CSSAsset is the peer stylesheet file name.
	CSSAsset = "style.css"
	// JSAsset is the peer script file name.
	JSAsset = "script.js"
)

// Bind values (component.json props.bind.values), in declaration order.
const (
	BindVod     = "vod"
	BindManga   = "manga"
	BindArt     = "art"
	BindTopic   = "topic"
	BindLive    = "live"
	BindWebsite = "website"
	BindGbook   = "gbook"
	BindActor   = "actor"
	BindRole    = "role"
)

// BindValues are the allowed bind enum values.
var BindValues = []string{BindVod, BindManga, BindArt, BindTopic, BindLive, BindWebsite, BindGbook, BindActor, BindRole}

// Render values (component.json props.render.values).
const (
	RenderGrid      = "grid"
	RenderSlider    = "slider"
	RenderFilmstrip = "filmstrip"
)

// RenderValues are the allowed render enum values.
var RenderValues = []string{RenderGrid, RenderSlider, RenderFilmstrip}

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

// Props defaults and bounds (component.json).
const (
	DefaultBind    = BindVod
	DefaultRender  = RenderGrid
	DefaultNum     = 12
	NumMin         = 1
	NumMax         = 50
	DefaultBy      = ByTime
	DefaultOrder   = OrderDesc
	DefaultPageURL = "vod/show"
	DefaultCard    = CardPosterH
	DefaultRatio   = "default"
)

// Props is the typed content_feed props (component.json "props"). Type is kept
// as the raw designer value (an int category id or the string "current"), which
// the template resolves through the shared pb_list_type_id macro.
type Props struct {
	// Bind selects the data source (enum, default vod).
	Bind string `json:"bind"`
	// Title is the optional section title (unused by the dispatcher markup but
	// forwarded to the delegated list).
	Title string `json:"title"`
	// Render selects the list layout (enum, default grid).
	Render string `json:"render"`
	// Num is the item count (number, default 12, min 1, max 50).
	Num int `json:"num"`
	// Type is the category filter: an int id or the string "current".
	Type any `json:"type,omitempty"`
	// By is the sort key (enum, default time).
	By string `json:"by"`
	// Order is the sort direction (enum, default desc).
	Order string `json:"order"`
	// Paging toggles pagination (default false).
	Paging bool `json:"paging"`
	// PageURL is the pagination base route (default vod/show).
	PageURL string `json:"pageurl"`
	// Relation toggles relation mode (default false).
	Relation bool `json:"relation"`
	// Refresh toggles the "换一换" refresh container (default false).
	Refresh bool `json:"refresh"`
	// Card is the cover orientation (enum, default poster-h).
	Card string `json:"card"`
	// Ratio is the cover ratio token (default "default").
	Ratio string `json:"ratio"`
}

// DefaultProps returns the component.json defaults, mirroring fixtures/default.json.
func DefaultProps() Props {
	return Props{
		Bind:    DefaultBind,
		Render:  DefaultRender,
		Num:     DefaultNum,
		Type:    0,
		By:      DefaultBy,
		Order:   DefaultOrder,
		PageURL: DefaultPageURL,
		Card:    DefaultCard,
		Ratio:   DefaultRatio,
	}
}

// Normalize applies the render-time default chain (the template's
// `props.x|default(...)`). Empty enum values fall back to their defaults; num
// defaults to 12 when zero and clamps to >= 1 (the template has no upper clamp,
// the schema max 50 is enforced by Validate).
func (p Props) Normalize() Props {
	p.Bind = normalizeEnum(strings.TrimSpace(p.Bind), DefaultBind, BindValues)
	p.Render = normalizeEnum(strings.TrimSpace(p.Render), DefaultRender, RenderValues)
	p.By = normalizeEnum(strings.TrimSpace(p.By), DefaultBy, SortValues)
	p.Order = normalizeEnum(strings.TrimSpace(p.Order), DefaultOrder, OrderValues)
	p.Card = normalizeEnum(strings.TrimSpace(p.Card), DefaultCard, CardValues)
	if p.PageURL == "" {
		p.PageURL = DefaultPageURL
	}
	if p.Ratio == "" {
		p.Ratio = DefaultRatio
	}
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.Num < NumMin {
		p.Num = NumMin
	}
	return p
}

// Validate performs a strict schema check, mirroring the drop conditions of the
// v11 props sanitizer: an unknown enum value or an out-of-range num is dropped
// (a data-loss signal), so it is reported as an error.
func (p Props) Validate() error {
	if !contains(BindValues, p.Bind) {
		return fmt.Errorf("content_feed: bind %q not in %v", p.Bind, BindValues)
	}
	if p.Render != "" && !contains(RenderValues, p.Render) {
		return fmt.Errorf("content_feed: render %q not in %v", p.Render, RenderValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("content_feed: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !contains(SortValues, p.By) {
		return fmt.Errorf("content_feed: by %q not in %v", p.By, SortValues)
	}
	if p.Order != "" && !contains(OrderValues, p.Order) {
		return fmt.Errorf("content_feed: order %q not in %v", p.Order, OrderValues)
	}
	if p.Card != "" && !contains(CardValues, p.Card) {
		return fmt.Errorf("content_feed: card %q not in %v", p.Card, CardValues)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	Trait   string   `json:"trait,omitempty"`
	Mid     int      `json:"mid,omitempty"`
}

func intPtr(v int) *int { return &v }

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"bind":     {Type: "enum", Values: BindValues, Trait: "bind"},
		"title":    {Type: "string", Trait: "title"},
		"render":   {Type: "enum", Values: RenderValues, Trait: "layout"},
		"num":      {Type: "number", Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"type":     {Type: "category", Mid: 1, Trait: "category"},
		"by":       {Type: "enum", Values: SortValues, Trait: "sort"},
		"order":    {Type: "enum", Values: OrderValues},
		"paging":   {Type: "boolean", Trait: "paging"},
		"pageurl":  {Type: "string", Trait: "pageurl"},
		"relation": {Type: "boolean", Trait: "relation"},
		"refresh":  {Type: "boolean", Trait: "refresh"},
		"card":     {Type: "enum", Values: CardValues, Trait: "card"},
		"ratio":    {Type: "string", Trait: "cover_ratio"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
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
	Context    ContextSchema         `json:"context"`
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
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: []string{"home", "list", "detail"},
			Requires:  []string{},
		},
	}
}

// resolveTypeID mirrors the shared macros.twig pb_list_type_id macro:
//
//	cur = (cur_tid ~ '') + 0
//	if type_raw == 'current'            -> cur
//	elseif (type_raw == 0 or '0') and cur > 0 -> cur
//	else                                -> int(type_raw)
func resolveTypeID(raw any, cur int) int {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "current" {
			return cur
		}
		if s == "0" {
			if cur > 0 {
				return cur
			}
			return 0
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

// useRefresh mirrors the template's refresh chain:
//
//	_refresh_on = refresh is true / 1 / '1' / 'true' (the sanitizer already
//	coerces refresh to a Go bool via PHP's bool cast)
//	use_refresh = _refresh_on and not paging and not relation and bind != 'gbook'
func useRefresh(p Props) bool {
	return p.Refresh && !p.Paging && !p.Relation && p.Bind != BindGbook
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
