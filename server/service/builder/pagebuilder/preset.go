package pagebuilder

import (
	"encoding/json"
	"strings"
)

// DefaultPresetID mirrors v11 ThemePreset::DEFAULT_ID.
const DefaultPresetID = "preset-clean"

// presetCatalog mirrors v11 ThemePreset::CATALOG.
var presetCatalog = []string{"preset-clean", "preset-sidebar", "preset-np2"}

// PresetCatalog returns the preset id list (a defensive copy).
func PresetCatalog() []string {
	return append([]string(nil), presetCatalog...)
}

// NormalizePresetID mirrors v11 ThemePreset::normalizeId: lowercase + trim, and
// anything empty or outside the catalog collapses to the default preset.
func NormalizePresetID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, c := range presetCatalog {
		if id == c {
			return id
		}
	}
	return DefaultPresetID
}

// SwatchFor mirrors v11 ThemePreset::swatchFor.
func SwatchFor(id string) string {
	switch NormalizePresetID(id) {
	case "preset-sidebar":
		return "nav"
	case "preset-np2":
		return "np2"
	default:
		return "clean"
	}
}

// DefaultSchemeForPreset mirrors v11 ThemePreset::defaultSchemeForPreset: the
// preset's default_scheme, or "indigo".
func DefaultSchemeForPreset(id string) string {
	s, ok := presetDefaultScheme[NormalizePresetID(id)]
	if !ok || s == "" {
		return "indigo"
	}
	return s
}

// ShellModeFor mirrors v11 ThemePreset::shellModeFor: the preset's shell_mode,
// or "thin".
func ShellModeFor(id string) string {
	s, ok := presetShellMode[NormalizePresetID(id)]
	if !ok || s == "" {
		return "thin"
	}
	return s
}

// ScaffoldFlags is the normalized preset scaffold configuration (v11
// ThemePreset::scaffoldFlags return shape).
type ScaffoldFlags struct {
	ListSidebarRank            bool
	DetailSidebarRank          bool
	HomeSidebarRank            bool
	ShellLeftNav               bool
	SiteHeaderChrome           string // "site_nav" or "app_top_chrome"
	HidePbFooter               bool
	HidePbBottomNav            bool
	UseNp2Tabbar               bool
	MangaHomeSpotlightShowHero bool
}

// presetScaffold holds the raw scaffold flags per preset (v11 preset.json
// `scaffold` sections). manga_home_spotlight_show_hero is tracked separately
// (presetSpotlightDisabled) because v11 defaults it to true unless the preset
// explicitly disables it.
var presetScaffold = map[string]ScaffoldFlags{
	"preset-clean":   {},
	"preset-sidebar": {ShellLeftNav: true},
	"preset-np2": {
		SiteHeaderChrome: "app_top_chrome",
		HidePbFooter:     true,
		HidePbBottomNav:  true,
		UseNp2Tabbar:     true,
	},
}

// presetSpotlightDisabled lists presets that explicitly set
// manga_home_spotlight_show_hero to false.
var presetSpotlightDisabled = map[string]struct{}{"preset-np2": {}}

// presetDefaultScheme holds the default_scheme per preset.
var presetDefaultScheme = map[string]string{
	"preset-np2": "midnight",
}

// presetShellMode holds the shell_mode per preset (all thin).
var presetShellMode = map[string]string{
	"preset-clean":   "thin",
	"preset-sidebar": "thin",
	"preset-np2":     "thin",
}

// ScaffoldFlagsFor mirrors v11 ThemePreset::scaffoldFlags. The
// manga_home_spotlight_show_hero flag defaults to true unless the preset
// explicitly disables it (v11 normalizeScaffold).
func ScaffoldFlagsFor(id string) ScaffoldFlags {
	f := presetScaffold[NormalizePresetID(id)]
	if f.SiteHeaderChrome != "app_top_chrome" {
		f.SiteHeaderChrome = "site_nav"
	}
	f.MangaHomeSpotlightShowHero = true
	if _, disabled := presetSpotlightDisabled[NormalizePresetID(id)]; disabled {
		f.MangaHomeSpotlightShowHero = false
	}
	return f
}

// HomepageSeed mirrors v11 ThemePreset::readHomepageSeed: parse the embedded
// homepage seed for the preset (falling back to default-homepage.json) into a
// fresh map. The bool is false when the seed cannot be parsed.
func HomepageSeed(id string) (map[string]any, bool) {
	raw := homepageSeedFor(NormalizePresetID(id))
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, false
	}
	return decoded, true
}

// routeSeedSlug mirrors v11 ThemePreset::routeSeedFile's slug derivation:
// normalize the route and replace "/" with "-".
func routeSeedSlug(route string) string {
	route = NormalizeRoute(route)
	if route == "" {
		return ""
	}
	return strings.ReplaceAll(route, "/", "-")
}

// RouteSeedFile mirrors v11 ThemePreset::routeSeedFile: returns the route seed
// slug (route with "/" replaced by "-") when an embedded single-page seed
// exists for the route, else "". Per-preset route seeds are not embedded, so
// only the shared presets/_shared/<slug>.json seeds are consulted (v11 falls
// back to the shared file the same way when the preset-package file is absent).
func RouteSeedFile(route string) string {
	slug := routeSeedSlug(route)
	if slug == "" {
		return ""
	}
	if _, ok := routeSeedRaw(slug); !ok {
		return ""
	}
	return slug
}

// ReadRouteSeed mirrors v11 ThemePreset::readRouteSeed: parse the embedded
// single-page seed (presets/_shared/<route-slug>.json) into a fresh map. The
// bool is false when no seed exists for the route.
func ReadRouteSeed(route string) (map[string]any, bool) {
	slug := routeSeedSlug(route)
	if slug == "" {
		return nil, false
	}
	raw, ok := routeSeedRaw(slug)
	if !ok {
		return nil, false
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, false
	}
	return decoded, true
}

// MergeShellCssContent mirrors v11 ThemePreset::mergeShellCssContent: the base
// pb-shell CSS followed by the per-preset shell CSS under a comment separator.
// The bool is false when either part is missing.
func MergeShellCssContent(id string) (string, bool) {
	id = NormalizePresetID(id)
	base, ok := pbShellBase()
	if !ok {
		return "", false
	}
	preset, ok := pbShellPresetCss(id)
	if !ok {
		return "", false
	}
	return base + "\n/* preset: " + id + " */\n" + preset, true
}

// PresetMeta is one preset catalog entry (v11 ThemePreset::presetsForApi wire
// shape). Label and Desc are empty in this slice: they are i18n-derived
// (`lang('theme_design.preset.<slug>')`) and belong to themedesign/integrator.
type PresetMeta struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Desc     string `json:"desc"`
	Swatch   string `json:"swatch"`
	Selected bool   `json:"selected"`
}

// PresetsForApi mirrors v11 ThemePreset::presetsForApi: the preset catalog with
// swatch and selected flags. The i18n label/desc are left empty (out of scope
// of this pure slice).
func PresetsForApi(currentPresetID string) []PresetMeta {
	current := NormalizePresetID(currentPresetID)
	out := make([]PresetMeta, 0, len(presetCatalog))
	for _, id := range presetCatalog {
		out = append(out, PresetMeta{
			ID:       id,
			Label:    "",
			Desc:     "",
			Swatch:   SwatchFor(id),
			Selected: id == current,
		})
	}
	return out
}
