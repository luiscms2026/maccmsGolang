// Package ranklist is the Go rendering component for the v11 page-builder-kit
// rank_list rank block (PB106). rank_list renders a ranked content list (top
// cover cards for vod/manga, text-only rows for art) plus an optional "点赞最多"
// fill grid. The ranked data (mac_vod / mac_art / mac_manga), the card URLs and
// the cover/remarks helpers are injected through Items and Resolvers; nil seams
// degrade rather than fabricating data. See doc.go for scope and W07 gaps.
package ranklist

import (
	"fmt"
	"io"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "rank_list"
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
	PeriodAll   = "all"
)

// PeriodValues are the allowed period enum values.
var PeriodValues = []string{PeriodDay, PeriodWeek, PeriodMonth, PeriodAll}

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
	DefaultNum     = 5
	NumMin         = 1
	NumMax         = 50
	DefaultFillNum = 12
	FillNumMax     = 24
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail", "rank"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one already-resolved rank entry (the mid-specific fields flattened).
type Item struct {
	// Name is the content title (vod_name / art_name / manga_name).
	Name string `json:"name"`
	// Pic is the cover URL value (mac_url_img applied at render).
	Pic string `json:"pic"`
	// Href is the resolved detail/click URL.
	Href string `json:"href"`
	// Remarks is the status text (vod_remarks / manga_remarks; empty for art).
	Remarks string `json:"remarks"`
	// Meta are the resolved meta strings (joined with " · ").
	Meta []string `json:"meta"`
	// TypeID is the category id (mac_type_cover for vod/manga).
	TypeID int `json:"type_id"`
}

// TypeCover is one mac_type_cover result.
type TypeCover struct {
	Orient string `json:"orient"` // "h" | "v"
	W      int    `json:"w"`
	H      int    `json:"h"`
}

// Props is the typed component.json "props" schema for rank_list plus runtime
// overrides (hide_title / title_lang / type_name).
type Props struct {
	Title   string `json:"title"`
	Type    any    `json:"type,omitempty"`
	Num     int    `json:"num"`
	Period  string `json:"period"`
	Fill    bool   `json:"fill"`
	FillNum int    `json:"fill_num"`
	Mid     int    `json:"mid"`
	// Runtime-injected overrides.
	HideTitle bool   `json:"hide_title,omitempty"`
	TitleLang string `json:"title_lang,omitempty"`
	TypeName  string `json:"type_name,omitempty"`
}

// DefaultProps returns the component.json defaults (num 5, period week, mid 1,
// fill_num 12).
func DefaultProps() Props {
	return Props{Num: DefaultNum, Period: PeriodWeek, FillNum: DefaultFillNum, Mid: MidVod}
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
	if p.FillNum == 0 {
		p.FillNum = DefaultFillNum
	}
	return p
}

// Validate performs a strict schema check (num 1..50, fill_num 0..24, period
// enum, mid enum).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("rank_list: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.FillNum < 0 || p.FillNum > FillNumMax {
		return fmt.Errorf("rank_list: fill_num %d out of range [0,%d]", p.FillNum, FillNumMax)
	}
	if p.Period != "" && !containsString(PeriodValues, p.Period) {
		return fmt.Errorf("rank_list: period %q not in %v", p.Period, PeriodValues)
	}
	if p.Mid != 0 && !containsInt(MidValues, p.Mid) {
		return fmt.Errorf("rank_list: mid %d not in %v", p.Mid, MidValues)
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
		"title":    {Type: "string", Default: "", Trait: "title"},
		"type":     {Type: "category", Mid: 1, Default: 0, Trait: "category"},
		"num":      {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"period":   {Type: "enum", Default: PeriodWeek, Values: toAny(PeriodValues), Trait: "period"},
		"fill":     {Type: "boolean", Default: false, Trait: "rank_fill"},
		"fill_num": {Type: "number", Default: DefaultFillNum, Min: intPtr(0), Max: intPtr(FillNumMax), Trait: "rank_fill_num"},
		"mid":      {Type: "enum", Default: MidVod, Values: []any{MidVod, MidArt, MidManga}},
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
	// PathTpl is maccms.path_tpl (the fallback empty-state svg base).
	PathTpl string
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// ImgURL mirrors mac_url_img.
	ImgURL func(pic string) string
	// TypeCover mirrors mac_type_cover(type_id).
	TypeCover func(typeID int) *TypeCover
	// ChapterRemarks renders the shared chapter_remarks partial (manga).
	ChapterRemarks func(w io.Writer, remarks string) error
	// EpisodeRemarks renders the shared episode_remarks partial (vod).
	EpisodeRemarks func(w io.Writer, remarks string) error
}

// Config is the full render input for rank_list.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	FillItems []Item     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// resolveBy mirrors the period → sort-key chain.
func resolveBy(period string) string {
	switch period {
	case PeriodMonth:
		return "hits_month"
	case PeriodDay:
		return "hits_day"
	default:
		return "hits_week"
	}
}

// resolveTitle mirrors the title default chain + type-name override.
func resolveTitle(p Props, typeID int) (title, lang string) {
	if p.Title != "" {
		return p.Title, p.TitleLang
	}
	switch p.Period {
	case PeriodMonth:
		title, lang = "本月排行", "pb_rank_month"
	case PeriodDay:
		title, lang = "今日排行", "pb_rank_today"
	default:
		title, lang = "本周排行", "string_sec_rank"
	}
	if typeID > 0 && p.TypeName != "" {
		title, lang = p.TypeName, ""
	}
	return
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
