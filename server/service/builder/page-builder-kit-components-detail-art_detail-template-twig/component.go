package artdetailtemplate

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/detail/art_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "art_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_art_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// SourcePath is the v11 template path.
	SourcePath = "page-builder-kit/components/detail/art_detail/template.twig"
)

// card enum values (component.json props.card.values).
const (
	CardPosterH = "poster-h"
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values, in declaration order.
var CardValues = []string{CardPosterH, CardPosterV}

// Cover ratio tokens for the template's `p.ratio|default(...)` chain.
const (
	// RatioJSONDefault is the component.json props.ratio default ("default"):
	// the designer picker's "follow theme" value. It is NOT the render-time
	// cover fallback (see CoverRatioFallback).
	RatioJSONDefault = "default"
	// CoverRatioFallback is the v11 template's `p.ratio|default('3-4')` fallback
	// used when the block carries no ratio key at all (a fresh art_detail block
	// only materialises show_toc/show_intro, so the book cover defaults to the
	// vertical 3-4 frame).
	CoverRatioFallback = "3-4"
)

// PageTypes are the component.json context.pageTypes for art_detail: the block
// renders only on the article detail page.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for art_detail).
var PeerStyles = []string{}

func boolPtr(v bool) *bool { return &v }

// Props is the typed render input for art_detail. The three booleans are
// pointers so an explicit false is distinguished from "unset": the v11 template
// uses `p.show_toc is defined ? p.show_toc : true` (not `|default`) for
// show_toc / show_intro / show_cover, so a designer can turn a section off
// while the absent key falls back to true. Card and Ratio are plain strings:
// empty means "unset", and the template's `p.card|default('poster-v')` /
// `p.ratio|default('3-4')` chain supplies the cover frame at render time.
type Props struct {
	// ShowToc toggles the chapter TOC panel; nil means unset (default true).
	ShowToc *bool `json:"show_toc,omitempty"`
	// ShowIntro toggles the 剧情介绍 intro panel; nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
	// Card is the cover frame "poster-h" | "poster-v"; empty means unset
	// (default poster-v). An unknown non-empty value is coerced to poster-h by
	// the pb_cover_classes macro at render time (Validate rejects it).
	Card string `json:"card,omitempty"`
	// Ratio is the cover-ratio token; empty means unset (default "3-4" at
	// render time, NOT the component.json "default").
	Ratio string `json:"ratio,omitempty"`
	// ShowCover toggles the poster/backdrop cover; nil means unset (default
	// true). It is read by template.twig (`p.show_cover is defined ? … : true`)
	// but is NOT declared in component.json, so it is excluded from Schema().
	ShowCover *bool `json:"show_cover,omitempty"`
}

// DefaultProps returns the render-time defaults: the three bool toggles on and
// the cover frame poster-v / 3-4 (the template's own `|default` chain). Note
// that component.json declares ratio default "default" for the designer picker;
// Schema() reports that verbatim while DefaultProps follows the runtime chain.
func DefaultProps() Props {
	return Props{
		ShowToc:   boolPtr(true),
		ShowIntro: boolPtr(true),
		Card:      CardPosterV,
		Ratio:     CoverRatioFallback,
		ShowCover: boolPtr(true),
	}
}

// Validate performs a strict schema check on the designer-facing props: card
// must be empty (unset) or one of poster-h/poster-v. The boolean and ratio
// fields carry no schema constraint here (ratio is a free-form cover token).
// This is the strict counterpart to the render-time coercion: Render never
// calls Validate, so an unknown card value is silently coerced to poster-h by
// the pb_cover_classes macro, mirroring v11.
func (p Props) Validate() error {
	if p.Card != "" && p.Card != CardPosterH && p.Card != CardPosterV {
		return fmt.Errorf("props.card: %q not in [%s, %s]", p.Card, CardPosterH, CardPosterV)
	}
	return nil
}

// PropSchema is one component.json props entry (type/default/values/trait).
// Defaults live in DefaultProps (the runtime chain), not in the schema — the
// same split as v11 (component.json props.default vs the template/scaffold
// chain).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Values  []any  `json:"values,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for art_detail field-for-field
// (id / label_key / category / kind / palette / peer_styles / assets / props /
// context).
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

// Schema returns the component.json props schema as data, mirroring
// component.json field-for-field: two boolean toggles defaulting to true, the
// card enum (poster-h/poster-v, default poster-v) and the ratio string
// (default "default").
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_toc":   {Type: "boolean", Default: true, Trait: "show_toc"},
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
		"card":       {Type: "enum", Default: CardPosterV, Values: []any{CardPosterH, CardPosterV}, Trait: "card"},
		"ratio":      {Type: "string", Default: RatioJSONDefault, Trait: "cover_ratio"},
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
