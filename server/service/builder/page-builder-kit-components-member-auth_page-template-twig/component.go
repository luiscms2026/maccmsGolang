// Package authpage is the Go rendering component for the v11 page-builder-kit
// auth_page member block (PB68). auth_page renders the unified login / register
// / find-password page (a full-page layout with hero, mobile banner, language
// dropdown and three panels). The actual form bodies (auth_form +
// auth_findpass_form / auth_findpass_msg) and the i18n/lang helpers are injected
// through Resolvers; nil seams degrade rather than fabricating data. See doc.go
// for scope and W07 gaps.
package authpage

import "fmt"

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "auth_page"
	LabelKey    = "admin/themedesign/pb_block_auth_page"
	Category    = "member"
	Kind        = "member"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Panel values.
const (
	PanelLogin       = "login"
	PanelFindpass    = "findpass"
	PanelFindpassMsg = "findpass_msg"
)

// PanelValues are the panels the template actually handles (component.json enum
// lists login/findpass; findpass_msg is a runtime panel).
var PanelValues = []string{PanelLogin, PanelFindpass, PanelFindpassMsg}

// Layout values.
const (
	LayoutSplit   = "split"
	LayoutCenter  = "center"
	LayoutMinimal = "minimal"
)

// LayoutValues are the allowed layout enum values.
var LayoutValues = []string{LayoutSplit, LayoutCenter, LayoutMinimal}

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"member"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Props is the typed component.json "props" schema for auth_page. ShowHero is a
// pointer (is-defined semantics: absent → true).
type Props struct {
	Panel           string `json:"panel"`
	ExpandInvite    bool   `json:"expand_invite"`
	HeroTitle       string `json:"hero_title"`
	HeroDesc        string `json:"hero_desc"`
	HeroImage       string `json:"hero_image"`
	HeroImageMobile string `json:"hero_image_mobile"`
	ShowHero        *bool  `json:"show_hero,omitempty"`
	Layout          string `json:"layout"`
}

// BoolPtr returns a pointer to v.
func BoolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults (panel login, show_hero
// true, layout split).
func DefaultProps() Props {
	return Props{
		Panel:    PanelLogin,
		ShowHero: BoolPtr(true),
		Layout:   LayoutSplit,
	}
}

// Normalize applies the render-time default chain.
func (p Props) Normalize() Props {
	if p.Panel == "" {
		p.Panel = PanelLogin
	}
	if p.Layout == "" {
		p.Layout = LayoutSplit
	}
	return p
}

// Validate performs a strict schema check (panel enum, layout enum).
func (p Props) Validate() error {
	if !containsString(PanelValues, p.Panel) {
		return fmt.Errorf("auth_page: panel %q not in %v", p.Panel, PanelValues)
	}
	if !containsString(LayoutValues, p.Layout) {
		return fmt.Errorf("auth_page: layout %q not in %v", p.Layout, LayoutValues)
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
		"panel":             {Type: "enum", Default: PanelLogin, Values: []any{PanelLogin, PanelFindpass}, Trait: "auth_panel"},
		"expand_invite":     {Type: "boolean", Default: false, Trait: "expand_invite"},
		"hero_title":        {Type: "string", Default: "", Trait: "hero_title"},
		"hero_desc":         {Type: "string", Default: "", Trait: "hero_desc"},
		"hero_image":        {Type: "image", Default: "", Trait: "hero_image"},
		"hero_image_mobile": {Type: "image", Default: "", Trait: "hero_image_mobile"},
		"show_hero":         {Type: "boolean", Default: true, Trait: "show_hero"},
		"layout":            {Type: "enum", Default: LayoutSplit, Values: toAny(LayoutValues), Trait: "auth_layout"},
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
