package topicdetail

import "fmt"

// Component identity, mirrored from v11
// page-builder-kit/components/detail/topic_detail/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "topic_detail"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_topic_detail"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js).
	JSAsset = "script.js"
	// SourcePath is the v11 template path.
	SourcePath = "page-builder-kit/components/detail/topic_detail/template.twig"
)

// Props defaults and the num bounds (component.json props). Unlike role_detail,
// the topic_detail num default is 0 (unlimited) — the template's
// `p.num|default(0)` chain keeps 0 meaningful: fetch_num becomes 999 and no
// slicing happens, while a positive num caps both the pre-filled and the
// re-fetched lists.
const (
	// DefaultNum is the component.json props.num default and the template's
	// `p.num|default(0)` fallback. 0 means "no cap" (render-time fetch_num 999).
	DefaultNum = 0
	// NumMin / NumMax are the component.json props.num min/max.
	NumMin = 0
	NumMax = 999
	// VodTitleFallback is the v11 template's `p.vod_title|default('专题影片')`
	// fallback. The component.json default is the same string.
	VodTitleFallback = "专题影片"
	// DefaultVodTitleLang is the component.json props.vod_title_lang default
	// and the template's `p.vod_title_lang|default('topic_vod_title')`.
	DefaultVodTitleLang = "topic_vod_title"
	// ArtTitleFallback is the v11 template's `p.art_title|default('相关文章')`.
	ArtTitleFallback = "相关文章"
	// DefaultArtTitleLang is the component.json props.art_title_lang default.
	DefaultArtTitleLang = "string_topic_arts"
	// DefaultVodSortDefault is the component.json props.vod_sort_default default
	// and the template's `p.vod_sort_default|default('hits')` fallback.
	DefaultVodSortDefault = "hits"
)

// DefaultPath is the maccms.path breadcrumb home href when Config.Path is empty.
const DefaultPath = "/"

// DefaultTopicIndexURL is the mac_url('topic/index') value (v11 V10UrlBuilder
// FIXED map: 'topic/index' => '/topic').
const DefaultTopicIndexURL = "/topic"

// VodCoverClasses mirrors pb_cover_classes(props) for topic_detail: the
// component declares no card/ratio/ratio_w/ratio_h props, so the macro
// defaults (card="poster-h", ratio="default") apply and the landscape marker
// is always set; pb_cover_style(props) is empty (no inline style).
const VodCoverClasses = "pb-cover pb-cover--poster-h pb-cover--landscape"

// VodSortKeys is the fixed order of the three sort tabs/panels (hits/time/
// duration), mirroring the template's `vod_sort_keys` literal.
var VodSortKeys = []string{"hits", "time", "duration"}

// PageTypes are the component.json context.pageTypes for topic_detail.
var PageTypes = []string{"detail"}

// Requires are the component.json context.requires (empty for topic_detail).
var Requires = []string{}

func intPtr(v int) *int { return &v }

// validVodSortDefault reports whether k is one of the three sort keys.
func validVodSortDefault(k string) bool {
	for _, v := range VodSortKeys {
		if k == v {
			return true
		}
	}
	return false
}

// vodSortLabel returns the (i18n key, display text) pair for one sort key,
// mirroring the template's `vod_sort_labels` literal.
func vodSortLabel(k string) (lang, text string) {
	switch k {
	case "hits":
		return "string_topic_vod_sort_hot", "热门排行"
	case "time":
		return "string_topic_vod_sort_time", "最新更新"
	case "duration":
		return "string_topic_vod_sort_duration", "时长排序"
	}
	return "", ""
}

