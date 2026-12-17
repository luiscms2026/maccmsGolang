package pagebuilder

import "strings"

// This file ports the preset-application helpers SaveStep's `preset` /
// `preset_reset` / `homepage` branches consume (v11 ThemeDesignService
// mergePbDraftAttributes / applyHomepageSeed / bootstrapPbPagesConfig) plus the
// auth-modal config. They mutate only the draft `config` map passed in (which
// themedesign owns); they never touch any shared registry or storage.

// schemePresets mirrors v11 ThemeDesignSanitizer::schemePresets (the subset
// needed by mergePbDraftAttributes: the default_scheme -> colour tokens map).
var schemePresets = map[string]map[string]any{
	"indigo": {
		"accent": "#4f46e5", "accent_ink": "#ffffff", "bg": "#f4f6f9", "surface": "#ffffff",
		"surface_2": "#eef1f6", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e5e8ee",
	},
	"ocean": {
		"accent": "#0ea5e9", "accent_ink": "#ffffff", "bg": "#f3f7fb", "surface": "#ffffff",
		"surface_2": "#eaf2f9", "text": "#0f2233", "text_muted": "#5b7488", "border": "#dbe7f1",
	},
	"sunset": {
		"accent": "#f97316", "accent_ink": "#ffffff", "bg": "#fbf6f2", "surface": "#ffffff",
		"surface_2": "#f6ece3", "text": "#2a1d14", "text_muted": "#8a7160", "border": "#ecdfd3",
	},
	"forest": {
		"accent": "#16a34a", "accent_ink": "#ffffff", "bg": "#f3f8f4", "surface": "#ffffff",
		"surface_2": "#e9f2ec", "text": "#14241a", "text_muted": "#5c7466", "border": "#d7e7dc",
	},
	"rose": {
		"accent": "#e11d48", "accent_ink": "#ffffff", "bg": "#fbf3f5", "surface": "#ffffff",
		"surface_2": "#f6e7ec", "text": "#2a141b", "text_muted": "#8a6070", "border": "#ecd5dd",
	},
	"slate": {
		"accent": "#475569", "accent_ink": "#ffffff", "bg": "#f4f5f7", "surface": "#ffffff",
		"surface_2": "#eceef2", "text": "#1a1d23", "text_muted": "#6b7280", "border": "#e2e5ea",
	},
	"midnight": {
		"accent": "#e50914", "accent_ink": "#ffffff", "bg": "#0f1115", "surface": "#171a21",
		"surface_2": "#1e222b", "text": "#e8eaed", "text_muted": "#9aa0a8", "border": "#2a2f3a",
	},
}

// MergePbDraftAttributes mirrors v11 mergePbDraftAttributes: write the preset's
// id / shell mode / default colour scheme onto config.attributes. When the
// preset's default scheme differs from indigo and the draft's colour scheme is
// empty or still indigo, it also applies the scheme's colour tokens.
func MergePbDraftAttributes(config map[string]any, presetID string) {
	presetID = NormalizePresetID(presetID)
	attributes, _ := config["attributes"].(map[string]any)
	if attributes == nil {
		attributes = map[string]any{}
		config["attributes"] = attributes
	}
	attributes["preset_id"] = presetID
	attributes["pb_shell"] = ShellModeFor(presetID)

	schemeID := DefaultSchemeForPreset(presetID)
	cur := strings.TrimSpace(stringOf(attributes["color_scheme"]))
	if schemeID != "" && schemeID != "indigo" && (cur == "" || cur == "indigo") {
		if colors, ok := schemePresets[schemeID]; ok {
			attributes["color_scheme"] = schemeID
			attributes["colors"] = cloneMap(colors)
		}
	}
}

// ApplyHomepageSeed mirrors v11 applyHomepageSeed: sanitize the preset's
// homepage seed into config.homepage and config.pages["index/index"].
func ApplyHomepageSeed(config map[string]any, presetID string) {
	seed, ok := HomepageSeed(presetID)
	if !ok {
		return
	}
	merged := (&Sanitizer{}).SanitizeHomepageStep(map[string]any{"page": seed}, nil)
	if page, ok := merged["page"].(map[string]any); ok {
		config["homepage"] = mergeTopLevel(config["homepage"], merged)
		pages, _ := config["pages"].(map[string]any)
		if pages == nil {
			pages = map[string]any{}
			config["pages"] = pages
		}
		pages["index/index"] = page
	}
}

// BootstrapPbPagesConfig mirrors v11 bootstrapPbPagesConfig: scaffold every
// editable route, sanitize each page (homepage via the homepage sanitizer, other
// routes via sanitizePbPage) and write config.pages; index/index also updates
// config.homepage.
func BootstrapPbPagesConfig(config map[string]any, presetID string) {
	rawPages := (&Scaffolder{}).BuildEditablePagesConfig(presetID)
	if len(rawPages) == 0 {
		return
	}

	san := &Sanitizer{}
	pages := map[string]any{}
	for route, raw := range rawPages {
		page, _ := raw.(map[string]any)
		if route == "index/index" {
			merged := san.SanitizeHomepageStep(map[string]any{"page": page}, nil)
			if p, ok := merged["page"].(map[string]any); ok {
				pages[route] = p
				config["homepage"] = mergeTopLevel(config["homepage"], merged)
			}
			continue
		}
		pages[route] = san.SanitizePbPage(route, page)
	}
	config["pages"] = pages
}

// DefaultAuthModal returns a fresh copy of the kit default auth-modal config
// (v11 PageBuilderAuthModalConfig::defaults).
func DefaultAuthModal() map[string]any {
	return defaultAuthModal()
}

// MergeAuthModal merges stored auth-modal values over the kit defaults
// (v11 PageBuilderAuthModalConfig::merge).
func MergeAuthModal(stored map[string]any) map[string]any {
	return mergeAuthModal(stored)
}

// mergeTopLevel mirrors v11 `array_merge(arrayOf(config[key] ?? null), merged)`
// for a top-level config section: existing keys keep their value, merged keys
// (fresh values) win. It never mutates the existing value.
func mergeTopLevel(existing any, merged map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := existing.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	for k, v := range merged {
		out[k] = v
	}
	return out
}
