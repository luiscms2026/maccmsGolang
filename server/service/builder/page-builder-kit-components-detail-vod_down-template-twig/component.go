package voddown

// Component identity, mirrored from v11
// page-builder-kit/components/detail/vod_down/component.json.
const (
	// ComponentID is the page-builder-kit component id.
	ComponentID = "vod_down"
	// LabelKey is the designer label translation key.
	LabelKey = "admin/themedesign/pb_block_vod_down"
	// Category is the component category ("detail").
	Category = "detail"
	// Kind is the component kind ("detail").
	Kind = "detail"
	// CSSAsset is the peer stylesheet file name (component.json assets.css).
	CSSAsset = "style.css"
	// JSAsset is the peer script file name (component.json assets.js). It is
	// declared here so the asset pipeline can load it, but the template does
	// not inline a <script>; script.js is a static no-op (/* vod_down —
	// static */) and is loaded out-of-band by the page shell.
	JSAsset = "script.js"
)

// Palette is false in v11 component.json: vod_down is a detail-kind block
// rendered by the detail/play page scaffold, not a block the designer drags
// into a page region.
const Palette = false

// PageTypes are the component.json context.pageTypes for vod_down.
var PageTypes = []string{"detail", "play"}

// Requires are the component.json context.requires for vod_down.
var Requires = []string{"vod"}

// Props defaults and render constants (component.json + template literals).
const (
	// DefaultShowIntro is the component.json props.show_intro default (true):
	// the 剧情介绍 intro panel is shown under the download list when the
	// content also carries a cover (obj.vod_pic).
	DefaultShowIntro = true

	// IntroLimit is the intro body character limit (the template's
	// `plot_txt|slice(0, 280)`); longer bodies are truncated and suffixed with
	// "…".
	IntroLimit = 280

	// DefaultPlaceholder is the v11 mac_lazy_placeholder() fallback: the theme
	// cover-fallback asset under the template base (ThemeExtension.php:315 →
	// `page-builder-components/_shared/img/cover-fallback.svg`). The SSR/bridge
	// may override it; an empty config falls back to this value.
	DefaultPlaceholder = "/page-builder-components/_shared/img/cover-fallback.svg"

	// DefaultDetailURL is the empty-state "返回详情" CTA target fallback. The
	// v11 include passes `cta_url: mac_url_vod_detail(obj)`, which is "" when
	// the content has no id; empty_state then applies `p.cta_url|default(
	// maccms.path|default('/'))`, i.e. "/".
	DefaultDetailURL = "/"

	// gateMsgFallback is the v11 `_popedom.msg|default('暂无下载权限')` literal.
	gateMsgFallback = "暂无下载权限"
	// gateMsgLang is the data-lang key emitted when the popedom gate has no
	// custom message (`not _popedom.msg`).
	gateMsgLang = "vod_down_no_permission"

	// srcLabelFallback is the v11 `src_label|default('线路', true)` literal.
	srcLabelFallback = "线路"
	// srcLabelLang is the data-lang key emitted when the source label is empty.
	srcLabelLang = "string_play_xl"

	// urlNameFallback is the v11 `u_name|default('资源', true)` literal.
	urlNameFallback = "资源"
	// urlNameLang is the data-lang key emitted when the download name is empty.
	urlNameLang = "vod_down_resource_default"
)

func boolPtr(v bool) *bool { return &v }

// Props is the typed v11 component.json "props" schema for vod_down. The only
// designer prop is show_intro; it is a pointer so an explicit false is
// distinguished from "unset" — the template uses
// `p.show_intro is defined ? p.show_intro : true`, so a designer can turn the
// intro off while the absent key falls back to true.
type Props struct {
	// ShowIntro toggles the 剧情介绍 intro panel (only rendered when the
	// content also carries a cover). nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
}

// DefaultProps returns the component.json props defaults (show_intro true),
// mirroring fixtures/default.json.
func DefaultProps() Props {
	return Props{ShowIntro: boolPtr(DefaultShowIntro)}
}

// showIntro applies the template's `p.show_intro is defined ? : true` chain.
func (p Props) showIntro() bool {
	if p.ShowIntro == nil {
		return DefaultShowIntro
	}
	return *p.ShowIntro
}

// PropSchema is one component.json props entry. Defaults are carried here as
// data (mirroring component.json), and the runtime default chain is applied by
// Render, not by the schema (same split as the pagebuilder sanitizer).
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

// Meta mirrors the v11 component.json for vod_down.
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

// Schema returns the component.json props schema (type/default). The v11
// component.json declares only show_intro (boolean, default true), with no
// trait/min/max; the pagebuilder sanitizer (kitdata.go
// componentSchemas["vod_down"]) records the same single boolean prop.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_intro": {Type: "boolean", Default: DefaultShowIntro},
	}
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    Palette,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}
