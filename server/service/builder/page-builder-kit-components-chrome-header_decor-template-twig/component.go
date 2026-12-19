package headerdecor

import (
	"regexp"
	"strings"
)

// Component identity, mirrored from v11
// page-builder-kit/components/chrome/header_decor/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "header_decor"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_header_decor"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// Props defaults and the height clamp bounds (component.json props).
const (
	// DefaultWidth is the component.json props.width default.
	DefaultWidth = "100%"
	// DefaultHeight is the component.json props.height default.
	DefaultHeight = 72
	// HeightMin / HeightMax are the component.json props.height min/max and
	// the template's clamp bounds.
	HeightMin = 0
	HeightMax = 800
)

// PageTypes are the component.json context.pageTypes for header_decor.
var PageTypes = []string{"home", "list", "detail"}

// Requires are the component.json context.requires (empty for header_decor).
var Requires = []string{}

// widthSafePattern mirrors the three v11 Twig regexes
// `/^[0-9.]+%$/`, `/^[0-9.]+px$/` and `/^[0-9.]+rem$/` combined: a width is
// only emitted verbatim when it is a run of digits/dots followed by `%`, `px`
// or `rem`; anything else falls back to "100%".
var widthSafePattern = regexp.MustCompile(`^[0-9.]+(?:%|px|rem)$`)

func float64Ptr(v float64) *float64 { return &v }
func intPtr(v int) *int             { return &v }

// Props is the typed v11 component.json "props" schema for header_decor.
type Props struct {
	// Width is the decor strip width: a CSS width ("100%", "60%", "480px",
	// "2rem"). Invalid values fall back to "100%" (the default).
	Width string `json:"width,omitempty"`
	// Height is the decor strip height in px, clamped to [0,800] on render.
	// nil means "use the default 72" (the v11 `p.height|default(72)`).
	Height *float64 `json:"height,omitempty"`
	// Image is an optional background image (an image URL or a relative path
	// resolved by mac_url_img). Empty renders a blank strip.
	Image string `json:"image,omitempty"`
	// ShowBanner1 embeds the theme_ads banner1 slot inside the decor slot
	// (v11 issue #1592); see Data.Banner1HTML.
	ShowBanner1 bool `json:"show_banner1,omitempty"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{Width: DefaultWidth, Height: float64Ptr(DefaultHeight)}
}

// NormalizeProps applies the v11 default chain, mirroring the Twig
// `p.width|default('100%')|trim` / `p.height|default(72)` /
// `p.image|default(empty)|trim` set expressions: a blank width becomes "100%", a
// nil height becomes 72, the image is trimmed. It never mutates the input. It
// does NOT clamp/reject here — the render (like the Twig template) coerces an
// invalid width to "100%" and clamps the height to [0,800].
func NormalizeProps(p Props) Props {
	out := p
	out.Width = strings.TrimSpace(p.Width)
	if out.Width == "" {
		out.Width = DefaultWidth
	}
	if out.Height == nil {
		out.Height = float64Ptr(DefaultHeight)
	}
	out.Image = strings.TrimSpace(p.Image)
	return out
}

// SafeWidth mirrors the Twig `_w_safe` derivation: trim, blank -> "100%", then
// only a /^[0-9.]+(%|px|rem)$/ shape is kept, everything else -> "100%".
func SafeWidth(width string) string {
	w := strings.TrimSpace(width)
	if w == "" {
		w = DefaultWidth
	}
	if widthSafePattern.MatchString(w) {
		return w
	}
	return DefaultWidth
}

// ClampHeight mirrors the Twig `_h` clamp: >800 -> 800, <0 -> 0.
func ClampHeight(h float64) float64 {
	if h > HeightMax {
		return HeightMax
	}
	if h < HeightMin {
		return HeightMin
	}
	return h
}

// PropSchema is one component.json props entry.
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

// Meta mirrors the v11 component.json for header_decor.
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

// Schema returns the component.json props schema (type/default/min/max/trait).
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"width":        {Type: "string", Default: DefaultWidth, Trait: "decor_width"},
		"height":       {Type: "number", Default: DefaultHeight, Min: intPtr(HeightMin), Max: intPtr(HeightMax), Trait: "decor_height"},
		"image":        {Type: "image", Default: ""},
		"show_banner1": {Type: "boolean", Default: false},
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
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
