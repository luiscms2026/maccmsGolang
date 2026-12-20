package mangahomespotlight

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/carousel/manga_home_spotlight/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "manga_home_spotlight"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_manga_home_spotlight"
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

// Default bind / sort / title / subtitle values (component.json defaults).
const (
	DefaultBind     = BindManga
	DefaultType     = 0
	DefaultNum      = 7
	NumMin          = 1
	NumMax          = 12
	DefaultBy       = "hits_month"
	DefaultTitle    = "为你推荐"
	DefaultSubtitle = "Pick你的最爱！"
)

// sort enum values (component.json props.by.values).
var sortValues = []string{"time", "hits", "hits_day", "hits_week", "hits_month", "score"}

// bindValues is the props.bind enum (component.json).
var bindValues = []string{BindVod, BindManga, BindArt}

// blurbMax mirrors template.twig's `{% set blurb_max = p.blurb_max|default(72) %}`.
const blurbMax = 72

// Props is the typed props schema for the component, mirroring component.json's
// props block. Zero value is not meaningful: callers obtain the defaults via
// DefaultProps and override, then Normalize before rendering. ShowHero is a
// pointer because the Twig default is true and only an explicitly falsy value
// (false/0/"0"/"false") disables the hero — a plain bool cannot express
// "unset".
type Props struct {
	// Bind selects the data source (enum: vod|manga|art, default "manga").
	Bind string `json:"bind"`
	// Type is the category filter (category mid=12, default 0 = no filter).
	Type int `json:"type"`
	// Num is the item count (number, default 7, min 1, max 12).
	Num int `json:"num"`
	// By is the sort key (enum, default "hits_month").
	By string `json:"by"`
	// Title is the section heading (default "为你推荐").
	Title string `json:"title"`
	// Subtitle is the section subheading (default "Pick你的最爱！").
	Subtitle string `json:"subtitle"`
	// ShowHero toggles the hero art + CTA column (boolean, default true).
	ShowHero *bool `json:"show_hero"`
}

// boolPtr returns a pointer to v.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults.
func DefaultProps() Props {
	return Props{
		Bind:     DefaultBind,
		Type:     DefaultType,
		Num:      DefaultNum,
		By:       DefaultBy,
		Title:    DefaultTitle,
		Subtitle: DefaultSubtitle,
		ShowHero: boolPtr(true),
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
		return Props{}, fmt.Errorf("manga_home_spotlight: bind %q not in %v", out.Bind, bindValues)
	}

	out.Type = p.Type
	if out.Type < 0 {
		return Props{}, fmt.Errorf("manga_home_spotlight: type %d must be >= 0", out.Type)
	}

	if p.Num != 0 {
		out.Num = p.Num
	}
	if out.Num < NumMin || out.Num > NumMax {
		return Props{}, fmt.Errorf("manga_home_spotlight: num %d out of range [%d,%d]", out.Num, NumMin, NumMax)
	}

	if p.By != "" {
		out.By = p.By
	}
	if !containsString(sortValues, out.By) {
		return Props{}, fmt.Errorf("manga_home_spotlight: by %q not in %v", out.By, sortValues)
	}

	if p.Title != "" {
		out.Title = p.Title
	}
	if p.Subtitle != "" {
		out.Subtitle = p.Subtitle
	}
	if p.ShowHero != nil {
		out.ShowHero = boolPtr(*p.ShowHero)
	}

	return out, nil
}

// Item is one resolved feed entry handed to Render (the `pick_list` element
// produced by mac_pb_feed). Class is the comma-separated tag string; Remarks is
// the fallback single tag used when Class is empty (the Twig
// vo.class|default(vo.remarks) chain).
type Item struct {
	Name    string
	URL     string
	Pic     string
	Class   string
	Remarks string
	Blurb   string
}

// PropSpec is one entry of the props schema, mirroring component.json props.
type PropSpec struct {
	Name    string
	Type    string // enum | category | number | string | boolean
	Mid     int    // category mid (only for type=category)
	Default any
	Values  []string
	Min     int
	Max     int
	Trait   string
}

// PropsSchema returns the component.json props schema as a typed slice, so the
// designer catalog and block sanitizer can consume it without re-parsing JSON.
// It mirrors pagebuilder/kitdata.go's componentSchemas["manga_home_spotlight"].
func PropsSchema() []PropSpec {
	return []PropSpec{
		{Name: "bind", Type: "enum", Default: DefaultBind, Values: []string{BindVod, BindManga, BindArt}, Trait: "bind"},
		{Name: "type", Type: "category", Mid: 12, Default: DefaultType, Trait: "category"},
		{Name: "num", Type: "number", Default: DefaultNum, Min: NumMin, Max: NumMax, Trait: "count"},
		{Name: "by", Type: "enum", Default: DefaultBy, Values: []string{"time", "hits", "hits_day", "hits_week", "hits_month", "score"}, Trait: "sort"},
		{Name: "title", Type: "string", Default: DefaultTitle, Trait: "title"},
		{Name: "subtitle", Type: "string", Default: DefaultSubtitle, Trait: "subtitle"},
		{Name: "show_hero", Type: "boolean", Default: true, Trait: "show_hero"},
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
