// Package livelist is the Go rendering component for the v11 page-builder-kit
// live_list list block (PB49). live_list renders a live stream grid: a
// bili-grid wrapper (cover classes/style from the shared pb_cover_classes /
// pb_cover_style macros), one live_card per live stream, and the shared
// list_footer (empty state or paging). The live-stream data (mac_live_list),
// the paging (mac_paging), the cover macros and the shared card/footer partials
// are injected through Items and Resolvers; nil seams degrade rather than
// fabricating data. See doc.go for scope and W07 gaps.
package livelist

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "live_list"
	LabelKey    = "admin/themedesign/pb_block_live_list"
	Category    = "list"
	Kind        = "content"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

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
	DefaultPageURL = "live/show"
	DefaultCard    = CardPosterH
	DefaultRatio   = "default"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// LiveItem is one live stream (mac_live_list list element; the subset the
// shared live_card partial reads).
type LiveItem struct {
	LiveID   int    `json:"live_id"`
	LiveName string `json:"live_name"`
	LivePic  string `json:"live_pic"`
	LiveSub  string `json:"live_sub"`
}

// Props is the typed component.json "props" schema for live_list.
type Props struct {
	// Num is the item count (number, default 8, min 1, max 50).
	Num int `json:"num"`
	// Paging toggles pagination (default false).
	Paging bool `json:"paging"`
	// PageURL is the pagination base route (default live/show).
	PageURL string `json:"pageurl"`
	// Cate filters by live category id (default 0; falls back to
	// live_cate_id then 0).
	Cate int `json:"cate"`
	// Card is the cover orientation (enum, default poster-h).
	Card string `json:"card"`
	// Ratio is the cover ratio token (default "default").
	Ratio string `json:"ratio"`
}

// DefaultProps returns the component.json defaults, mirroring
// fixtures/default.json (num 8, paging false) plus the remaining schema
// defaults.
func DefaultProps() Props {
	return Props{
		Num:     DefaultNum,
		PageURL: DefaultPageURL,
		Card:    DefaultCard,
		Ratio:   DefaultRatio,
	}
}

// Normalize applies the render-time default chain (`props.x|default(...)`).
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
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

// Validate performs a strict schema check. num is 1..50 and card is an enum;
// an out-of-range/unknown value is dropped by the sanitizer (a data-loss
// signal), so it is reported as an error.
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("live_list: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if !containsString(CardValues, p.Card) {
		return fmt.Errorf("live_list: card %q not in %v", p.Card, CardValues)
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
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":     {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"paging":  {Type: "boolean", Default: false, Trait: "paging"},
		"pageurl": {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
		"cate":    {Type: "number", Default: 0, Min: intPtr(0), Trait: "cate"},
		"card":    {Type: "enum", Default: DefaultCard, Values: []any{CardPosterH, CardPosterV}, Trait: "card"},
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

// Context mirrors the runtime globals the template reads.
type Context struct {
	// LiveCateID is live_cate_id (the cate fallback; 0 = unset).
	LiveCateID int
}

// resolveCateID mirrors `props.cate|default(live_cate_id|default(0))|default(0)`.
func resolveCateID(p Props, c Context) int {
	if p.Cate > 0 {
		return p.Cate
	}
	if c.LiveCateID > 0 {
		return c.LiveCateID
	}
	return 0
}

// gridNum mirrors the paging num rounding (min 60, rounded up to a multiple of
// 60 so the last grid row is never short).
func gridNum(num int, usePaging bool) int {
	if !usePaging {
		return num
	}
	if num < 60 {
		return 60
	}
	return ((num + 59) / 60) * 60
}

// FetchArgs builds the mac_live_list args (the data-source contract declared by
// component.json "data"): num (paging-rounded), cate (when > 0) and
// paging/pageurl (when paging). The SSR data-fetch side uses this; Render does
// not fetch.
func FetchArgs(p Props, c Context) map[string]any {
	usePaging := p.Paging
	args := map[string]any{"num": gridNum(p.Num, usePaging)}
	if cate := resolveCateID(p, c); cate > 0 {
		args["cate"] = cate
	}
	if usePaging {
		args["paging"] = true
		args["pageurl"] = p.PageURL
	}
	return args
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func intPtr(v int) *int { return &v }
