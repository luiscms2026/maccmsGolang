package roledetail

import (
	"fmt"
)

// Component identity, mirrored from v11
// page-builder-kit/components/detail/role_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "role_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_role_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Props defaults and the num bounds (component.json props).
const (
	// DefaultNum is the component.json props.num default and the template's
	// `p.num|default(12)` fallback.
	DefaultNum = 12
	// NumMin / NumMax are the component.json props.num min/max.
	NumMin = 4
	NumMax = 48
	// VodTitleFallback is the v11 template's `p.vod_title|default('相关推荐')`
	// fallback. The component.json default for vod_title is "" (empty) — the
	// displayed heading comes from the template fallback, not the JSON default.
	VodTitleFallback = "相关推荐"
	// DefaultVodTitleLang is the component.json props.vod_title_lang default
	// and the template's `p.vod_title_lang|default('string_xgtj')` fallback.
	DefaultVodTitleLang = "string_xgtj"
)

// DefaultPath is the maccms.path breadcrumb home href when Config.Path is empty.
const DefaultPath = "/"

// DefaultRoleIndexURL is the mac_url('role/index') value (v11 V10UrlBuilder
// FIXED map: 'role/index' => '/role').
const DefaultRoleIndexURL = "/role"

// PeerStyles are the component.json peer_styles (shared entity-detail CSS).
var PeerStyles = []string{"shared/css/entity_detail.css"}

// PageTypes are the component.json context.pageTypes for role_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires (empty for role_detail).
var Requires = []string{}

func intPtr(v int) *int { return &v }

// Props is the typed v11 component.json "props" schema for role_detail.
type Props struct {
	// ShowIntro toggles the role intro panel (component.json show_intro,
	// default true). It is a plain bool already defaulted to true by
	// DefaultProps; callers start from DefaultProps and override, so an
	// explicit false is preserved (the v11 `p.show_intro is defined ? …
	// : true` semantics, where the sanitizer always materialises the default).
	ShowIntro bool `json:"show_intro"`
	// Num is the related-vod count (component.json num, default 12, min 4,
	// max 48). Zero or negative falls back to the default at render time.
	Num int `json:"num"`
	// VodTitle is the related-vod panel heading. The component.json default is
	// "" (empty); the v11 template renders "相关推荐" when it is empty.
	VodTitle string `json:"vod_title"`
	// VodTitleLang is the i18n key for the panel heading (default
	// "string_xgtj").
	VodTitleLang string `json:"vod_title_lang"`
}

// DefaultProps returns the v11 component.json default props (vod_title is "" —
// the template supplies "相关推荐" at render time via NormalizeProps).
func DefaultProps() Props {
	return Props{
		ShowIntro:    true,
		Num:          DefaultNum,
		VodTitle:     "",
		VodTitleLang: DefaultVodTitleLang,
	}
}

// NormalizeProps applies the v11 default chain without mutating the input,
// mirroring the Twig `{% set %}` expressions:
//
//	num            = p.num|default(12)                 (0/empty -> 12)
//	vod_title      = p.vod_title|default('相关推荐')     (empty -> 相关推荐)
//	vod_title_lang = p.vod_title_lang|default('string_xgtj')
//
// The values are not trimmed: Twig `|default` only replaces an exactly-empty
// value, so a whitespace-only title is kept verbatim. Num is not clamped to
// [NumMin,NumMax] here — the min/max are designer-side schema constraints
// (Validate), while the template passes the value through to mac_vod.
func NormalizeProps(p Props) Props {
	out := p
	if out.Num <= 0 {
		out.Num = DefaultNum
	}
	if out.VodTitle == "" {
		out.VodTitle = VodTitleFallback
	}
	if out.VodTitleLang == "" {
		out.VodTitleLang = DefaultVodTitleLang
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props. Num
// must lie in [NumMin,NumMax] (component.json min/max); the boolean and string
// fields carry no schema constraints. The render-time counterpart that coerces
// instead of rejecting is NormalizeProps.
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("props.num: %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	return nil
}

// PropSchema is one component.json props entry (the fields the designer and
// sanitizer read). Defaults live in DefaultProps, not in the schema — the same
// split as v11 (component.json props.default vs the scaffold/template chain).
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

// Meta mirrors the v11 component.json for role_detail.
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

// Schema returns the component.json props schema as data.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_intro":     {Type: "boolean", Default: true, Trait: "show_intro"},
		"num":            {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"vod_title":      {Type: "string", Default: "", Trait: "title"},
		"vod_title_lang": {Type: "string", Default: DefaultVodTitleLang, Trait: "title_lang"},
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
		PeerStyles: append([]string{}, PeerStyles...),
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
