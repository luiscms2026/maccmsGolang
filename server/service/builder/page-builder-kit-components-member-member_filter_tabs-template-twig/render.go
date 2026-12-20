package memberfiltertabs

import (
	"embed"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the member_filter_tabs template. Every dynamic value is escaped
// contextually by html/template (tab labels in text context, hrefs in URL
// context, mod/aria/lang in attribute context), so a hostile label, mod,
// aria_label or URL cannot inject markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// tabView is one resolved tab for the template.
type tabView struct {
	Href  string // resolved mac_url(action, mid) href (URL-escaped)
	On    bool   // active tab highlight (is-on + aria-current="page")
	Lang  string // data-lang key; "" = no data-lang attribute
	Label string // visible text (escaped by html/template)
}

// view is the template data model.
type view struct {
	Mod      string // member-tabs--<mod> modifier; "" = no modifier
	AriaLang string // data-lang-aria-label key; "" = no hint
	Aria     string // aria-label text
	Tabs     []tabView
}

// Render executes the member_filter_tabs template into w for cfg. It mirrors
// the v11 template: the props default chain and legacy aliases are applied,
// the preset tab list (or custom items) is resolved, the active tab is computed
// (param.mid for favs/plays, active_mid otherwise), each tab's href/data-lang
// is derived, and every dynamic value is escaped by html/template. It performs
// no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	preset := effectivePreset(cfg.Props, cfg.Legacy)
	active := effectiveActiveMid(cfg.Props, cfg.Legacy, cfg.ParamMid, preset)
	action := effectiveAction(cfg.Props, cfg.Legacy, preset)
	mod := effectiveMod(cfg.Props, cfg.Legacy, preset)
	aria, ariaLang := effectiveAria(cfg.Props, cfg.Legacy)

	art := moduleLabel(cfg.Resolvers, 2)
	manga := moduleLabel(cfg.Resolvers, 12)
	items := resolveItems(cfg.Props, cfg.Legacy, preset, art, manga)

	tabs := make([]tabView, 0, len(items))
	for _, it := range items {
		tabs = append(tabs, buildTab(it, action, active, cfg.Resolvers))
	}

	return view{Mod: mod, AriaLang: ariaLang, Aria: aria, Tabs: tabs}
}

// effectivePreset mirrors p.preset falling back to the legacy preset, then to empty.
func effectivePreset(p Props, l Legacy) string {
	if p.Preset != "" {
		return p.Preset
	}
	return l.Preset
}

// effectiveActiveMid mirrors the template's active computation:
//   - favs/plays → param.mid (URL-driven, never the compiled active_mid);
//   - otherwise → p.active_mid → legacy active_mid → legacy current → 0.
func effectiveActiveMid(p Props, l Legacy, paramMid int, preset string) int {
	if preset == PresetFavs || preset == PresetPlays {
		return paramMid
	}
	if p.ActiveMid != nil {
		return *p.ActiveMid
	}
	if l.ActiveMid != nil {
		return *l.ActiveMid
	}
	if l.Current != nil {
		return *l.Current
	}
	return 0
}

// effectiveAction mirrors `p.action|default(action|default(<preset default>))`.
func effectiveAction(p Props, l Legacy, preset string) string {
	if p.Action != "" {
		return p.Action
	}
	if l.Action != "" {
		return l.Action
	}
	switch preset {
	case PresetFavs:
		return "user/favs"
	case PresetPlays:
		return "user/plays"
	default:
		return "user/index"
	}
}

// effectiveMod mirrors `p.mod|default(mod|default(_preset))`.
func effectiveMod(p Props, l Legacy, preset string) string {
	if p.Mod != "" {
		return p.Mod
	}
	if l.Mod != "" {
		return l.Mod
	}
	return preset
}

// effectiveAria mirrors `p.aria_label|default(aria_label|default('筛选'))` and
// the `_aria_lang` computation. The data-lang-aria-label hint is emitted only
// when BOTH props.aria_label and the legacy aria_label are undefined (the
// default Chinese 筛选 is then localizable via str_shaixuan).
func effectiveAria(p Props, l Legacy) (aria, ariaLang string) {
	if p.AriaLabel != nil {
		if *p.AriaLabel != "" {
			return *p.AriaLabel, ""
		}
		return DefaultAriaLabel, ""
	}
	if l.AriaLabel != nil {
		if *l.AriaLabel != "" {
			return *l.AriaLabel, ""
		}
		return DefaultAriaLabel, ""
	}
	return DefaultAriaLabel, AriaLabelLangKey
}

