package friendlinks

import "fmt"

// Component identity, mirroring v11
// page-builder-kit/components/chrome/friend_links/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "friend_links"
	// LabelKey is the designer label translation key (component.json label_key).
	LabelKey = "admin/themedesign/pb_block_friend_links"
	// Category is the component category ("chrome").
	Category = "chrome"
	// Kind is the component kind ("chrome").
	Kind = "chrome"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// num bounds (component.json props.num.min/max) and default (props.num.default).
const (
	// NumDefault is the default friend-link count (component.json default 50).
	NumDefault = 50
	// NumMin is the inclusive lower bound (component.json min 1).
	NumMin = 1
	// NumMax is the inclusive upper bound (component.json max 100).
	NumMax = 100
)

// PageTypes are the component.json context.pageTypes for friend_links.
var PageTypes = []string{"home", "list", "detail", "member", "rank", "gbook"}

// Requires are the component.json context.requires (empty for friend_links:
// the component reads only the already-fetched link feed and the image
// resolver, both of which are always available).
var Requires = []string{}

// PropSchema is one component.json props entry. Default is carried here as data
// (mirroring component.json), while the runtime default chain is applied by
// Normalize, not by the schema (the same split as the pagebuilder sanitizer,
// where defaults live separately from the type/min/max contract).
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

func intPtr(v int) *int { return &v }

// Props is the typed props for friend_links, mirroring component.json props.
type Props struct {
	// Num is the friend-link count the feed returns (component.json props.num,
	// default 50, min 1, max 100). It bounds the mac_link fetch (the
	// integrator's concern) and has no render-time use beyond that, exactly as
	// in the v11 template, where num is only passed to mac_link({num}).
	Num int `json:"num"`
}

// DefaultProps returns the component.json defaults (num 50).
func DefaultProps() Props {
	return Props{Num: NumDefault}
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The type/min/max/trait match
// server/service/builder/pagebuilder kitdata.go componentSchemas["friend_links"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num": {Type: "number", Default: NumDefault, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field, so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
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
		Palette:    true,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Validate performs a strict schema check on the designer-facing num prop. It
// mirrors the drop conditions of the v11 props sanitizer: a number below
// NumMin or above NumMax is dropped by the sanitizer (a data-loss signal), so
// it is reported as an error rather than silently clamped. This is the strict
// counterpart of Normalize (the template's `|default` chain): Validate answers
// "is this a legal designer value", Normalize answers "what value does the
// template actually use".
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("friend_links: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	return nil
}

// Normalize applies the template's render-time default chain, mirroring
// `{% set num = props.num|default(50) + 0 %}{% if num < 1 %}{% set num = 50 %}`
// — a num below 1 (including the unset zero value) falls back to 50. There is
// deliberately no upper clamp: the v11 template and mac_link pass num straight
// to the SQL limit (the schema max 100 is enforced by Validate, not by the
// render path). It never returns an error; the strict counterpart is Validate.
func (p Props) Normalize() Props {
	if p.Num < NumMin {
		p.Num = NumDefault
	}
	return p
}
