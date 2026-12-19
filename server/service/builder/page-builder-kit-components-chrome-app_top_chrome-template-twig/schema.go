package apptopchrome

import "strings"

// ComponentID is the v11 component id (page-builder-kit/components/chrome/
// app_top_chrome/component.json "id").
const ComponentID = "app_top_chrome"

// LabelKey is the v11 component.json "label_key".
const LabelKey = "admin/themedesign/pb_block_app_top_chrome"

// Category and Kind mirror the v11 component.json "category" / "kind".
const (
	Category = "chrome"
	Kind     = "chrome"
)

// TabOptions are the v11 component.json props.tab.options (the editor select
// values). The props sanitizer does not reject other strings — an unknown tab
// simply renders no highlighted channel — but these are the six values the
// template treats specially.
var TabOptions = []string{"home", "short", "art", "manga", "rank", "mine"}

// Props is the typed v11 component.json "props" schema for app_top_chrome.
type Props struct {
	// Tab selects the active channel: home/short/art/manga/rank/mine.
	Tab string `json:"tab,omitempty"`
	// EmbedSearch switches the search entry to an inline search form.
	EmbedSearch bool `json:"embed_search,omitempty"`
	// Logo overrides the theme-design logo (falls back to the theme logo, then
	// to asset/img/logo.webp).
	Logo string `json:"logo,omitempty"`
}

// DefaultProps returns the v11 component.json default props.
func DefaultProps() Props {
	return Props{Tab: "home"}
}

// NormalizeProps applies the v11 default chain: a missing/blank tab becomes
// "home" (Twig `p.tab|default('home')`) and the logo is trimmed (Twig
// `p.logo|default(empty)|trim`). It does not reject unknown tab values — the
// v11 props sanitizer only coerces the string, so an unknown tab must render
// without a highlighted channel rather than error.
func NormalizeProps(p Props) Props {
	p.Tab = strings.TrimSpace(p.Tab)
	if p.Tab == "" {
		p.Tab = "home"
	}
	p.Logo = strings.TrimSpace(p.Logo)
	return p
}

// IsKnownTab reports whether tab is one of the v11 TabOptions.
func IsKnownTab(tab string) bool {
	for _, t := range TabOptions {
		if t == tab {
			return true
		}
	}
	return false
}

// PropSchema mirrors one v11 component.json props entry (type/default/trait/
// options).
type PropSchema struct {
	Type    string   `json:"type"`
	Default any      `json:"default,omitempty"`
	Trait   string   `json:"trait,omitempty"`
	Options []string `json:"options,omitempty"`
}

// ContextSchema mirrors the v11 component.json "context" block.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// ComponentSchema mirrors the v11 component.json for app_top_chrome.
type ComponentSchema struct {
	ID            string                `json:"id"`
	LabelKey      string                `json:"label_key"`
	Category      string                `json:"category"`
	Kind          string                `json:"kind"`
	Palette       bool                  `json:"palette"`
	PaletteInject bool                  `json:"palette_inject"`
	StyleMode     string                `json:"styleMode"`
	PeerStyles    []string              `json:"peer_styles"`
	Assets        map[string]string     `json:"assets"`
	Props         map[string]PropSchema `json:"props"`
	Context       ContextSchema         `json:"context"`
}

// Schema returns the full v11 component.json for app_top_chrome. Assets css/js
// point at the v11 style.css/script.js; those static assets are out of scope
// for this slice (see doc.go).
func Schema() ComponentSchema {
	return ComponentSchema{
		ID:            ComponentID,
		LabelKey:      LabelKey,
		Category:      Category,
		Kind:          Kind,
		Palette:       false,
		PaletteInject: true,
		StyleMode:     "peer",
		PeerStyles:    []string{},
		Assets:        map[string]string{"css": "style.css", "js": "script.js"},
		Props: map[string]PropSchema{
			"tab": {
				Type:    "string",
				Default: "home",
				Trait:   "select",
				Options: []string{"home", "short", "art", "manga", "rank", "mine"},
			},
			"embed_search": {Type: "boolean", Default: false},
			"logo":         {Type: "image", Default: ""},
		},
		Context: ContextSchema{
			PageTypes: []string{"home", "list", "detail", "play", "member", "rank", "search"},
			Requires:  []string{"maccms", "user"},
		},
	}
}
