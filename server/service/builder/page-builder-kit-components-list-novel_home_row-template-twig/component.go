// Package novelhomerow is the Go rendering component for the v11
// page-builder-kit novel_home_row list block (PB57). novel_home_row renders a
// horizontal novel row (人气推荐 / 新书速递 / 完本好书): a section header (title /
// subtitle / 更多 link) and a scrollable track of nv-book cards. The per-preset
// header/by config is component-owned; the novel data (mac_art), the card URLs
// (mac_url_art_detail / mac_url_img) and the shared chapter-remarks partial are
// injected through Items and Resolvers; nil seams degrade rather than
// fabricating data. See doc.go for scope and W07 gaps.
package novelhomerow

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_home_row"
	LabelKey    = "admin/themedesign/pb_block_novel_home_row"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Preset values.
const (
	PresetHot    = "hot"
	PresetNew    = "new"
	PresetFinish = "finish"
)

// PresetValues are the allowed preset enum values.
var PresetValues = []string{PresetHot, PresetNew, PresetFinish}

// Defaults and bounds (component.json).
const (
	DefaultNum = 12
	NumMin     = 4
	NumMax     = 20
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// presetConfig mirrors the template's presets table.
type presetConfig struct {
	Title        string
	TitleLang    string
	Subtitle     string
	SubtitleLang string
	By           string
	SectionID    string
	MoreBy       string
}

var presetConfigs = map[string]presetConfig{
	PresetHot:    {Title: "人气推荐", TitleLang: "string_nv_hot_title", By: "hits", SectionID: "nv-hot", MoreBy: "hits"},
	PresetNew:    {Title: "新书速递", TitleLang: "string_nv_new_title", By: "time", SectionID: "nv-new", MoreBy: "time"},
	PresetFinish: {Title: "完本好书", TitleLang: "string_nv_finish_title", Subtitle: "一口气追到大结局", SubtitleLang: "string_nv_finish_sub", By: "score", SectionID: "nv-finish", MoreBy: "score"},
}

// Item is one novel entry (the subset the card reads).
type Item struct {
	ArtID      int    `json:"art_id"`
	ArtName    string `json:"art_name"`
	ArtPic     string `json:"art_pic"`
	ArtRemarks string `json:"art_remarks"`
	ArtAuthor  string `json:"art_author"`
	ArtClass   string `json:"art_class"`
}

// Props is the typed component.json "props" schema plus runtime overrides.
// Subtitle is a pointer so an explicit designer value (even empty) is
// distinguished from "unset" (`is defined` semantics).
type Props struct {
	Preset   string  `json:"preset"`
	Title    string  `json:"title"`
	Subtitle *string `json:"subtitle,omitempty"`
	Num      int     `json:"num"`
	// Runtime-injected overrides.
	By           string `json:"by,omitempty"`
	TitleLang    string `json:"title_lang,omitempty"`
	SubtitleLang string `json:"subtitle_lang,omitempty"`
	SectionID    string `json:"section_id,omitempty"`
}

// StrPtr returns a pointer to s, for building explicit subtitle props.
func StrPtr(s string) *string { return &s }

// DefaultProps returns the component.json defaults (preset hot, num 12).
func DefaultProps() Props {
	return Props{Preset: PresetHot, Num: DefaultNum}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Preset == "" {
		p.Preset = PresetHot
	}
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	return p
}

// Validate performs a strict schema check (preset enum, num 4..20).
func (p Props) Validate() error {
	if !containsString(PresetValues, p.Preset) {
		return fmt.Errorf("novel_home_row: preset %q not in %v", p.Preset, PresetValues)
	}
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("novel_home_row: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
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
		"preset":   {Type: "enum", Default: PresetHot, Values: toAny(PresetValues), Trait: "preset"},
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

// resolveTitle mirrors `p.title|default(cfg.title)`.
func resolveTitle(p Props, cfg presetConfig) string {
	if p.Title != "" {
		return p.Title
	}
	return cfg.Title
}

// resolveTitleLang mirrors `p.title_lang|default(cfg.title_lang)`.
func resolveTitleLang(p Props, cfg presetConfig) string {
	if p.TitleLang != "" {
		return p.TitleLang
	}
	return cfg.TitleLang
}

// resolveSubtitle mirrors `p.subtitle is defined ? p.subtitle : cfg.subtitle`.
func resolveSubtitle(p Props, cfg presetConfig) string {
	if p.Subtitle != nil {
		return *p.Subtitle
	}
	return cfg.Subtitle
}

// resolveSubtitleLang mirrors `p.subtitle_lang|default(cfg.subtitle_lang)`.
func resolveSubtitleLang(p Props, cfg presetConfig) string {
	if p.SubtitleLang != "" {
		return p.SubtitleLang
	}
	return cfg.SubtitleLang
}

// resolveBy mirrors `p.by|default(cfg.by)`.
func resolveBy(p Props, cfg presetConfig) string {
	if p.By != "" {
		return p.By
	}
	return cfg.By
}

// resolveSectionID mirrors `p.section_id|default(cfg.section_id)`.
func resolveSectionID(p Props, cfg presetConfig) string {
	if p.SectionID != "" {
		return p.SectionID
	}
	return cfg.SectionID
}

// firstClass mirrors `art_class|split(',')|first` (trimmed).
func firstClass(class string) string {
	s := strings.Split(class, ",")[0]
	return strings.TrimSpace(s)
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
