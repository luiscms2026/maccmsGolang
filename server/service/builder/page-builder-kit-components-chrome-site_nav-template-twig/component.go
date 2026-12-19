package sitenav

import (
	"fmt"
	"strings"
)

// Component identity, mirrored from v11
// page-builder-kit/components/chrome/site_nav/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "site_nav"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_site_nav"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// StyleMode is the component.json styleMode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PeerStyles are the component.json peer_styles (the shared type-nav-cards
// stylesheet the mobile nav cards rely on).
var PeerStyles = []string{"shared/css/type_nav_cards.css"}

// SVGIcons are the component.json assets.svg icons (search / menu / close).
var SVGIcons = []string{"icon-search.svg", "icon-menu.svg", "icon-close.svg"}

// PageTypes are the component.json context.pageTypes for site_nav.
var PageTypes = []string{"home", "list", "detail", "member", "rank", "gbook", "play", "special", "gate"}

// Requires are the component.json context.requires.
var Requires = []string{"maccms"}

// Props defaults and the max clamp bounds (component.json props.max).
const (
	// MaxDefault is the component.json props.max default.
	MaxDefault = 8
	// MaxMin / MaxMax are the component.json props.max min/max.
	MaxMin = 1
	MaxMax = 20
)

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

// Props is the typed v11 component.json "props" schema for site_nav plus the
// runtime-injected type_ids.
//
// component.json declares max / show_search / logo. type_ids is read by
// template.twig (`props.type_ids|default([])`) but is not a component.json prop:
// the scaffolder/seed injects it (see the preset-sidebar homepage seed's
// site_nav chrome block) and the props sanitizer does not carry it.
type Props struct {
	// Max is the desktop nav link count. 0 means "unset" (the template's
	// `props.max|default(8)` falls back to MaxDefault). The sanitizer bounds it
	// to [1,20]; NormalizeProps keeps an in-range value verbatim.
	Max int `json:"max,omitempty"`
	// ShowSearch toggles the search box. nil means "unset" (default true); a
	// pointer preserves an explicit false so the designer can turn the toggle
	// off (the sanitizer coerces boolean and keeps false).
	ShowSearch *bool `json:"show_search,omitempty"`
	// Logo overrides the theme-design logo (falls back to the theme-design
	// logo, then to maccms.site_logo).
	Logo string `json:"logo,omitempty"`
	// TypeIDs is the designer-bound category id selection; when empty the
	// component falls back to the theme-design navbar.type_ids.
	TypeIDs []int `json:"type_ids,omitempty"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{Max: MaxDefault, ShowSearch: boolPtr(true)}
}

// NormalizeProps applies the v11 default chain without mutating the input,
// mirroring the Twig `props.max|default(8)` / `props.show_search|default(true)`
// / `props.logo|default(”)|trim` expressions: an unset (<=0) max becomes 8, a
// nil show_search becomes true, the logo is trimmed. An explicit false
// show_search is preserved (see Props.ShowSearch).
func NormalizeProps(p Props) Props {
	out := p
	if out.Max <= 0 {
		out.Max = MaxDefault
	}
	if out.ShowSearch == nil {
		out.ShowSearch = boolPtr(true)
	}
	out.Logo = strings.TrimSpace(p.Logo)
	return out
}

// Validate performs a strict schema check on the designer-facing props,
// mirroring the drop conditions of the v11 props sanitizer: a max outside
// [1,20] (or negative) is dropped by the sanitizer (a data-loss signal), so it
// is reported as an error here rather than silently clamped. An unset (0) max
// is valid — the default chain applies it at resolve time, exactly like the
// template's `|default` chain. type_ids values must be positive integers (the
// bridge keeps only digit ids when resolving mac_type).
func (p Props) Validate() error {
	if p.Max < 0 {
		return fmt.Errorf("site_nav: max must be >= 0, got %d", p.Max)
	}
	if p.Max > 0 && (p.Max < MaxMin || p.Max > MaxMax) {
		return fmt.Errorf("site_nav: max %d out of range [%d,%d]", p.Max, MaxMin, MaxMax)
	}
	for i, id := range p.TypeIDs {
		if id <= 0 {
			return fmt.Errorf("site_nav: type_ids[%d] must be a positive integer, got %d", i, id)
		}
	}
	return nil
}

// PropSchema is one component.json props entry (only the fields the editor and
// sanitizer read: type/default/min/max/trait).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for site_nav.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"style_mode"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]any        `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
}

// Schema returns the component.json props schema (type/default/min/max/trait).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"max":         {Type: "number", Default: MaxDefault, Min: intPtr(MaxMin), Max: intPtr(MaxMax), Trait: "nav_max"},
		"show_search": {Type: "boolean", Default: true, Trait: "nav_search"},
		"logo":        {Type: "image", Default: ""},
	}
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    false,
		StyleMode:  StyleMode,
		PeerStyles: append([]string{}, PeerStyles...),
		Assets: map[string]any{
			"css": CSSAsset,
			"js":  JSAsset,
			"svg": append([]string{}, SVGIcons...),
		},
		Props: Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
