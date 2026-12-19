package notifybelltemplate

// Identity constants mirroring the v11 component.json for
// page-builder-kit/components/chrome/notify_bell (a chrome-kind designer
// block: the notification-bell header widget).
const (
	// ID is the component id (component.json "id").
	ID = "notify_bell"
	// LabelKey is the designer label i18n key (component.json "label_key").
	LabelKey = "admin/themedesign/pb_block_notify_bell"
	// Category is the palette/grouping category (component.json "category").
	Category = "chrome"
	// Kind is the component kind (component.json "kind").
	Kind = "chrome"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// AssetCSS is the stylesheet asset name (component.json assets.css).
	AssetCSS = "style.css"
	// AssetJS is the script asset name (component.json assets.js). It is
	// declared here so the asset pipeline can load it, but the template itself
	// does not inline a <script>; script.js drives the [data-mac-notify-bell]
	// node at runtime and is loaded out-of-band by the page shell.
	AssetJS = "script.js"
	// Path is the v11 source path of this template.
	Path = "page-builder-kit/components/chrome/notify_bell/template.twig"

	// DefaultPathTpl is the v11 fallback template base URL used when
	// maccms.path_tpl is empty (template.twig: {% if _tpl == '' %}{% set _tpl =
	// '/template/_shared/starter/' %}{% endif %}).
	DefaultPathTpl = "/template/_shared/starter/"
	// DefaultNotifyURL is the v11 mac_url('user/notify') result with the
	// default url_rule (V10UrlBuilder::FIXED['user/notify'] => '/user/notify').
	DefaultNotifyURL = "/user/notify"
)

// Palette is false in v11 component.json: notify_bell is a chrome block
// rendered by the page chrome, not a block the designer drags into a page
// region (palette: false).
const Palette = false

// PageTypes is the v11 component.json context.pageTypes list.
var PageTypes = []string{"home", "list", "detail", "play", "member"}

// Requires is the v11 component.json context.requires list (empty).
var Requires = []string{}

// Meta is the component definition, mirroring the v11 component.json for
// page-builder-kit/components/chrome/notify_bell.
type Meta struct {
	// ID is the component id.
	ID string `json:"id"`
	// LabelKey is the designer label i18n key.
	LabelKey string `json:"label_key"`
	// Category is the palette category.
	Category string `json:"category"`
	// Kind is the component kind.
	Kind string `json:"kind"`
	// Palette reports whether the block appears in the designer palette
	// (v11 palette: false).
	Palette bool `json:"palette"`
	// StyleMode is the style mode (v11 "component").
	StyleMode string `json:"style_mode"`
	// PeerStyles is the component.json peer_styles list (empty).
	PeerStyles []string `json:"peer_styles"`
	// AssetCSS is the stylesheet asset name.
	AssetCSS string `json:"asset_css"`
	// AssetJS is the script asset name.
	AssetJS string `json:"asset_js"`
	// Path is the v11 source path of this template.
	Path string `json:"path"`
	// PageTypes is the component.json context.pageTypes list.
	PageTypes []string `json:"page_types"`
	// Requires is the component.json context.requires list (empty).
	Requires []string `json:"requires"`
}

// Component returns the notify_bell component metadata.
func Component() Meta {
	return Meta{
		ID:         ID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    Palette,
		StyleMode:  StyleMode,
		PeerStyles: nil,
		AssetCSS:   AssetCSS,
		AssetJS:    AssetJS,
		Path:       Path,
		PageTypes:  append([]string(nil), PageTypes...),
		Requires:   append([]string(nil), Requires...),
	}
}

// Schema returns the designer-configurable props schema of the notify_bell
// block. It is empty by construction: v11 component.json declares
// "props": {} — the bell has no designer props (its label/i18n keys and the
// notify-center link come from the shared i18n context and the mac_url bridge,
// not from the designer). The empty map is returned (never nil) so consumers
// can range over it safely.
func Schema() map[string]any {
	return map[string]any{}
}
