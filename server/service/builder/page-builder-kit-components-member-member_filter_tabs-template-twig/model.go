package memberfiltertabs

import "fmt"

// TabItem is one tab entry. For the fixed preset lists the Mid/Label/Lang are
// the v11 constants; for a custom items list they are the designer-provided
// values ({mid, label, lang}).
type TabItem struct {
	// Mid is the module filter id (0 = 全部, 1 = 视频, 2 = 小说, 3 = 专题,
	// 12 = 漫画); mid 0 links to the action with no query.
	Mid int `json:"mid,omitempty"`
	// Label is the visible tab text.
	Label string `json:"label,omitempty"`
	// Lang is the i18n key (e.g. string_all); a non-empty lang whose label
	// still matches the default zh text emits data-lang.
	Lang string `json:"lang,omitempty"`
}

// Props is the typed nested props object (p = props|default({})). ActiveMid and
// AriaLabel are pointers so that an explicit value (even 0 or "") is
// distinguished from "unset": the v11 template checks `p.active_mid is defined`
// and `p.aria_label is not defined` (not `|default`), so the legacy alias chain
// and the data-lang-aria-label hint depend on that distinction.
type Props struct {
	// Preset is p.preset (favs|plays); empty falls back to the legacy preset.
	Preset string `json:"preset,omitempty"`
	// ActiveMid is p.active_mid; nil means unset. It is only consulted when
	// preset is neither favs nor plays (the favs/plays branches use param.mid).
	ActiveMid *int `json:"active_mid,omitempty"`
	// Action is p.action (the link target, e.g. user/favs); empty falls back
	// to the legacy action, then the preset default.
	Action string `json:"action,omitempty"`
	// Items are p.items (custom tabs); a non-empty list overrides the preset
	// list. nil means unset (falls back to the legacy items).
	Items []TabItem `json:"items,omitempty"`
	// AriaLabel is p.aria_label; nil means unset (falls back to legacy, then
	// the default 筛选). When both p.aria_label and legacy aria_label are
	// undefined, the data-lang-aria-label="str_shaixuan" hint is emitted.
	AriaLabel *string `json:"aria_label,omitempty"`
	// Mod is p.mod (the member-tabs--<mod> modifier); empty falls back to the
	// legacy mod, then the preset.
	Mod string `json:"mod,omitempty"`
}

// Legacy mirrors the legacy top-level `with` variables the v11 template reads
// for backward compatibility (preset / active_mid / current / action / items /
// aria_label / mod). Each field is consulted only when the corresponding
// nested Props field is unset; for active_mid the legacy chain is
// active_mid → current → 0.
type Legacy struct {
	Preset    string    `json:"preset,omitempty"`
	ActiveMid *int      `json:"active_mid,omitempty"`
	Current   *int      `json:"current,omitempty"`
	Action    string    `json:"action,omitempty"`
	Items     []TabItem `json:"items,omitempty"`
	AriaLabel *string   `json:"aria_label,omitempty"`
	Mod       string    `json:"mod,omitempty"`
}

// intPtr returns a pointer to v, for building explicit-int props.
func intPtr(v int) *int { return &v }

// strPtr returns a pointer to v, for building explicit-string props.
func strPtr(v string) *string { return &v }

// DefaultProps returns the component.json props defaults, mirroring
// fixtures/default.json {preset: "favs", active_mid: 0}. Action/Items/AriaLabel
// /Mod are left unset; their effective values are resolved at render time.
func DefaultProps() Props {
	return Props{
		Preset:    PresetDefault,
		ActiveMid: intPtr(ActiveMidDefault),
	}
}

// DefaultAriaLabel is the effective default aria label, mirroring the
// template's `p.aria_label|default(aria_label|default('筛选'))`.
const DefaultAriaLabel = "筛选"

// AriaLabelLangKey is the data-lang-aria-label hint emitted only when neither
// props.aria_label nor the legacy aria_label is defined (the default Chinese
// 筛选 is localizable via str_shaixuan).
const AriaLabelLangKey = "str_shaixuan"

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer: a preset not in
// {favs, plays} is dropped (enum), and an active_mid below ActiveMidMin or
// above ActiveMidMax is dropped (number min/max). Both are data-loss signals,
// so they are reported as errors rather than silently clamped. An empty preset
// is valid here — the template treats it as the custom branch (no preset list)
// and falls back to the default action.
func (p Props) Validate() error {
	if p.Preset != "" && p.Preset != PresetFavs && p.Preset != PresetPlays {
		return fmt.Errorf("member_filter_tabs: preset %q not in [%s, %s]", p.Preset, PresetFavs, PresetPlays)
	}
	if p.ActiveMid != nil {
		if *p.ActiveMid < ActiveMidMin || *p.ActiveMid > ActiveMidMax {
			return fmt.Errorf("member_filter_tabs: active_mid %d out of range [%d,%d]", *p.ActiveMid, ActiveMidMin, ActiveMidMax)
		}
	}
	return nil
}

// ModuleLabel is one mac_module_label(mid) result (mid 2 art / mid 12 manga).
type ModuleLabel struct {
	// Name is the module entry text (default 小说/漫画, or the renamed single
	// top-level category name).
	Name string `json:"name"`
	// Lang is the i18n key (string_art/string_manga); "" when the admin renamed
	// the module so no data-lang is attached.
	Lang string `json:"lang"`
}

// DefaultModuleLabel returns the kit defaults, mirroring PageBuilderMacBridge::
// macModuleLabel's default table for mid 2 / mid 12. Other mids yield an empty
// label (the v11 helper returns name/lang/type_id all empty for unknown mids).
func DefaultModuleLabel(mid int) ModuleLabel {
	switch mid {
	case 2:
		return ModuleLabel{Name: "小说", Lang: "string_art"}
	case 12:
		return ModuleLabel{Name: "漫画", Lang: "string_manga"}
	default:
		return ModuleLabel{}
	}
}

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with the kit defaults: the default user/* URLs, the default
// module labels, and the default i18n key resolution.
type Resolvers struct {
	// URL resolves mac_url(action, {mid}) (v11 mac_url). It receives the
	// resolved action string and the tab mid (0 = no query). nil = use
	// DefaultURL.
	URL func(action string, mid int) string
	// ModuleLabel resolves mac_module_label(mid) (v11 PageBuilderMacBridge).
	// nil = use DefaultModuleLabel.
	ModuleLabel func(mid int) ModuleLabel
	// I18nKey resolves mac_i18n_key(text, key) (v11 PageBuilderMacBridge).
	// nil = use DefaultI18nKey.
	I18nKey func(text, key string) string
}

// Config is the full render input for member_filter_tabs: the nested designer
// props, the legacy top-level aliases, the request param.mid and the shared
// resolvers.
type Config struct {
	Props  Props  `json:"props"`
	Legacy Legacy `json:"legacy,omitempty"`
	// ParamMid is param.mid (the URL query mid, already coerced to an int by
	// the SSR layer). It is the active-tab source for the favs/plays presets.
	ParamMid int `json:"param_mid,omitempty"`
	// Resolvers are the shared mac_* helpers.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (favs,
// active_mid 0), no legacy aliases, param.mid 0 and no resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
	}
}
