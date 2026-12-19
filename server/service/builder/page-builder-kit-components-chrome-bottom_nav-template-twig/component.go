package bottomnav

import (
	"fmt"
	"regexp"
	"strings"
)

// Component identity, mirrored from v11
// page-builder-kit/components/chrome/bottom_nav/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "bottom_nav"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_bottom_nav"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// StyleMode is the style mode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// PageTypes are the component.json context.pageTypes for bottom_nav.
var PageTypes = []string{"home", "list", "detail", "play", "member", "rank", "gbook"}

// Requires are the component.json context.requires.
var Requires = []string{"maccms"}

// Item is one bottom-nav entry, mirroring component.json props.items[] and the
// fields the template reads (id/label/href/icon/lang).
type Item struct {
	// ID is the semantic entry id (home/video/vod/catalog/novel/art/manga/
	// discover/me) or a custom id. The template maps an empty id to "custom".
	ID string `json:"id"`
	// Label is the visible text; "" falls back to the id's default Chinese
	// label (or 菜单 when the id has no known default).
	Label string `json:"label"`
	// Href is the explicit target; "" or "/" means "use the id's default
	// route" (template.twig lines 79-96).
	Href string `json:"href"`
	// Icon is the icon name; "" means "derive from the id" and a name outside
	// the allowed set is coerced to "home".
	Icon string `json:"icon"`
	// Lang is an explicit i18n key override. The v11 props sanitizer
	// (sanitizeBottomNavItems) emits only id/label/href/icon, so it is empty
	// in sanitized payloads; the template still reads item.lang, so it is
	// preserved here for fidelity.
	Lang string `json:"lang,omitempty"`
}

// Props is the typed bottom_nav props (component.json "props").
type Props struct {
	Items []Item `json:"items"`
}

// DefaultItems mirrors v11 component.json props.items.default and
// PageBuilderFooterNormalizer::DEFAULT_BOTTOM_NAV_ITEMS. A fresh slice is
// returned on every call so callers cannot mutate the kit default.
func DefaultItems() []Item {
	return []Item{
		{ID: "home", Label: "首页", Href: "", Icon: "home"},
		{ID: "video", Label: "视频", Href: "", Icon: "video"},
		{ID: "novel", Label: "小说", Href: "", Icon: "book"},
		{ID: "manga", Label: "漫画", Href: "", Icon: "manga"},
		{ID: "me", Label: "会员", Href: "", Icon: "user"},
	}
}

// DefaultProps returns the component props defaults.
func DefaultProps() Props { return Props{Items: DefaultItems()} }

// PropSchema is one component.json props entry. Defaults are handled by
// DefaultProps, not by the schema (same split as the pagebuilder sanitizer).
type PropSchema struct {
	Type   string   `json:"type"`
	Min    *int     `json:"min,omitempty"`
	Max    *int     `json:"max,omitempty"`
	Values []string `json:"values,omitempty"`
	Trait  string   `json:"trait,omitempty"`
}

// Schema returns the props schema. bottom_nav declares exactly one prop:
// items (array, trait bottom_nav_items).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"items": {Type: "array", Trait: "bottom_nav_items"},
	}
}

// allowedIcons mirrors v11 sanitizeBottomNavItems' icon whitelist
// (['home','video','book','manga','user','grid','compass']) and the template's
// allowed_icons set.
var allowedIcons = map[string]struct{}{
	"home": {}, "video": {}, "book": {}, "manga": {}, "user": {}, "grid": {}, "compass": {},
}

// itemIDPattern mirrors the sanitizer's id whitelist /^[a-z0-9_-]+$/i. The
// (?i) flag is required: v11 accepts mixed-case ids such as "Home", "A1" or
// "FOO_bar" (PageBuilderPropsSanitizer.php:167), and those must pass Validate.
var itemIDPattern = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

// trim mirrors v11's Twig `|trim` filter, which delegates to PHP trim()'s
// default character list (" \t\n\r\0\x0B"). Go's strings.TrimSpace additionally
// strips Unicode whitespace (e.g. U+3000 full-width space), which would differ
// from v11 for non-ASCII designer labels/ids.
func trim(s string) string {
	return strings.Trim(s, " \t\n\r\x00\x0B")
}

// Validate performs a strict schema check. It mirrors the drop conditions of
// v11 PageBuilderPropsSanitizer::sanitizeBottomNavItems: a row whose id is
// empty or outside [a-z0-9_-] is dropped by the sanitizer (a data-loss signal),
// so it is reported as an error here rather than silently rendered. The
// sanitizer also coerces an unknown icon to "home" and caps the list at six
// rows (both silent rewrites), which Validate flags too. Label/href length
// filters (label ≤20, href ≤2048) are enforced by the sanitizer, not here.
//
// Note this is deliberately stricter than Render: the v11 template maps an
// empty id to "custom" and coerces a bad icon to "home" (Render reproduces
// that), while the props sanitizer — the real designer-input boundary — drops
// the row instead. Validate models the sanitizer boundary.
func (p Props) Validate() error {
	if len(p.Items) > 6 {
		return fmt.Errorf("bottom_nav: at most 6 items allowed, got %d", len(p.Items))
	}
	for i, it := range p.Items {
		id := trim(it.ID)
		if id == "" {
			return fmt.Errorf("bottom_nav: items[%d].id is empty", i)
		}
		if !itemIDPattern.MatchString(id) {
			return fmt.Errorf("bottom_nav: items[%d].id %q must match [a-z0-9_-] (case-insensitive)", i, id)
		}
		if icon := trim(it.Icon); icon != "" {
			if _, ok := allowedIcons[icon]; !ok {
				return fmt.Errorf("bottom_nav: items[%d].icon %q not in allowed set", i, icon)
			}
		}
	}
	return nil
}

// Meta is the component.json-equivalent definition. Its JSON shape matches
// v11 component.json field-for-field (palette / styleMode / context.pageTypes /
// context.requires included), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"styleMode"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    MetaContext           `json:"context"`
}

// MetaContext mirrors component.json context.
type MetaContext struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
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
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: MetaContext{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
