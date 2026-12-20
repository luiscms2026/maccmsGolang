package voddetailtemplate

import (
	"fmt"
	"strings"
)

// Component identity, mirrored from v11
// page-builder-kit/components/detail/vod_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "vod_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_vod_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// V11Path is the v11 source path of this template.
	V11Path = "page-builder-kit/components/detail/vod_detail/template.twig"
)

// card values (component.json props.card.values).
const (
	// CardPosterH is the landscape cover frame.
	CardPosterH = "poster-h"
	// CardPosterV is the portrait cover frame.
	CardPosterV = "poster-v"
)

// CardValues are the allowed card enum values, in declaration order.
var CardValues = []string{CardPosterH, CardPosterV}

// DefaultRatio is the component.json props.ratio default (and the
// pb_cover_classes/style "default" sentinel).
const DefaultRatio = "default"

// PeerStyles are the component.json peer_styles (the shared comment CSS).
var PeerStyles = []string{"shared/css/comment.css"}

// PageTypes are the component.json context.pageTypes for vod_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires: the template reads
// obj.vod_id as its guard (and obj.*), so the render contract requires the vod
// detail object.
var Requires = []string{"obj.vod_id"}

// Props is the typed v11 component.json "props" schema for vod_detail.
type Props struct {
	// ShowIntro toggles the 剧情简介 intro panel (component.json show_intro,
	// default true). It is a plain bool already defaulted to true by
	// DefaultProps; callers start from DefaultProps and override, so an
	// explicit false is preserved (the v11 `p.show_intro is defined ? … : true`
	// semantics).
	ShowIntro bool `json:"show_intro"`
	// Card is the cover frame: poster-h|poster-v (default poster-h).
	Card string `json:"card"`
	// Ratio is the cover-ratio token (default "default").
	Ratio string `json:"ratio"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{
		ShowIntro: true,
		Card:      CardPosterH,
		Ratio:     DefaultRatio,
	}
}

// Normalize applies the render-time defaults without mutating the input,
// mirroring the pb_cover_classes/style `|default` chain: an empty/unknown card
// falls back to poster-h, an empty ratio falls back to "default". ShowIntro is
// already-defaulted and left as-is.
func Normalize(p Props) Props {
	out := p
	out.Card = normalizeEnum(strings.TrimSpace(out.Card), CardPosterH, CardValues)
	out.Ratio = normalizeString(strings.TrimSpace(out.Ratio), DefaultRatio)
	return out
}

// Validate performs a strict schema check on the designer-facing props: card
// must be one of the declared enum values. ratio is a free-form cover-ratio
// token (the sanitizer passes it to pb_cover_classes/style which ignore unknown
// tokens), so it carries no schema constraint.
func (p Props) Validate() error {
	if !contains(CardValues, p.Card) {
		return fmt.Errorf("props.card: %q not in %v", p.Card, CardValues)
	}
	return nil
}

// PropSchema is one component.json props entry. Defaults live in DefaultProps,
// not in the schema — the same split as v11 (component.json props.default vs
// the scaffold/template chain).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the component.json props schema as data, mirroring the v11
// component.json props field-for-field.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_intro": {Type: "boolean", Default: true, Trait: "show_intro"},
		"card":       {Type: "enum", Default: CardPosterH, Values: CardValues, Trait: "card"},
		"ratio":      {Type: "string", Default: DefaultRatio, Trait: "cover_ratio"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// DataSchema mirrors the component.json "data" block (the page object the
// template binds to).
type DataSchema struct {
	Source    string `json:"source"`
	ObjectKey string `json:"objectKey"`
}

// Meta mirrors the v11 component.json for vod_detail.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	StyleMode  string                `json:"style_mode"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
	Data       DataSchema            `json:"data"`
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
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
		Data: DataSchema{Source: "page_obj", ObjectKey: "obj"},
	}
}

func normalizeString(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func normalizeEnum(v, def string, allowed []string) string {
	if v == "" {
		return def
	}
	if contains(allowed, v) {
		return v
	}
	return def
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
