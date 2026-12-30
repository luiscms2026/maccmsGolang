// Package mangahomerow is the Go rendering component for the v11
// page-builder-kit manga_home_row list block (PB51). manga_home_row renders a
// horizontal manga content row: a section header (title / subtitle / 更多 link)
// and a scrollable track of mc-poster cards (cover, name, meta). The per-by
// header/meta config is component-owned; the manga data (mac_manga), the card
// URLs (mac_url_manga_detail / mac_url_img), the 更多 href (mac_top_types →
// mac_url_type) and the shared serial-tip / chapter-remarks partials are
// injected through Items and Resolvers; nil seams degrade rather than
// fabricating data. See doc.go for scope and W07 gaps.
package mangahomerow

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "manga_home_row"
	LabelKey    = "admin/themedesign/pb_block_manga_home_row"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// By values.
const (
	ByHits      = "hits"
	ByHitsWeek  = "hits_week"
	ByHitsMonth = "hits_month"
	ByTime      = "time"
)

// ByValues are the allowed by enum values.
var ByValues = []string{ByHits, ByHitsWeek, ByHitsMonth, ByTime}

// Defaults and bounds (component.json).
const (
	DefaultNum     = 10
	NumMin         = 4
	NumMax         = 20
	DefaultMoreURL = "manga/show"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// legacyPresetBy mirrors the template's legacy_preset_by map.
var legacyPresetBy = map[string]string{"hot": ByHits, "buzz": ByHitsWeek, "score": ByTime}

// byConfig mirrors the template's by_cfg table.
type byConfig struct {
	Title        string
	TitleLang    string
	Subtitle     string
	SubtitleLang string
	Meta         string // "class" | "hot" | "recent"
	ShowTip      bool
	MoreBy       string
}

var byConfigs = map[string]byConfig{
	ByHits:      {Title: "人气热门", TitleLang: "string_mc_hits_title", Meta: "class", ShowTip: true, MoreBy: ByHits},
	ByHitsWeek:  {Title: "全网热议", TitleLang: "string_mc_hits_week_title", Subtitle: "恭喜你发现宝藏", SubtitleLang: "string_mc_hits_week_sub", Meta: "hot", MoreBy: ByHitsWeek},
	ByHitsMonth: {Title: "月榜热门", TitleLang: "string_mc_hits_month_title", Meta: "class", MoreBy: ByHitsMonth},
	ByTime:      {Title: "最近更新", TitleLang: "string_zuijingx", Subtitle: "追更不间断", SubtitleLang: "ui_87946773bd", Meta: "recent", MoreBy: ByTime},
}

// MangaItem is one manga entry (mac_manga list element; the subset the card
// reads).
type MangaItem struct {
	MangaID       int     `json:"manga_id"`
	MangaName     string  `json:"manga_name"`
	MangaPic      string  `json:"manga_pic"`
	MangaClass    string  `json:"manga_class"`
	MangaHits     int     `json:"manga_hits"`
	MangaHitsWeek int     `json:"manga_hits_week"`
	MangaScore    float64 `json:"manga_score"`
	MangaRemarks  string  `json:"manga_remarks"`
}

// Props is the typed component.json "props" schema for manga_home_row plus the
// runtime-injected overrides (preset / title_lang / subtitle_lang / more_url /
// section_id). Subtitle is a pointer so an explicit designer value (even empty)
// is distinguished from "unset": the v11 template uses `p.subtitle is defined ?
// p.subtitle : cfg.subtitle`.
type Props struct {
	// By is the sort key (enum, default hits).
	By string `json:"by"`
	// Title is the section title; empty falls back to the by-config default.
	Title string `json:"title"`
	// Subtitle is the section subtitle; nil means unset (by-config default).
	Subtitle *string `json:"subtitle,omitempty"`
	// Num is the item count (number, default 10, min 4, max 20).
	Num int `json:"num"`
	// Preset is the legacy preset (hot/buzz/score), mapped when By is empty.
	Preset string `json:"preset,omitempty"`
	// TitleLang / SubtitleLang are the runtime i18n keys.
	TitleLang    string `json:"title_lang,omitempty"`
	SubtitleLang string `json:"subtitle_lang,omitempty"`
	// MoreURL is the fallback 更多 route (default manga/show).
	MoreURL string `json:"more_url,omitempty"`
	// SectionID is the section id (default "mc-" + row_mod).
	SectionID string `json:"section_id,omitempty"`
}

// DefaultProps returns the component.json defaults (by hits, num 10), mirroring
// fixtures/default.json.
func DefaultProps() Props {
	return Props{By: ByHits, Num: DefaultNum, MoreURL: DefaultMoreURL}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.MoreURL == "" {
		p.MoreURL = DefaultMoreURL
	}
	return p
}

// Validate performs a strict schema check. by is an enum and num is 4..20; an
// out-of-range/unknown value is dropped by the sanitizer, so it is reported as
// an error.
func (p Props) Validate() error {
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("manga_home_row: by %q not in %v", p.By, ByValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("manga_home_row: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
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
		"by":       {Type: "enum", Default: ByHits, Values: toAny(ByValues), Trait: "by"},
		"title":    {Type: "string", Default: "", Trait: "title"},
		"subtitle": {Type: "string", Default: "", Trait: "subtitle"},
		"num":      {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID            string                `json:"id"`
	LabelKey      string                `json:"label_key"`
	Category      string                `json:"category"`
	Kind          string                `json:"kind"`
	Palette       bool                  `json:"palette"`
	PaletteInject bool                  `json:"palette_inject"`
	PeerStyles    []string              `json:"peer_styles"`
	Assets        map[string]string     `json:"assets"`
	Props         map[string]PropSchema `json:"props"`
	Context       ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:            ComponentID,
		LabelKey:      LabelKey,
		Category:      Category,
		Kind:          Kind,
		Palette:       false,
		PaletteInject: true,
		PeerStyles:    []string{},
		Assets:        map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:         Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// resolveBy mirrors `p.by|default(legacy_preset_by[p.preset]|default('hits'))`.
func resolveBy(p Props) string {
	if p.By != "" {
		return p.By
	}
	if legacy, ok := legacyPresetBy[p.Preset]; ok {
		return legacy
	}
	return ByHits
}

// rowMod mirrors `by|replace({'_': '-'})`.
func rowMod(by string) string {
	return strings.ReplaceAll(by, "_", "-")
}

// resolveSectionID mirrors `p.section_id|default('mc-' ~ row_mod)`.
func resolveSectionID(p Props, by string) string {
	if p.SectionID != "" {
		return p.SectionID
	}
	return "mc-" + rowMod(by)
}

// resolveTitle resolves the title chain (props.title → by-config title).
func resolveTitle(p Props, cfg byConfig) string {
	if p.Title != "" {
		return p.Title
	}
	return cfg.Title
}

// resolveTitleLang resolves the title_lang chain.
func resolveTitleLang(p Props, cfg byConfig) string {
	if p.TitleLang != "" {
		return p.TitleLang
	}
	return cfg.TitleLang
}

// resolveSubtitle mirrors `p.subtitle is defined ? p.subtitle : cfg.subtitle`.
func resolveSubtitle(p Props, cfg byConfig) string {
	if p.Subtitle != nil {
		return *p.Subtitle
	}
	return cfg.Subtitle
}

// resolveSubtitleLang resolves the subtitle_lang chain.
func resolveSubtitleLang(p Props, cfg byConfig) string {
	if p.SubtitleLang != "" {
		return p.SubtitleLang
	}
	return cfg.SubtitleLang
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

// StrPtr returns a pointer to s, for building explicit subtitle props.
func StrPtr(s string) *string { return &s }
