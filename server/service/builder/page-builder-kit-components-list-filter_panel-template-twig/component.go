// Package filterpanel is the Go rendering component for the v11
// page-builder-kit filter_panel list block (PB46). filter_panel is the unified
// list/detail filter: a preset (or a custom rows list) selects which filter
// rows render, and each row is one of six types (subtype / field / top_types /
// links / sort / custom). The dynamic option data (mac_type, mac_class,
// mac_area, mac_lang, mac_year, mac_letter, mac_top_types) and the URL/active
// helpers (mac_filter_row_url, mac_url_type, mac_url, mac_i18n_key) are runtime
// concerns injected through Resolvers; nil seams degrade to "no row" rather
// than fabricating data. See doc.go for scope and W07 gaps.
package filterpanel

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "filter_panel"
	LabelKey    = "admin/themedesign/pb_block_filter_panel"
	Category    = "list"
	Kind        = "filter"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// DefaultPreset is the component.json props.preset default.
const DefaultPreset = "vod_show"

// PresetValues are the presets the v11 template actually handles. The
// component.json enum lists only the first four (vod_show / art_show /
// manga_show / vod_type); the template also branches on map_index and
// vod_search, and the scaffold places vod_search on search pages, so those two
// are accepted here as valid runtime presets.
var PresetValues = []string{"vod_show", "art_show", "manga_show", "vod_type", "map_index", "vod_search"}

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"list"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// RowType is one filter row type (the template's render_rows dispatch).
type RowType string

const (
	RowSubtype  RowType = "subtype"
	RowField    RowType = "field"
	RowTopTypes RowType = "top_types"
	RowLinks    RowType = "links"
	RowSort     RowType = "sort"
	RowCustom   RowType = "custom"
)

// Option is one selectable chip value. Field/sort/links rows fill Value (and
// Label for links); custom rows fill Label/Href/Active/Soft/LabelLang directly.
type Option struct {
	// Value is the compare/URL value (field name, sort value, link id).
	Value string `json:"value,omitempty"`
	// Label is the visible text.
	Label string `json:"label"`
	// LabelLang is the i18n key (data-lang), emitted when non-empty.
	LabelLang string `json:"label_lang,omitempty"`
	// Soft marks a soft chip (custom).
	Soft bool `json:"soft,omitempty"`
	// Active is a precomputed active state (custom chips only).
	Active bool `json:"active,omitempty"`
	// Href is a precomputed href (custom chips only).
	Href string `json:"href,omitempty"`
}

// TypeItem is one category entry (subtype / top_types).
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// Obj mirrors the current category object fields the subtype row reads.
type Obj struct {
	TypeID  int `json:"type_id"`
	TypePID int `json:"type_pid"`
	TypeMID int `json:"type_mid"`
	MID     int `json:"mid"`
	ID      int `json:"id"`
	PID     int `json:"pid"`
}

// Row is one filter row configuration (a preset default row or a props.rows
// override element). Only the fields a row type reads need be set.
type Row struct {
	Type      RowType  `json:"type"`
	Field     string   `json:"field,omitempty"`
	Flag      string   `json:"flag,omitempty"`
	Label     string   `json:"label,omitempty"`
	LabelLang string   `json:"label_lang,omitempty"`
	Class     string   `json:"class,omitempty"`
	Default   string   `json:"default,omitempty"` // sort default value
	URLMode   string   `json:"url_mode,omitempty"`
	Route     string   `json:"route,omitempty"`
	Options   []Option `json:"options,omitempty"`  // sort/custom options, links items
	ShowAll   bool     `json:"show_all,omitempty"` // links "全部" chip
	ValueKey  string   `json:"value_key,omitempty"`
	LabelKey  string   `json:"label_key,omitempty"`
}

// Props is the typed filter_panel props. Preset and ShowLetter are the
// component.json designer props; the rest are the runtime-injected overrides
// the template reads from props (rows / advanced_rows / advanced_fields /
// more_toggle / reset_url / wrapper_class).
type Props struct {
	// Preset selects the default rows (vod_show / art_show / manga_show /
	// vod_type / map_index / vod_search). Empty falls back to vod_show.
	Preset string `json:"preset"`
	// ShowLetter appends the letter row for vod_show/art_show/manga_show.
	ShowLetter bool `json:"show_letter"`
	// Rows overrides the preset default rows (props.rows).
	Rows []Row `json:"rows,omitempty"`
	// AdvancedRows is the advanced-panel rows (props.advanced_rows).
	AdvancedRows []Row `json:"advanced_rows,omitempty"`
	// AdvancedFields is the advanced badge fields (props.advanced_fields).
	AdvancedFields []string `json:"advanced_fields,omitempty"`
	// MoreToggle enables the advanced toggle (props.more_toggle).
	MoreToggle bool `json:"more_toggle,omitempty"`
	// ResetURL is the 清除筛选 link (props.reset_url); empty + map_index uses
	// the MapIndexResetURL resolver.
	ResetURL string `json:"reset_url,omitempty"`
	// WrapperClass is the extra wrapper class (props.wrapper_class).
	WrapperClass string `json:"wrapper_class,omitempty"`
}

// DefaultProps returns the component.json defaults (preset vod_show,
// show_letter false).
func DefaultProps() Props {
	return Props{Preset: DefaultPreset}
}

// Normalize applies the render-time default: an empty preset falls back to
// vod_show, mirroring `p.preset|default(”)` chain (unknown → empty rows).
func (p Props) Normalize() Props {
	if p.Preset == "" {
		p.Preset = DefaultPreset
	}
	return p
}

// Validate performs a strict schema check. preset is an enum; an unknown value
// is dropped by the sanitizer (a data-loss signal), so it is reported as an
// error rather than silently coerced. show_letter is boolean (always valid).
func (p Props) Validate() error {
	if !containsString(PresetValues, p.Preset) {
		return fmt.Errorf("filter_panel: preset %q not in %v", p.Preset, PresetValues)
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
		"preset":      {Type: "enum", Default: DefaultPreset, Values: toAny(PresetValues), Trait: "filter_preset"},
		"show_letter": {Type: "boolean", Default: false, Trait: "filter_show_letter"},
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
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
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

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}