// Props is the typed v11 component.json "props" schema for topic_detail.
type Props struct {
	// ShowIntro toggles the topic intro panel (component.json show_intro,
	// default true). A plain bool defaulted to true by DefaultProps; callers
	// start from DefaultProps and override, so an explicit false is preserved
	// (v11 `p.show_intro is defined ? p.show_intro : true`).
	ShowIntro bool `json:"show_intro"`
	// Num caps the related-vod/art lists (component.json num, default 0, min 0,
	// max 999). 0 means no cap; the render-time fetch_num falls back to 999.
	Num int `json:"num"`
	// VodTitle is the related-vod panel heading (default "专题影片").
	VodTitle string `json:"vod_title"`
	// VodTitleLang is the i18n key for the vod panel heading (default
	// "topic_vod_title").
	VodTitleLang string `json:"vod_title_lang"`
	// ArtTitle is the related-art panel heading (default "相关文章").
	ArtTitle string `json:"art_title"`
	// ArtTitleLang is the i18n key for the art panel heading (default
	// "string_topic_arts").
	ArtTitleLang string `json:"art_title_lang"`
	// VodSort toggles the three-tab sort bar (component.json vod_sort, default
	// true). When true but the topic has no related-vod ids, render falls back
	// to the single-list mode (v11 sets vod_sort_enabled=false in that branch).
	VodSort bool `json:"vod_sort"`
	// VodSortDefault selects the active sort tab (component.json enum
	// hits|time|duration, default "hits").
	VodSortDefault string `json:"vod_sort_default"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{
		ShowIntro:      true,
		Num:            DefaultNum,
		VodTitle:       VodTitleFallback,
		VodTitleLang:   DefaultVodTitleLang,
		ArtTitle:       ArtTitleFallback,
		ArtTitleLang:   DefaultArtTitleLang,
		VodSort:        true,
		VodSortDefault: DefaultVodSortDefault,
	}
}

// NormalizeProps applies the v11 default chain without mutating the input,
// mirroring the Twig `{% set %}` expressions:
//
//	vod_title       = p.vod_title|default('专题影片')
//	vod_title_lang  = p.vod_title_lang|default('topic_vod_title')
//	art_title       = p.art_title|default('相关文章')
//	art_title_lang  = p.art_title_lang|default('string_topic_arts')
//	vod_sort_default = p.vod_sort_default|default('hits'),
//	                   then coerced to 'hits' if not in [hits,time,duration]
//
// num is passed through unchanged (0 and negative both mean "no cap" at render
// time; negative is only rejected by Validate, the designer-side schema check).
// show_intro / vod_sort are plain bools already defaulted by DefaultProps.
func NormalizeProps(p Props) Props {
	out := p
	if out.VodTitle == "" {
		out.VodTitle = VodTitleFallback
	}
	if out.VodTitleLang == "" {
		out.VodTitleLang = DefaultVodTitleLang
	}
	if out.ArtTitle == "" {
		out.ArtTitle = ArtTitleFallback
	}
	if out.ArtTitleLang == "" {
		out.ArtTitleLang = DefaultArtTitleLang
	}
	if !validVodSortDefault(out.VodSortDefault) {
		out.VodSortDefault = DefaultVodSortDefault
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props. Num
// must lie in [NumMin,NumMax] (component.json min/max) and VodSortDefault must
// be one of the three enum values. The render-time counterpart that coerces
// instead of rejecting is NormalizeProps.
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("props.num: %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if !validVodSortDefault(p.VodSortDefault) {
		return fmt.Errorf("props.vod_sort_default: %q not in [hits,time,duration]", p.VodSortDefault)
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
	Values  []any  `json:"values,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// ContextSchema mirrors the component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the v11 component.json for topic_detail field-for-field.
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
		"show_intro":       {Type: "boolean", Default: true, Trait: "show_intro"},
		"num":              {Type: "number", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Trait: "count"},
		"vod_title":        {Type: "string", Default: VodTitleFallback, Trait: "title"},
		"vod_title_lang":   {Type: "string", Default: DefaultVodTitleLang, Trait: "title_lang"},
		"art_title":        {Type: "string", Default: ArtTitleFallback, Trait: "title"},
		"art_title_lang":   {Type: "string", Default: DefaultArtTitleLang, Trait: "title_lang"},
		"vod_sort":         {Type: "boolean", Default: true, Trait: "vod_sort"},
		"vod_sort_default": {Type: "enum", Default: DefaultVodSortDefault, Values: []any{"hits", "time", "duration"}, Trait: "vod_sort_default"},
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
