package bottomnav

import (
	"embed"
	"html/template"
	"io"
	"regexp"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// iconByID mirrors template.twig's icon_by_id map: the default icon for a
// semantic id when the item has no explicit icon.
var iconByID = map[string]string{
	"home": "home", "video": "video", "vod": "video", "catalog": "video",
	"novel": "book", "art": "book", "manga": "manga", "discover": "compass",
	"me": "user",
}

// labelLangsByID mirrors template.twig's label_langs_by_id: for a semantic id,
// the list of [i18n key, Chinese text] pairs used to auto-derive the lang key.
var labelLangsByID = map[string][][2]string{
	"home":    {{"string_home", "首页"}},
	"video":   {{"string_vod", "视频"}},
	"vod":     {{"string_vod", "视频"}},
	"catalog": {{"string_vod", "视频"}},
	"novel":   {{"string_art", "小说"}},
	"art":     {{"string_art", "小说"}},
	"manga":   {{"string_manga", "漫画"}},
	"me":      {{"string_hy", "会员"}, {"string_mac_hyzx", "会员中心"}},
}

// i18nZh is the kit language-pack default Chinese text for the lang keys
// bottom_nav uses, mirroring mac_i18n_key's pbZhString lookups. The full kit
// dictionary is an SSR concern; only the keys this component can emit are
// listed here.
var i18nZh = map[string]string{
	"string_home":           "首页",
	"string_vod":            "视频",
	"string_art":            "小说",
	"string_manga":          "漫画",
	"string_hy":             "会员",
	"string_mac_hyzx":       "会员中心",
	"bottom_nav_menu_label": "菜单",
}

// renderItem is the per-item template data model.
type renderItem struct {
	Href      string // href, escaped for URL context by html/template
	Target    bool   // adds target=_blank rel=noopener noreferrer (me + external)
	ItemID    string // data-pb-bottom-nav-item
	IconClass string // the icon name for pb-bottom-nav__icon--<icon>
	Label     string
	Lang      string // data-lang key; "" when not attached
}

// view is the template data model.
type view struct {
	Count int // --pb-bnav-n, clamped to [1,6]
	Items []renderItem
}

// Render executes the bottom_nav template into w for cfg. It mirrors the v11
// template: empty items fall back to the five defaults, the count is clamped
// to [1,6] and the list sliced to six, ids/icons/hrefs/labels are resolved and
// coerced exactly like template.twig, and every field is escaped contextually
// by html/template (including href URL neutralization). It performs no I/O
// beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `props|default({})` / `items|default([])` / `maccms.*|default`
// chains and the always-resolved mac_url / mac_module_label calls.
func normalizeConfig(cfg Config) Config {
	if len(cfg.Props.Items) == 0 {
		cfg.Props.Items = DefaultItems()
	}
	if cfg.Context.Path == "" {
		cfg.Context.Path = "/"
	}
	def := DefaultRoutes()
	if cfg.Routes.VodIndex == "" {
		cfg.Routes.VodIndex = def.VodIndex
	}
	if cfg.Routes.ArtIndex == "" {
		cfg.Routes.ArtIndex = def.ArtIndex
	}
	if cfg.Routes.MangaIndex == "" {
		cfg.Routes.MangaIndex = def.MangaIndex
	}
	if cfg.Routes.RankIndex == "" {
		cfg.Routes.RankIndex = def.RankIndex
	}
	if cfg.Routes.UserIndex == "" {
		cfg.Routes.UserIndex = def.UserIndex
	}
	defML := DefaultModuleLabels()
	if cfg.ModuleLabels.Art.Name == "" {
		cfg.ModuleLabels.Art = defML.Art
	}
	if cfg.ModuleLabels.Manga.Name == "" {
		cfg.ModuleLabels.Manga = defML.Manga
	}
	return cfg
}

func buildView(cfg Config) view {
	items := cfg.Props.Items
	n := len(items)
	if n < 1 {
		n = 1
	}
	if n > 6 {
		n = 6
	}
	if len(items) > 6 {
		items = items[:6]
	}

	out := make([]renderItem, 0, len(items))
	for _, it := range items {
		out = append(out, resolveItem(it, cfg))
	}
	return view{Count: n, Items: out}
}

// resolveItem mirrors one iteration of template.twig's `{% for item in
// items|slice(0, 6) %}` block.
func resolveItem(it Item, cfg Config) renderItem {
	iid := trim(it.ID)
	if iid == "" {
		iid = "custom"
	}

	labelRaw := trim(it.Label)
	labelLang := trim(it.Lang)

	// Auto-derive the lang key from the id's known label pairs: only when the
	// label is empty or equals the known Chinese text (so a designer label is
	// never given a key that i18n would overwrite on load).
	if labelLang == "" {
		for _, pair := range labelLangsByID[iid] {
			if labelRaw == "" || labelRaw == pair[1] {
				labelLang = pair[0]
				if labelRaw == "" {
					labelRaw = pair[1]
				}
				break
			}
		}
	}
	if labelRaw == "" {
		labelLang = "bottom_nav_menu_label"
		labelRaw = "菜单"
	}
	label := labelRaw

	// The default 小说 / 漫画 entry follows the admin top-level category rename.
	switch labelLang {
	case "string_art":
		label = cfg.ModuleLabels.Art.Name
		labelLang = cfg.ModuleLabels.Art.Lang
	case "string_manga":
		label = cfg.ModuleLabels.Manga.Name
		labelLang = cfg.ModuleLabels.Manga.Lang
	}

	icon := trim(it.Icon)
	if icon == "" {
		if v, ok := iconByID[iid]; ok {
			icon = v
		}
	}
	if _, ok := allowedIcons[icon]; !ok {
		icon = "home"
	}

	hrefRaw := trim(it.Href)
	if hrefRaw == "/" {
		hrefRaw = ""
	}

	return renderItem{
		Href:      resolveHref(iid, hrefRaw, cfg),
		Target:    iid == "me" && cfg.Context.UserAuthExternalURL != "",
		ItemID:    iid,
		IconClass: icon,
		Label:     label,
		Lang:      dataLang(label, labelLang),
	}
}

// resolveHref mirrors template.twig lines 79-96: an explicit href wins; a bare
// "/" was already normalized to ""; otherwise the id's default route is used
// and an unknown custom id links to "#".
func resolveHref(iid, hrefRaw string, cfg Config) string {
	if hrefRaw != "" {
		return hrefRaw
	}
	switch iid {
	case "home":
		return cfg.Context.Path
	case "video", "vod", "catalog":
		return cfg.Routes.VodIndex
	case "novel", "art":
		return cfg.Routes.ArtIndex
	case "manga":
		return cfg.Routes.MangaIndex
	case "discover":
		return cfg.Routes.RankIndex
	case "me":
		if cfg.Context.UserAuthExternalURL != "" {
			return cfg.Context.UserAuthExternalURL
		}
		return cfg.Routes.UserIndex
	default:
		return "#"
	}
}

// dataLang reproduces the template's `{% if label_lang and mac_i18n_key(label,
// label_lang) %}` guard: attach the lang key only when the label still equals
// the dictionary's default Chinese text for that key.
func dataLang(label, labelLang string) string {
	if macI18nKey(label, labelLang) != "" {
		return labelLang
	}
	return ""
}

// macI18nKey mirrors v11 PageBuilderMacBridge::macI18nKey for the lang-key
// subset bottom_nav can emit.
func macI18nKey(text, key string) string {
	key = trim(key)
	if key == "" {
		return ""
	}
	text = trim(text)
	if text == "" {
		return key
	}
	zh, ok := i18nZh[key]
	if !ok {
		if text == key {
			return key
		}
		return ""
	}
	if text == zh {
		return key
	}
	if strings.Contains(zh, "%s") {
		re := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(zh), "%s", ".*") + "$")
		if re.MatchString(text) {
			return key
		}
	}
	return ""
}
