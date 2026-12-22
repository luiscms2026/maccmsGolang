// Package novelhomegrid is the Go rendering component for the v11
// page-builder-kit novel_home_grid list block (PB56). novel_home_grid renders
// the "猜你喜欢" novel grid: a section header (title, optional wordmark, subtitle)
// and a grid of nv-book cards (cover / badge / title / meta). The novel data
// (mac_art, exclude_ids-filtered) and the shared cover-empty / chapter-remarks
// partials are injected through Items and Resolvers; nil seams degrade rather
// than fabricating data. See doc.go for scope and W07 gaps.
package novelhomegrid

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_home_grid"
	LabelKey    = "admin/themedesign/pb_block_novel_home_grid"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// By values.
const (
	ByHitsMonth = "hits_month"
	ByHits      = "hits"
	ByTime      = "time"
)

// ByValues are the allowed by enum values.
var ByValues = []string{ByHitsMonth, ByHits, ByTime}

// Defaults and bounds (component.json).
const (
	DefaultTitle     = "猜你喜欢"
	DefaultSubtitle  = "为你精选好书"
	DefaultNum       = 9
	NumMin           = 4
	NumMax           = 18
	DefaultSectionID = "nv-guess"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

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
type Props struct {
	Title    string `json:"title"`
	TitleArt bool   `json:"title_art"`
	Subtitle string `json:"subtitle"`
	Num      int    `json:"num"`
	By       string `json:"by"`
	// ExcludeIDs are art ids excluded from the list (applied by the data-fetch
	// side before Items is passed in).
	ExcludeIDs []int `json:"exclude_ids,omitempty"`
	// Runtime-injected overrides.
	TitleLang    string `json:"title_lang,omitempty"`
	SubtitleLang string `json:"subtitle_lang,omitempty"`
	SectionID    string `json:"section_id,omitempty"`
}

// DefaultProps returns the component.json defaults (title 猜你喜欢, subtitle
// 为你精选好书, num 9, by hits_month).
func DefaultProps() Props {
	return Props{Title: DefaultTitle, Subtitle: DefaultSubtitle, Num: DefaultNum, By: ByHitsMonth}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Title == "" {
		p.Title = DefaultTitle
	}
	if p.Subtitle == "" {
		p.Subtitle = DefaultSubtitle
	}
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.By == "" {
		p.By = ByHitsMonth
	}
	if p.SectionID == "" {
		p.SectionID = DefaultSectionID
	}
	return p
}

// Validate performs a strict schema check (num 4..18, by enum).
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("novel_home_grid: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if p.By != "" && !containsString(ByValues, p.By) {
		return fmt.Errorf("novel_home_grid: by %q not in %v", p.By, ByValues)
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
		"title":       {Type: "string", Default: DefaultTitle, Trait: "title"},
		"title_art":   {Type: "boolean", Default: false, Trait: "title_art"},
		"subtitle":    {Type: "string", Default: DefaultSubtitle, Trait: "subtitle"},
		"num":         {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"by":          {Type: "enum", Default: ByHitsMonth, Values: toAny(ByValues), Trait: "by"},
		"exclude_ids": {Type: "array", Default: []any{}, Trait: "exclude_ids"},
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

// resolveTitleLang mirrors the template's default title_lang (vod_guess when
// the title is still the default 猜你喜欢).
func resolveTitleLang(p Props) string {
	if p.TitleLang != "" {
		return p.TitleLang
	}
	if p.Title == DefaultTitle {
		return "vod_guess"
	}
	return ""
}

// resolveSubtitleLang mirrors the default subtitle_lang (novel_home_subtitle).
func resolveSubtitleLang(p Props) string {
	if p.SubtitleLang != "" {
		return p.SubtitleLang
	}
	if p.Subtitle == DefaultSubtitle {
		return "novel_home_subtitle"
	}
	return ""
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
