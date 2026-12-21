package channelstrip

import "fmt"

// Props is the typed channel_strip props (component.json "props" plus the
// runtime-injected type_ids). The five show_* fields are pointers so that an
// explicit false is distinguished from "unset": the v11 template uses
// `props.show_icons is defined ? props.show_icons : true` (not `|default`), so
// a designer can turn a toggle off while the absent key falls back to the
// default.
type Props struct {
	// Compact switches the nav to the compact layout (template.twig
	// `props.compact|default(false)`). A plain bool is sufficient: the default
	// is false and an explicit false is identical to it.
	Compact bool `json:"compact"`
	// ChipLimit is the chip count. 0 means "unset": the template falls back to
	// the theme-design channel_chip_limit, then to 11. The [3,20] bound is the
	// sanitizer's contract (Validate), not Render's (Render reproduces the
	// template's `|default` chain and uses any positive value verbatim).
	ChipLimit int `json:"chip_limit,omitempty"`
	// ShowIcons toggles the desktop icon row and the icon mobile tabs; nil
	// means unset (default true).
	ShowIcons *bool `json:"show_icons,omitempty"`
	// ShowMore toggles the "more" links row; nil means unset (default true).
	ShowMore *bool `json:"show_more,omitempty"`
	// ShowLive toggles the 直播 more link; nil means unset (default false).
	ShowLive *bool `json:"show_live,omitempty"`
	// ShowGbook toggles the 留言 more link; nil means unset (default true).
	ShowGbook *bool `json:"show_gbook,omitempty"`
	// ShowMap toggles the 地图 more link; nil means unset (default true).
	ShowMap *bool `json:"show_map,omitempty"`
	// TypeIDs is the designer-bound category id list (runtime-injected, not in
	// component.json). When non-empty it is used verbatim; when empty the
	// component falls back to the theme-design navbar.type_ids.
	TypeIDs []int `json:"type_ids,omitempty"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json props defaults (compact false,
// chip_limit 11, show_icons/show_more/show_gbook/show_map true, show_live
// false, type_ids empty), mirroring fixtures/default.json. The show_* pointers
// are non-nil so the defaults are concrete (as in the compiler's
// resolveChromeBlocks default merge).
func DefaultProps() Props {
	return Props{
		Compact:   false,
		ChipLimit: ChipLimitDefault,
		ShowIcons: boolPtr(true),
		ShowMore:  boolPtr(true),
		ShowLive:  boolPtr(false),
		ShowGbook: boolPtr(true),
		ShowMap:   boolPtr(true),
		TypeIDs:   nil,
	}
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer for chip_limit: a
// number below ChipLimitMin or above ChipLimitMax is dropped by the sanitizer
// (a data-loss signal), so it is reported as an error rather than silently
// clamped. Unset (0) chip_limit is valid here — the default chain applies it
// at render time, exactly like the template's `|default` chain. type_ids
// values must be positive integers (the bridge keeps only ctype_digit ids when
// resolving mac_type).
func (p Props) Validate() error {
	if p.ChipLimit < 0 {
		return fmt.Errorf("channel_strip: chip_limit must be >= 0, got %d", p.ChipLimit)
	}
	if p.ChipLimit > 0 && (p.ChipLimit < ChipLimitMin || p.ChipLimit > ChipLimitMax) {
		return fmt.Errorf("channel_strip: chip_limit %d out of range [%d,%d]", p.ChipLimit, ChipLimitMin, ChipLimitMax)
	}
	for i, id := range p.TypeIDs {
		if id <= 0 {
			return fmt.Errorf("channel_strip: type_ids[%d] must be a positive integer, got %d", i, id)
		}
	}
	return nil
}

// Context mirrors the maccms globals the template reads, plus the current
// content context (obj.type_id / param.id).
type Context struct {
	// Mid is maccms.mid (the current module id, e.g. 1 vod / 2 art / 12 manga).
	Mid int `json:"mid"`
	// Aid is maccms.aid (the current action id, used for the "on" highlights).
	Aid int `json:"aid"`
	// Path is maccms.path (the site base path, the home tab href).
	Path string `json:"path"`
	// PathTpl is maccms.path_tpl (the theme asset base URL). It is carried for
	// the SSR/theme bridge contract; the channel_strip desktop icons are inlined
	// SVG bodies and no longer read it.
	PathTpl string `json:"path_tpl"`
	// TypeID is obj.type_id (the current content's category id).
	TypeID int `json:"type_id"`
	// ParamID is param.id (the request category id fallback).
	ParamID int `json:"param_id"`
}

// ThemeDesign mirrors the mac_theme_design() slice the template reads:
// navbar.type_ids (the fallback category selection) and channel_chip_limit
// (the homepage channel_strip chip count, issue #1684).
type ThemeDesign struct {
	// NavbarTypeIDs is _design.navbar.type_ids.
	NavbarTypeIDs []int `json:"navbar_type_ids"`
	// ChannelChipLimit is _design.channel_chip_limit; 0 (or out of [3,20])
	// means unset (the template then falls back to 11).
	ChannelChipLimit int `json:"channel_chip_limit"`
}

// TypeRow is one resolved category row (the fields the template reads:
// type_id, type_name, type_pid and the resolved mac_url_type(t) href).
type TypeRow struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
	// TypePID is the parent id; second-level categories have TypePID > 0.
	TypePID int `json:"type_pid"`
	// URL is the resolved mac_url_type(t) target (SSR concern).
	URL string `json:"url"`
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

// ModuleLabels holds the two module entry labels the template reads.
type ModuleLabels struct {
	Art   ModuleLabel `json:"art"`
	Manga ModuleLabel `json:"manga"`
}

// Routes are the resolved mac_url() URLs the template links to for the fixed
// entries. The v11 macUrl() has a static table for these models, so the kit
// defaults below are the production values; the SSR may override them.
type Routes struct {
	VodLast    string `json:"vod_last"`    // mac_url('vod/last')
	RankIndex  string `json:"rank_index"`  // mac_url('label/rank')
	MangaIndex string `json:"manga_index"` // mac_url('manga/index')
	ArtIndex   string `json:"art_index"`   // mac_url('art/index')
	TopicIndex string `json:"topic_index"` // mac_url('topic/index')
	LiveShow   string `json:"live_show"`   // mac_url('live/show')
	GbookIndex string `json:"gbook_index"` // mac_url('gbook/index')
	MapIndex   string `json:"map_index"`   // mac_url('map/index')
}

// Config is the full render input for channel_strip: designer props plus the
// runtime maccms context, the theme-design slice, the resolved type rows
// (mac_type / mac_top_types), the resolved routes and the module entry labels.
type Config struct {
	Props        Props        `json:"props"`
	Context      Context      `json:"context"`
	ThemeDesign  ThemeDesign  `json:"theme_design"`
	Types        []TypeRow    `json:"types"`
	TopTypes     []TypeRow    `json:"top_types"`
	Routes       Routes       `json:"routes"`
	ModuleLabels ModuleLabels `json:"module_labels"`
}

// DefaultRoutes returns the kit default module URLs, mirroring the v11
// macUrl() static table.
func DefaultRoutes() Routes {
	return Routes{
		VodLast:    "/vod/last",
		RankIndex:  "/label/rank",
		MangaIndex: "/manga",
		ArtIndex:   "/art",
		TopicIndex: "/topic",
		LiveShow:   "/live",
		GbookIndex: "/gbook",
		MapIndex:   "/map",
	}
}

// DefaultModuleLabels returns the kit defaults, mirroring macModuleLabel's
// default table for mid 2 / mid 12.
func DefaultModuleLabels() ModuleLabels {
	return ModuleLabels{
		Art:   ModuleLabel{Name: "小说", Lang: "string_art"},
		Manga: ModuleLabel{Name: "漫画", Lang: "string_manga"},
	}
}

// DefaultConfig returns the kit defaults: the seven default props, a bare
// maccms context (path "/", empty path_tpl), an empty theme-design slice, no
// pre-resolved types and the default routes/labels.
func DefaultConfig() Config {
	return Config{
		Props:        DefaultProps(),
		Context:      Context{Path: "/"},
		ThemeDesign:  ThemeDesign{},
		Types:        nil,
		TopTypes:     nil,
		Routes:       DefaultRoutes(),
		ModuleLabels: DefaultModuleLabels(),
	}
}
