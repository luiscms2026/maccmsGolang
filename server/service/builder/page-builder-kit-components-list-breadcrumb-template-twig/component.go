package breadcrumb

import "strings"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "breadcrumb"
	LabelKey    = "admin/themedesign/pb_block_breadcrumb"
	Category    = "list"
	Kind        = "nav"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Defaults (component.json props).
const (
	DefaultSep  = "›"
	DefaultAuto = true
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Item is one breadcrumb entry (props.items element). The v11 template reads
// name / url / lang / name_prefix / name_prefix_lang.
type Item struct {
	// Name is the visible text (required).
	Name string `json:"name"`
	// URL is the link target; empty renders a plain <span> instead of an <a>.
	URL string `json:"url,omitempty"`
	// Lang is the i18n key for the name (data-lang), attached only when
	// non-empty.
	Lang string `json:"lang,omitempty"`
	// NamePrefix is the optional text prefix (e.g. 搜索：).
	NamePrefix string `json:"name_prefix,omitempty"`
	// NamePrefixLang is the i18n key for the name prefix.
	NamePrefixLang string `json:"name_prefix_lang,omitempty"`
}

// Props is the typed component.json "props" schema for breadcrumb. Items is
// the runtime-injected entry list (read by the template as p.items|default([]))
// and is excluded from Schema().
type Props struct {
	// Auto enables auto-deriving items from the context when Items is empty.
	Auto bool `json:"auto"`
	// Sep is the separator token between items.
	Sep string `json:"sep"`
	// Items is the runtime entry list; empty + Auto derives from the context.
	Items []Item `json:"items,omitempty"`
}

// DefaultProps returns the component.json defaults (auto true, sep "›").
func DefaultProps() Props {
	return Props{Auto: DefaultAuto, Sep: DefaultSep}
}

// Normalize applies the render-time defaults: sep defaults to "›", auto
// defaults to true. It never mutates the input.
func (p Props) Normalize() Props {
	if p.Sep == "" {
		p.Sep = DefaultSep
	}
	return p
}

// Validate performs a strict schema check. breadcrumb has no enum/number props
// (auto is boolean, sep is a free string), so any Props is valid.
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"auto": {Type: "boolean", Default: DefaultAuto, Trait: "breadcrumb_auto"},
		"sep":  {Type: "string", Default: DefaultSep, Trait: "breadcrumb_sep"},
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

// Context mirrors the runtime values the auto-derivation reads.
type Context struct {
	// HomePath is maccms.path (the 首页 link href).
	HomePath string
	// TypeName is obj.type_name (auto item).
	TypeName string
	// VodName is obj.vod_name (auto item fallback).
	VodName string
	// WD is param.wd (auto item fallback with the 搜索： prefix).
	WD string
}

// autoItems derives the items when auto is on and the list is empty, mirroring
// the template's auto branch.
func autoItems(c Context) []Item {
	items := []Item{{Name: "首页", URL: c.HomePath, Lang: "string_home"}}
	switch {
	case strings.TrimSpace(c.TypeName) != "":
		items = append(items, Item{Name: c.TypeName})
	case strings.TrimSpace(c.VodName) != "":
		items = append(items, Item{Name: c.VodName})
	case strings.TrimSpace(c.WD) != "":
		items = append(items, Item{Name: c.WD, NamePrefix: "搜索：", NamePrefixLang: "breadcrumb_search_prefix"})
	}
	return items
}
