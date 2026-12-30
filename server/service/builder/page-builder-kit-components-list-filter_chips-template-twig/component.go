// Package filterchips is the Go rendering component for the v11
// page-builder-kit filter_chips list block (PB45). filter_chips is a thin
// peer of filter_panel: its v11 template delegates to filter_panel with a
// forced preset "vod_type", which renders a single "subtype" row (the
// sub-category chips strip) with the flag carried from props.flag
// (show | type, default show). The subtype data (mac_type), chip URLs
// (mac_url_type / mac_url) and active-state (obj + param) are runtime
// concerns injected through Resolvers; nil seams degrade to no output rather
// than fabricating data. The i18n of the fixed label is guarded by LangKnown.
package filterchips

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "filter_chips"
	LabelKey    = "admin/themedesign/pb_block_filter_chips"
	Category    = "list"
	Kind        = "filter"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// DefaultFlag is the component.json props.flag default.
const DefaultFlag = "show"

// FlagValues are the component.json props.flag enum values.
var FlagValues = []string{"show", "type"}

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// PeerStyles mirror component.json peer_styles (filter_chips delegates to
// filter_panel's stylesheet).
var PeerStyles = []string{"filter_panel/style.css"}

// TypeItem is one subtype entry from mac_type(...).list.
type TypeItem struct {
	// TypeID is t.type_id.
	TypeID int `json:"type_id"`
	// TypeName is t.type_name (the visible chip label).
	TypeName string `json:"type_name"`
}

// Props is the typed component.json "props" schema for filter_chips.
type Props struct {
	// Flag is the route flag carried into the subtype row (show | type).
	Flag string `json:"flag"`
}

// DefaultProps returns the component.json props default (flag show).
func DefaultProps() Props {
	return Props{Flag: DefaultFlag}
}

// Normalize applies the render-time default: an empty flag falls back to
// "show", mirroring `props.flag|default('show')`.
func (p Props) Normalize() Props {
	if p.Flag == "" {
		p.Flag = DefaultFlag
	}
	return p
}

// Validate performs a strict schema check. flag is an enum (show | type): an
// unknown value is dropped by the sanitizer (a data-loss signal), so it is
// reported as an error rather than silently coerced.
func (p Props) Validate() error {
	if !containsString(FlagValues, p.Flag) {
		return fmt.Errorf("filter_chips: flag %q not in %v", p.Flag, FlagValues)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
	Values  []any  `json:"values,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"flag": {Type: "enum", Default: DefaultFlag, Values: []any{"show", "type"}, Trait: "filter_flag"},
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
		StyleMode:  "peer_only",
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Resolvers carry the runtime data and URL/active-state helpers the subtype
// row delegates to. Every function is optional; a nil seam degrades to a safe
// empty/neutral value (see Render), never fabricating data.
type Resolvers struct {
	// Types returns mac_type({...}).list (the subtype list). nil or an empty
	// result yields no output (mirrors `{% if types %}`).
	Types func() []TypeItem
	// TypeURL returns mac_url_type(t, flag) for a subtype chip.
	TypeURL func(t TypeItem, flag string) string
	// AllURL returns the "全部" chip href (mac_url or mac_url_type parent).
	AllURL func() string
	// AllActive reports whether the "全部" chip is the active state (no
	// subtype selected and no field filter). nil means active (no selection).
	AllActive func() bool
	// TypeActive reports whether t is the active subtype chip. nil means
	// never active.
	TypeActive func(t TypeItem) bool
	// Soft reports whether t renders as a "soft" chip (name contains 未分类).
	// nil means `strings.Contains(t.TypeName, "未分类")`.
	Soft func(t TypeItem) bool
	// LangKnown mirrors mac_i18n_key(text, key): the label data-lang is
	// emitted only when it returns true. nil means "no i18n dictionary" (no
	// data-lang on the label).
	LangKnown func(text, key string) bool
}

// Config is the full render input for filter_chips: designer props plus the
// runtime resolvers.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults (props flag show, nil resolvers).
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