// resolveItems mirrors the template's item resolution: a non-empty custom list
// (props.items, then legacy items) overrides the preset list; otherwise the
// favs/plays fixed lists are returned; any other preset yields an empty list.
func resolveItems(p Props, l Legacy, preset string, art, manga ModuleLabel) []TabItem {
	custom := p.Items
	if custom == nil {
		custom = l.Items
	}
	if len(custom) > 0 {
		return custom
	}
	switch preset {
	case PresetFavs:
		return []TabItem{
			{Mid: 0, Label: "全部", Lang: "string_all"},
			{Mid: 1, Label: "视频", Lang: "string_vod"},
			{Mid: 2, Label: art.Name, Lang: art.Lang},
			{Mid: 3, Label: "专题", Lang: "string_topic"},
			{Mid: 12, Label: manga.Name, Lang: manga.Lang},
		}
	case PresetPlays:
		return []TabItem{
			{Mid: 0, Label: "全部", Lang: "string_all"},
			{Mid: 1, Label: "视频", Lang: "string_vod"},
			{Mid: 2, Label: art.Name, Lang: art.Lang},
			{Mid: 12, Label: manga.Name, Lang: manga.Lang},
		}
	default:
		return nil
	}
}

// buildTab derives one tab view: mid 0 → action URL with no query, mid > 0 →
// action URL with ?mid=N; data-lang is emitted only for a non-empty lang whose
// label still passes mac_i18n_key.
func buildTab(it TabItem, action string, active int, r *Resolvers) tabView {
	href := url(r, action, it.Mid)
	lang := ""
	if it.Lang != "" && i18nKey(r, it.Label, it.Lang) != "" {
		lang = it.Lang
	}
	return tabView{Href: href, On: active == it.Mid, Lang: lang, Label: it.Label}
}

// url resolves mac_url(action, {mid}) via the resolver; a nil resolver falls
// back to DefaultURL.
func url(r *Resolvers, action string, mid int) string {
	if r != nil && r.URL != nil {
		return r.URL(action, mid)
	}
	return DefaultURL(action, mid)
}

// DefaultURL returns the kit default tab href, mirroring v11 mac_url for the
// user/* fixed routes: "/user/favs" (no query) and "/user/favs?mid=N" when mid
// is positive (the v11 clean() drops empty values, so mid 0 yields no query).
func DefaultURL(action string, mid int) string {
	base := "/" + strings.Trim(action, "/")
	if mid <= 0 {
		return base
	}
	return base + "?mid=" + strconv.Itoa(mid)
}

// moduleLabel resolves mac_module_label(mid) via the resolver; a nil resolver
// falls back to DefaultModuleLabel.
func moduleLabel(r *Resolvers, mid int) ModuleLabel {
	if r != nil && r.ModuleLabel != nil {
		return r.ModuleLabel(mid)
	}
	return DefaultModuleLabel(mid)
}

// i18nKey resolves mac_i18n_key(text, key) via the resolver; a nil resolver
// falls back to DefaultI18nKey.
func i18nKey(r *Resolvers, text, key string) string {
	if r != nil && r.I18nKey != nil {
		return r.I18nKey(text, key)
	}
	return DefaultI18nKey(text, key)
}

// DefaultI18nKey mirrors v11 PageBuilderMacBridge::macI18nKey for the zh
// strings known to this component (string_all/string_vod/string_topic/
// string_art/string_manga). The full strings_zh.properties lookup is a shared
// SSR concern, injected through Resolvers.I18nKey.
func DefaultI18nKey(text, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return key
	}
	zh, known := pbZhString(key)
	if !known {
		if text == key {
			return key
		}
		return ""
	}
	if text == zh {
		return key
	}
	if strings.Contains(zh, "%s") {
		re := "^" + strings.ReplaceAll(regexp.QuoteMeta(zh), "%s", ".*") + "$"
		if regexp.MustCompile(re).MatchString(text) {
			return key
		}
	}
	return ""
}

// pbZhString is the minimal mac_i18n_key zh lookup for the keys this component
// can reference. The full strings_zh.properties map is a shared SSR concern.
func pbZhString(key string) (string, bool) {
	switch key {
	case "string_all":
		return "全部", true
	case "string_vod":
		return "视频", true
	case "string_topic":
		return "专题", true
	case "string_art":
		return "小说", true
	case "string_manga":
		return "漫画", true
	default:
		return "", false
	}
}
