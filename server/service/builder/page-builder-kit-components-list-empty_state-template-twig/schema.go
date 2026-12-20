package emptystate

// Component identity, mirroring v11
// page-builder-kit/components/list/empty_state/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "empty_state"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_empty_state"
	// Category is the component category ("list").
	Category = "list"
	// Kind is the component kind ("empty").
	Kind = "empty"
	// StyleMode is the component.json styleMode ("component").
	StyleMode = "component"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
)

// preset enum values (component.json props.preset.values). The empty string is
// the default and means "no modifier class".
const (
	// PresetFilter is the "filter" empty-state preset.
	PresetFilter = "filter"
	// PresetMember is the "member" empty-state preset (member sub-pages).
	PresetMember = "member"
	// PresetCompact is the "compact" empty-state preset.
	PresetCompact = "compact"
	// PresetDeveloping is the "developing" empty-state preset (在建).
	PresetDeveloping = "developing"
	// PresetMaintain is the "maintain" empty-state preset (维护).
	PresetMaintain = "maintain"
)

// PresetValues are the allowed preset enum values, in declaration order (the
// empty default first, mirroring component.json).
var PresetValues = []string{"", PresetFilter, PresetMember, PresetCompact, PresetDeveloping, PresetMaintain}

// illustration enum values (component.json props.illustration.values).
const (
	// IllustrationSVG renders the inline themeable SVG art.
	IllustrationSVG = "svg"
	// IllustrationImage renders an <img> instead of the SVG.
	IllustrationImage = "image"
)

// IllustrationValues are the allowed illustration enum values, in declaration
// order.
var IllustrationValues = []string{IllustrationSVG, IllustrationImage}

// Props defaults and template literals (component.json + template.twig).
const (
	// DefaultTitle is the component.json props.title default (暂无内容).
	DefaultTitle = "暂无内容"
	// DefaultTitleLangKey is the data-lang key the template applies when
	// title_lang is empty and title is still DefaultTitle (template.twig
	// line 2: string_empty_default).
	DefaultTitleLangKey = "string_empty_default"
	// DefaultIllustration is the component.json props.illustration default
	// (svg), the final fallback of the
	// `p.illustration|default(pb_empty_illustration|default('svg'))` chain.
	DefaultIllustration = IllustrationSVG
	// DefaultCTAURL is the CTA href fallback when neither cta_url nor
	// maccms.path is set (`maccms.path|default('/')`).
	DefaultCTAURL = "/"

	// developingImg is the preset=developing fallback image path (prefixed
	// with path_tpl by the template).
	developingImg = "asset/img/ui/developing.webp"
	// maintainImg is the preset=maintain fallback image path (prefixed with
	// path_tpl by the template).
	maintainImg = "asset/img/ui/maintain.webp"
	// emptyImgPath is the illustration=image fallback image path (prefixed
	// with path_tpl by the template).
	emptyImgPath = "asset/img/ui/empty.webp"
)

// PageTypes are the component.json context.pageTypes for empty_state.
var PageTypes = []string{"home", "list", "detail", "member", "rank", "gbook", "play", "special"}

// Requires are the component.json context.requires. empty_state reads only the
// maccms globals (path / path_tpl / pb_empty_illustration), which are always
// present, so the list is empty (the v11 component.json declares an empty
// requires array).
var Requires = []string{}

// PeerStyles are the component.json peer_styles (empty for empty_state).
var PeerStyles = []string{}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render, not by the schema (same split as the pagebuilder sanitizer, where
// defaults live in scaffoldDefaults).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
	Trait   string   `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props
// field-for-field. The runtime-injected hint_lang and cta_text_lang props are
// intentionally absent: they are not designer-facing props in component.json
// (they are i18n keys bound at render time by the page, e.g. the list
// components pass empty_title_lang), so they live on Props but not in this
// schema. The type/values/trait fields match
// server/service/builder/pagebuilder kitdata.go
// componentSchemas["empty_state"].
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":        {Type: "string", Default: DefaultTitle, Trait: "title"},
		"title_lang":   {Type: "string", Default: ""},
		"hint":         {Type: "string", Default: "", Trait: "hint"},
		"preset":       {Type: "enum", Default: "", Values: PresetValues, Trait: "empty_preset"},
		"show_art":     {Type: "boolean", Default: true},
		"cta_text":     {Type: "string", Default: ""},
		"cta_url":      {Type: "string", Default: ""},
		"illustration": {Type: "enum", Default: DefaultIllustration, Values: IllustrationValues, Trait: "illustration"},
		"image":        {Type: "image", Default: "", Trait: "empty_image"},
	}
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta is the component.json-equivalent definition. Its JSON shape matches the
// v11 component.json field-for-field (palette / style_mode / peer_styles /
// assets / props / context), so marshaling Meta yields a catalog entry
// comparable to the v11 component.json.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	StyleMode  string                `json:"style_mode"`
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
		StyleMode:  StyleMode,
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
