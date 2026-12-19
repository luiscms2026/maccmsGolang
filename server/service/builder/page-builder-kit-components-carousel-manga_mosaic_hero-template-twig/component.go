package mangamosaichero

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/carousel/manga_mosaic_hero/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "manga_mosaic_hero"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_manga_mosaic_hero"
	// Category is the component category ("carousel").
	Category = "carousel"
	// Kind is the component kind ("carousel").
	Kind = "carousel"
	// StyleMode is the style mode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name.
	CSSAsset = "style.css"
	// JSAsset is the peer script file name.
	JSAsset = "script.js"
)

// bind enum values (component.json props.bind.values).
const (
	BindVod   = "vod"
	BindManga = "manga"
	BindArt   = "art"
)

// Default bind / type / num / by values (component.json defaults).
const (
	DefaultBind = BindManga
	DefaultType = 0
	DefaultNum  = 24
	NumMin      = 1
	NumMax      = 50
	DefaultBy   = "hits_week"
)

// shape values derived from the loop position (template.twig).
const (
	shapeTall = "tall"
	shapeMd   = "md"
	shapeSm   = "sm"
)

// groupSize is the number of cards per mosaic group (template.twig uses
// `loop.index0 % 6` and `loop.index0 / 6`).
const groupSize = 6

// blurbMax mirrors template.twig's `vo.blurb|slice(0, 36)` truncation.
const blurbMax = 36

// sortValues is the props.by enum (component.json).
var sortValues = []string{"time", "hits", "hits_day", "hits_week", "hits_month", "score"}

// bindValues is the props.bind enum (component.json).
var bindValues = []string{BindVod, BindManga, BindArt}

// Props is the typed props schema for the component, mirroring component.json's
// props block. Zero value is not meaningful: callers obtain the defaults via
// DefaultProps and override, then Normalize before rendering.
type Props struct {
	// Bind selects the data source (enum: vod|manga|art, default "manga").
	Bind string `json:"bind"`
	// Type is the category filter (category mid=12, default 0 = no filter).
	Type int `json:"type"`
	// Num is the item count (number, default 24, min 1, max 50).
	Num int `json:"num"`
	// By is the sort key (enum, default "hits_week").
	By string `json:"by"`
}

// DefaultProps returns the component.json defaults.
func DefaultProps() Props {
	return Props{
		Bind: DefaultBind,
		Type: DefaultType,
		Num:  DefaultNum,
		By:   DefaultBy,
	}
}

// Normalize validates props against the schema and applies defaults for empty
// fields, mirroring how the designer merges component.json defaults then
// coerces props. It returns an error (rather than silently coercing) when an
// enum value is not in the whitelist or num/type is outside its range; an empty
// field falls back to its default exactly as the template's `|default(...)`
// chain does. It never mutates the input.
func Normalize(p Props) (Props, error) {
	out := DefaultProps()

	if p.Bind != "" {
		out.Bind = p.Bind
	}
	if !containsString(bindValues, out.Bind) {
		return Props{}, fmt.Errorf("manga_mosaic_hero: bind %q not in %v", out.Bind, bindValues)
	}

	out.Type = p.Type
	if out.Type < 0 {
		return Props{}, fmt.Errorf("manga_mosaic_hero: type %d must be >= 0", out.Type)
	}

	if p.Num != 0 {
		out.Num = p.Num
	}
	if out.Num < NumMin || out.Num > NumMax {
		return Props{}, fmt.Errorf("manga_mosaic_hero: num %d out of range [%d,%d]", out.Num, NumMin, NumMax)
	}

	if p.By != "" {
		out.By = p.By
	}
	if !containsString(sortValues, out.By) {
		return Props{}, fmt.Errorf("manga_mosaic_hero: by %q not in %v", out.By, sortValues)
	}

	return out, nil
}

// Item is one resolved feed entry handed to Render (the element produced by
// mac_pb_feed). Class is the comma-separated tag string whose first segment
// becomes the card tag; Blurb is the plain-text description truncated to 36
// runes by the template.
type Item struct {
	Name  string
	URL   string
	Pic   string
	Class string
	Blurb string
}

// PropSpec is one entry of the props schema, mirroring component.json props.
type PropSpec struct {
	Name    string
	Type    string // enum | category | number
	Mid     int    // category mid (only for type=category)
	Default any
	Values  []string
	Min     int
	Max     int
	Trait   string
}

// PropsSchema returns the component.json props schema as a typed slice, so the
// designer catalog and block sanitizer can consume it without re-parsing JSON.
// It mirrors pagebuilder/kitdata.go's componentSchemas["manga_mosaic_hero"].
func PropsSchema() []PropSpec {
	return []PropSpec{
		{Name: "bind", Type: "enum", Default: DefaultBind, Values: []string{BindVod, BindManga, BindArt}, Trait: "bind"},
		{Name: "type", Type: "category", Mid: 12, Default: DefaultType, Trait: "category"},
		{Name: "num", Type: "number", Default: DefaultNum, Min: NumMin, Max: NumMax, Trait: "count"},
		{Name: "by", Type: "enum", Default: DefaultBy, Values: []string{"time", "hits", "hits_day", "hits_week", "hits_month", "score"}, Trait: "sort"},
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
