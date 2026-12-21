package channelstrip

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the channel_strip template. Every dynamic value is escaped
// contextually by html/template (chip names in text context, chip/icon URLs in
// URL context), so a hostile type_name or URL cannot inject markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// chipView is one resolved channel chip (a second-level or top-level category)
// shared by the desktop chips, the mobile tabs and the overlay panel grid.
type chipView struct {
	Name string // visible text (escaped by html/template)
	URL  string // resolved mac_url_type href (URL-escaped by html/template)
	On   bool   // current category highlight (cur_type == type_id)
}

// view is the template data model.
type view struct {
	Compact   bool
	ShowIcons bool
	ShowMore  bool
	ShowLive  bool
	ShowGbook bool
	ShowMap   bool

	HomeHref string
	PanelID  string

	HotOn   bool
	RankOn  bool
	MangaOn bool
	ArtOn   bool
	TopicOn bool
	HomeOn  bool
	LiveOn  bool
	GbookOn bool

	HotIcon   template.HTML
	RankIcon  template.HTML
	MangaIcon template.HTML
	ArtIcon   template.HTML
	TopicIcon template.HTML

	Routes       Routes
	ModuleLabels ModuleLabels

	Chips []chipView
}

// Render executes the channel_strip template into w for cfg. It mirrors the
// v11 template: the props default chain is applied, the chip selection is
// resolved (type_ids → theme-design navbar → top-level fallback), the current
// highlight flags are computed from the maccms/obj context, and every dynamic
// value is escaped by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains and the always-resolved mac_* calls.
func normalizeConfig(cfg Config) Config {
	if cfg.Context.Path == "" {
		cfg.Context.Path = "/"
	}
	def := DefaultRoutes()
	if cfg.Routes.VodLast == "" {
		cfg.Routes.VodLast = def.VodLast
	}
	if cfg.Routes.RankIndex == "" {
		cfg.Routes.RankIndex = def.RankIndex
	}
	if cfg.Routes.MangaIndex == "" {
		cfg.Routes.MangaIndex = def.MangaIndex
	}
	if cfg.Routes.ArtIndex == "" {
		cfg.Routes.ArtIndex = def.ArtIndex
	}
	if cfg.Routes.TopicIndex == "" {
		cfg.Routes.TopicIndex = def.TopicIndex
	}
	if cfg.Routes.LiveShow == "" {
		cfg.Routes.LiveShow = def.LiveShow
	}
	if cfg.Routes.GbookIndex == "" {
		cfg.Routes.GbookIndex = def.GbookIndex
	}
	if cfg.Routes.MapIndex == "" {
		cfg.Routes.MapIndex = def.MapIndex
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

// effectiveChipLimit applies the template's chip_limit chain:
// props.chip_limit (non-zero) → theme-design channel_chip_limit → 11.
func effectiveChipLimit(cfg Config) int {
	if cfg.Props.ChipLimit > 0 {
		return cfg.Props.ChipLimit
	}
	if cfg.ThemeDesign.ChannelChipLimit >= ChipLimitMin && cfg.ThemeDesign.ChannelChipLimit <= ChipLimitMax {
		return cfg.ThemeDesign.ChannelChipLimit
	}
	return ChipLimitDefault
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_* toggles.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func buildView(cfg Config) view {
	compact := cfg.Props.Compact
	showIcons := effectiveBool(cfg.Props.ShowIcons, true)
	showMore := effectiveBool(cfg.Props.ShowMore, true)
	showLive := effectiveBool(cfg.Props.ShowLive, false)
	showGbook := effectiveBool(cfg.Props.ShowGbook, true)
	showMap := effectiveBool(cfg.Props.ShowMap, true)
	chipLimit := effectiveChipLimit(cfg)

	curMid := cfg.Context.Mid
	curAid := cfg.Context.Aid
	curType := cfg.Context.TypeID
	if curType == 0 {
		curType = cfg.Context.ParamID
	}

	panelID := "channel-panel-home"
	if compact {
		panelID = "channel-panel-compact"
	}

	return view{
		Compact:   compact,
		ShowIcons: showIcons,
		ShowMore:  showMore,
		ShowLive:  showLive,
		ShowGbook: showGbook,
		ShowMap:   showMap,

		HomeHref: cfg.Context.Path,
		PanelID:  panelID,

		HotOn:   curAid == 10,
		RankOn:  curAid == 7,
		MangaOn: curMid == 12 || (curAid >= 120 && curAid < 130),
		ArtOn:   curMid == 2 || (curAid >= 20 && curAid < 30),
		TopicOn: curAid >= 30 && curAid < 40,
		HomeOn:  curAid == 1 && curType == 0,
		LiveOn:  curAid >= 130 && curAid < 140,
		GbookOn: curAid == 4,

		HotIcon:   desktopIcon("channel-hot"),
		RankIcon:  desktopIcon("channel-rank"),
		MangaIcon: desktopIcon("channel-manga"),
		ArtIcon:   desktopIcon("channel-art"),
		TopicIcon: desktopIcon("channel-topic"),

		Routes:       cfg.Routes,
		ModuleLabels: cfg.ModuleLabels,

		Chips: selectChips(cfg, chipLimit, curType),
	}
}

// desktopIcon returns the inline SVG body of one img-mode desktop icon as
// trusted HTML. The bytes are the byte-faithful v11 icons/*.svg static assets
// (never user input), so they are safe to render verbatim; currentColor then
// inherits the white icon color from the .bili-channel__ico-bg wrapper.
func desktopIcon(name string) template.HTML {
	body, ok := IconSVG(name)
	if !ok {
		return ""
	}
	return template.HTML(body)
}

// selectChips mirrors the template's chip-selection block: honor the
// designer-bound type_ids, fall back to the theme-design navbar (second-level
// only), and finally fall back to the top-level categories of module 1 when the
// selection is empty or yields no second-level chip. The returned list is the
// final ordered chip list (already sliced to chip_limit).
func selectChips(cfg Config, chipLimit, curType int) []chipView {
	ids := cfg.Props.TypeIDs
	fromNavbar := false
	if len(ids) == 0 {
		ids = cfg.ThemeDesign.NavbarTypeIDs
		fromNavbar = true
	}

	if len(ids) > 0 {
		byID := make(map[int]TypeRow, len(cfg.Types))
		for _, t := range cfg.Types {
			byID[t.TypeID] = t
		}
		// _channel_ids: ids that resolve to a row and (when from the navbar)
		// are second-level categories (type_pid > 0).
		var channelIDs []int
		for _, id := range ids {
			t, ok := byID[id]
			if !ok {
				continue
			}
			if fromNavbar && t.TypePID <= 0 {
				continue
			}
			channelIDs = append(channelIDs, id)
		}
		// _chip_ids = _channel_ids|slice(0, chip_limit)
		if len(channelIDs) > chipLimit {
			channelIDs = channelIDs[:chipLimit]
		}
		// navbar 只勾了一级：回退到一级分类，不出空频道条
		if len(channelIDs) == 0 && fromNavbar {
			ids = nil
		} else {
			out := make([]chipView, 0, len(channelIDs))
			for _, id := range channelIDs {
				t := byID[id]
				out = append(out, chipView{Name: t.TypeName, URL: t.URL, On: curType == t.TypeID})
			}
			return out
		}
	}

	// _chip_types = mac_top_types(1, chip_limit)
	out := make([]chipView, 0, chipLimit)
	for i, t := range cfg.TopTypes {
		if i >= chipLimit {
			break
		}
		out = append(out, chipView{Name: t.TypeName, URL: t.URL, On: curType == t.TypeID})
	}
	return out
}
