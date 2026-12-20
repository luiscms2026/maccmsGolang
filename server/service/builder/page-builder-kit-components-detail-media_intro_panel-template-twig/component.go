package mediaintropanel

// Component identity, mirrored from v11
// page-builder-kit/components/detail/media_intro_panel/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "media_intro_panel"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_media_intro_panel"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"

	// DefaultTitle is the component.json props.title default and the template's
	// `p.title|default('剧情简介')` fallback.
	DefaultTitle = "剧情简介"
	// DefaultTitleLang is the component.json props.title_lang default and the
	// template's `p.title_lang|default('string_vod_synopsis')` fallback.
	DefaultTitleLang = "string_vod_synopsis"
	// DefaultID is the template's `p.id|default('media-intro')` fallback. The
	// id prop is read by the template but not declared in component.json.
	DefaultID = "media-intro"
)

// PeerStyles are the component.json peer_styles (empty for media_intro_panel).
var PeerStyles = []string{}

// PageTypes are the component.json context.pageTypes. media_intro_panel is a
// detail-page intro, offered on both detail and play pages.
var PageTypes = []string{"detail", "play"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Props is the typed component.json "props" schema for media_intro_panel. The
// component declares two designer props (title, title_lang), both free strings
// with component.json defaults; there are no enum/number constraints.
type Props struct {
	// Title is the panel heading (component.json title, default "剧情简介").
	Title string `json:"title"`
	// TitleLang is the i18n key for the heading (component.json title_lang,
	// default "string_vod_synopsis").
	TitleLang string `json:"title_lang"`
	// ID is the section id attribute (template `p.id|default('media-intro')`).
	// It is read by the v11 template but NOT declared in component.json, so it
	// is excluded from Schema() and from the JSON contract (json:"-").
	ID string `json:"-"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{
		Title:     DefaultTitle,
		TitleLang: DefaultTitleLang,
		ID:        DefaultID,
	}
}

// NormalizeProps applies the v11 default chain without mutating the input,
// mirroring the Twig `{% set %}` expressions:
//
//	title      = p.title|default('剧情简介')
//	title_lang = p.title_lang|default('string_vod_synopsis')
//	id         = p.id|default('media-intro')
//
// The values are not trimmed: Twig `|default` only replaces an exactly-empty
// value, so a whitespace-only title/id is kept verbatim. (The v11 template's
// title_lang fallback is conditioned on `p.title is defined`: when title is
// defined it falls back to the empty string, otherwise to
// "string_vod_synopsis". That nuance is unreachable once the component.json
// defaults are applied — title and title_lang are always materialised — so the
// component.json default is the authoritative contract.)
func NormalizeProps(p Props) Props {
	out := p
	if out.Title == "" {
		out.Title = DefaultTitle
	}
	if out.TitleLang == "" {
		out.TitleLang = DefaultTitleLang
	}
	if out.ID == "" {
		out.ID = DefaultID
	}
	return out
}

// PropSchema is one component.json props entry. Defaults live in the schema
// (component.json props.default), matching the v11 component.json exactly.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for media_intro_panel.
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
		"title":      {Type: "string", Default: DefaultTitle, Trait: "title"},
		"title_lang": {Type: "string", Default: DefaultTitleLang, Trait: "title_lang"},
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
