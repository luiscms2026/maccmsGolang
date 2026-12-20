package cardslisttemplate

// Identity constants mirroring the v11 component.json for
// page-builder-kit/components/member/cards_list (a member-kind designer block:
// the card-key recharge form + usage-record list).
const (
	// ID is the component id (component.json "id").
	ID = "cards_list"
	// LabelKey is the designer label i18n key (component.json "label_key").
	LabelKey = "admin/themedesign/pb_block_cards_list"
	// Category is the palette/grouping category (component.json "category").
	Category = "member"
	// Kind is the component kind (component.json "kind").
	Kind = "member"
	// StyleMode is the component.json "styleMode".
	StyleMode = "component"
	// AssetCSS is the stylesheet asset name (component.json assets.css).
	AssetCSS = "style.css"
	// AssetJS is the script asset name (component.json assets.js). The template
	// inlines a <script src defer> pointing at PathTpl + this name; the script
	// drives the [data-mac-user-cards] node at runtime.
	AssetJS = "script.js"
	// Path is the v11 source path of this template.
	Path = "page-builder-kit/components/member/cards_list/template.twig"

	// DefaultPath is the v11 maccms.path fallback when empty. The site base
	// path "/" trims to "" and yields data-api-base "/api.php".
	DefaultPath = "/"
	// DefaultPathTpl is the v11 maccms.path_tpl fallback (template.twig:
	// `{% set _tpl = maccms.path_tpl|default('') %}`). Unlike notify_bell this
	// template has no "/template/_shared/starter/" fallback, so an empty
	// path_tpl yields a bare relative <script src>.
	DefaultPathTpl = ""
)

// Palette is false in v11 component.json: cards_list is a member block dropped
// onto the member shell (see scaffold "user/cards"), not a block the designer
// drags into an arbitrary page region (palette: false).
const Palette = false

// PageTypes is the v11 component.json context.pageTypes list.
var PageTypes = []string{"member"}

// Requires is the v11 component.json context.requires list (empty).
var Requires = []string{}

// Meta is the component definition, mirroring the v11 component.json for
// page-builder-kit/components/member/cards_list.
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

// Component returns the cards_list component metadata.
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

// Schema returns the designer-configurable props schema of the cards_list
// block. It is empty by construction: v11 component.json declares "props": {}
// — the block has no designer props (its labels/i18n keys and the API base /
// script base come from the shared i18n context and the maccms bridge, not from
// the designer). The empty map is returned (never nil) so consumers can range
// over it safely. This matches the shared registry
// (server/service/builder/pagebuilder componentSchemas["cards_list"], which is
// also empty).
func Schema() map[string]any {
	return map[string]any{}
}
