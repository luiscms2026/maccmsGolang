// Package rankperiodboard is the Go rendering component for the v11
// page-builder-kit rank_period_board rank block (PB107). rank_period_board
// renders a day/week/month tab switcher plus three rank_list panels (one per
// period). The rank_list panels are delegated to the rank_list component (PB106)
// through a resolver; the tab labels and the rank base URL are component-owned
// (the URL is resolved via mac_url). See doc.go for scope and W07 gaps.
package rankperiodboard

import (
	"fmt"
	"io"
	"strconv"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "rank_period_board"
	LabelKey    = "admin/themedesign/pb_block_rank_panel"
	Category    = "rank"
	Kind        = "rank"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Period values.
const (
	PeriodDay   = "day"
	PeriodWeek  = "week"
	PeriodMonth = "month"
)

// PeriodValues are the allowed period enum values (order day/week/month).
var PeriodValues = []string{PeriodDay, PeriodWeek, PeriodMonth}

// Mid values.
const (
	MidVod   = 1
	MidArt   = 2
	MidManga = 12
)

// MidValues are the allowed mid enum values.
var MidValues = []int{MidVod, MidArt, MidManga}

// Defaults and bounds (component.json).
const (
	DefaultNum = 20
	NumMin     = 1
	NumMax     = 50
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"rank"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// PeerStyles are the component.json peer_styles.
var PeerStyles = []string{"rank_list/style.css"}

// periodLabel / periodLang mirror the template's static tables.
var periodLabel = map[string]string{PeriodDay: "日榜", PeriodWeek: "周榜", PeriodMonth: "月榜"}
var periodLang = map[string]string{PeriodDay: "string_ribang", PeriodWeek: "string_zhoub", PeriodMonth: "string_yueb"}

// Props is the typed component.json "props" schema for rank_period_board.
type Props struct {
	Title     string `json:"title"`
	Type      any    `json:"type,omitempty"`
	Num       int    `json:"num"`
	Period    string `json:"period"`
	Mid       int    `json:"mid"`
	HideTitle bool   `json:"hide_title"`
}

// DefaultProps returns the component.json defaults (num 20, period week, mid 1).
func DefaultProps() Props {
	return Props{Num: DefaultNum, Period: PeriodWeek, Mid: MidVod}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.Period == "" {
		p.Period = PeriodWeek
	}
	if p.Mid == 0 {
		p.Mid = MidVod
	}
	return p
}

// Validate performs a strict schema check (num 1..50, period enum, mid enum).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("rank_period_board: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.Period != "" && !containsString(PeriodValues, p.Period) {
		return fmt.Errorf("rank_period_board: period %q not in %v", p.Period, PeriodValues)
	}
	if p.Mid != 0 && !containsInt(MidValues, p.Mid) {
		return fmt.Errorf("rank_period_board: mid %d not in %v", p.Mid, MidValues)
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
		"title":      {Type: "string", Default: "", Trait: "title"},
		"type":       {Type: "category", Mid: 1, Default: 0, Trait: "category"},
		"num":        {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"period":     {Type: "enum", Default: PeriodWeek, Values: toAny(PeriodValues), Trait: "period"},
		"mid":        {Type: "enum", Default: MidVod, Values: []any{MidVod, MidArt, MidManga}},
		"hide_title": {Type: "boolean", Default: false},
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
		StyleMode:  "component",
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// URL mirrors mac_url(action) for the rank base URL.
	URL func(action string) string
	// RankList renders the rank_list component for one period panel.
	RankList func(w io.Writer, num int, typeID int, mid int, period string) error
}

// Config is the full render input for rank_period_board.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// clampPeriod mirrors the template's period clamp (unknown → week).
func clampPeriod(period string) string {
	if containsString(PeriodValues, period) {
		return period
	}
	return PeriodWeek
}

// intOf mirrors the PHP (int) cast on the type prop.
func intOf(raw any) int {
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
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

func containsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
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
