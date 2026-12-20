package section

import (
	"fmt"
	"io"
)

// Props is the typed section props (component.json "props" plus the
// runtime-only sort_aria). ShowMore is a pointer so an explicit false is
// distinguished from "unset": the v11 template uses
// `props.show_more is defined ? props.show_more : true` (not `|default`), so a
// designer can turn the 更多 link off while the absent key falls back to true.
type Props struct {
	// Title is the custom section title (default "").
	Title string `json:"title"`
	// TitleMode selects the title source: "custom" (Title) or "type_name"
	// (obj.type_name); empty falls back to "custom".
	TitleMode string `json:"title_mode"`
	// TitleKey is the i18n key for the title (default ""). When Title is empty
	// and TitleKey is set, the title text resolves to mac_lang_default(TitleKey)
	// and the title span carries data-lang.
	TitleKey string `json:"title_key"`
	// Icon selects the head icon ("" = none). See the Icon* constants.
	Icon string `json:"icon"`
	// Variant is "plain" or "card"; empty falls back to "plain".
	Variant string `json:"variant"`
	// MoreURL is the manual 更多 route (e.g. "vod/index", "art/show"); used
	// only when no link is derived from body[0]. Empty means "none".
	MoreURL string `json:"more_url"`
	// ShowMore toggles the 更多 link; nil means unset (default true).
	ShowMore *bool `json:"show_more,omitempty"`
	// HeadSort enables the sort nav: "" (none), "vod_show", "vod_index" or
	// "content_show".
	HeadSort string `json:"head_sort"`
	// SortRoute selects the sort-link URL builder: "index", "type" or "show";
	// empty falls back to "show".
	SortRoute string `json:"sort_route"`
	// SortAria is the runtime-only sort-nav aria-label (read by the template as
	// props.sort_aria but absent from component.json; empty = the default
	// "排序" with data-lang-aria-label="string_px"). Excluded from Schema().
	SortAria string `json:"sort_aria,omitempty"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json props defaults: title "", title_mode
// "custom", title_key "", icon "", variant "plain", more_url "", show_more true,
// head_sort "", sort_route "show", sort_aria unset. The ShowMore pointer is
// non-nil so the default is concrete.
func DefaultProps() Props {
	return Props{
		Title:     "",
		TitleMode: TitleModeCustom,
		TitleKey:  "",
		Icon:      "",
		Variant:   VariantPlain,
		MoreURL:   "",
		ShowMore:  boolPtr(true),
		HeadSort:  "",
		SortRoute: SortRouteShow,
		SortAria:  "",
	}
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer: a non-empty enum
// value outside the component.json values list is dropped by the sanitizer (a
// data-loss signal), so it is reported as an error rather than silently
// coerced. The empty string is always valid (it means "unset", and the
// `|default` chain applies the component.json default at render time) — the
// exception being icon/head_sort, whose values list already contains "".
func (p Props) Validate() error {
	if p.TitleMode != "" && !contains(TitleModeValues, p.TitleMode) {
		return fmt.Errorf("section: title_mode %q not in %v", p.TitleMode, TitleModeValues)
	}
	if p.Icon != "" && !contains(IconValues, p.Icon) {
		return fmt.Errorf("section: icon %q not in %v", p.Icon, IconValues)
	}
	if p.Variant != "" && !contains(VariantValues, p.Variant) {
		return fmt.Errorf("section: variant %q not in %v", p.Variant, VariantValues)
	}
	if p.HeadSort != "" && !contains(HeadSortValues, p.HeadSort) {
		return fmt.Errorf("section: head_sort %q not in %v", p.HeadSort, HeadSortValues)
	}
	if p.SortRoute != "" && !contains(SortRouteValues, p.SortRoute) {
		return fmt.Errorf("section: sort_route %q not in %v", p.SortRoute, SortRouteValues)
	}
	return nil
}

// Param mirrors the request params the template reads: param.by / param.order
// (the current sort key and direction) and the sort-carry params merged into
// every sort-link URL (state/area/year/lang/letter/class/version/wd/type/cate).
type Param struct {
	By      string `json:"by"`
	Order   string `json:"order"`
	State   string `json:"state"`
	Area    string `json:"area"`
	Year    string `json:"year"`
	Lang    string `json:"lang"`
	Letter  string `json:"letter"`
	Class   string `json:"class"`
	Version string `json:"version"`
	WD      string `json:"wd"`
	Type    string `json:"type"`
	Cate    string `json:"cate"`
}

// Context mirrors the maccms/obj/param globals the template reads.
type Context struct {
	// TypeName is obj.type_name (the title source for title_mode=type_name).
	TypeName string `json:"type_name"`
	// TypeID is obj.type_id (the current content's category id).
	TypeID int `json:"type_id"`
	// TypeMid is obj.type_mid (the type's module id; falls back to Mid, then 1).
	TypeMid int `json:"type_mid"`
	// Mid is maccms.mid (the current module id, the type_mid fallback).
	Mid int `json:"mid"`
	// PathTpl is maccms.path_tpl (the theme asset base URL; the head icon src is
	// PathTpl + "page-builder-components/section/icons/<name>.svg").
	PathTpl string `json:"path_tpl"`
	// Param are the request params (param.by/order and the sort-carry params).
	Param Param `json:"param"`
}

// TypeInfo is a resolved category row for mac_url_type (type_id / type_mid),
// used by the art/show more-link fallback (mac_top_types(2,1) first) and the
// sort-link URLs (obj.type_id / obj.type_mid).
type TypeInfo struct {
	TypeID  int `json:"type_id"`
	TypeMid int `json:"type_mid"`
}

// Block is one child block in the "body" slot, in the pagebuilder block JSON
// shape. The section template reads only the "component" key (to gate the
// more-link derivation) and hands each block opaquely to the shared block
// renderer (page_builder/block.twig) and the more-link macro
// (pb_section_more_url). A concrete map is used so the full block (including
// any "slots"/"id"/"label") passes through untouched.
type Block = map[string]any

// blockComponent returns the child block's "component" string, or "" when
// absent/not a string (the v11 `child.component is defined` check).
func blockComponent(b Block) string {
	c, _ := b["component"].(string)
	return c
}

// URLParams are the query params passed to mac_url / mac_url_type (the
// template's sort_carry merged with {by, order} and page reset to 1).
type URLParams struct {
	By      string `json:"by,omitempty"`
	Order   string `json:"order,omitempty"`
	Page    int    `json:"page,omitempty"`
	State   string `json:"state,omitempty"`
	Area    string `json:"area,omitempty"`
	Year    string `json:"year,omitempty"`
	Lang    string `json:"lang,omitempty"`
	Letter  string `json:"letter,omitempty"`
	Class   string `json:"class,omitempty"`
	Version string `json:"version,omitempty"`
	WD      string `json:"wd,omitempty"`
	Type    string `json:"type,omitempty"`
	Cate    string `json:"cate,omitempty"`
}

// Resolvers bundles the SSR/shared concerns the section template delegates to
// (the v11 mac_* helpers, the shared pb_section_more_url macro and the shared
// block renderer). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with empty data: no derived 更多 link, empty sort-link hrefs, no
// length-sort option, no i18n key resolution, and an empty body.
type Resolvers struct {
	// MoreURL resolves pb_section_more_url(child) for the first body child
	// (the v11 shared macro). nil = "" (no derived link).
	MoreURL func(child Block) string
	// URL resolves mac_url(route, params). nil = "" (empty href).
	URL func(route string, params URLParams) string
	// TypeURL resolves mac_url_type(typeInfo, params, route). nil = "".
	TypeURL func(t TypeInfo, params URLParams, route string) string
	// TopTypes resolves mac_top_types(mid, limit) (ordered). nil = nil.
	TopTypes func(mid, limit int) []TypeInfo
	// LengthSort resolves type_vod_length_sort(typeID): "hide", "episodes" or
	// "duration". nil = "hide" (no length-sort option).
	LengthSort func(typeID int) string
	// LangDefault resolves mac_lang_default(key) (the default text for an i18n
	// key). nil = "".
	LangDefault func(key string) string
	// I18nKey resolves mac_i18n_key(text, key): returns the key when known,
	// "" otherwise (controls the data-lang attribute). nil = "" (never).
	I18nKey func(text, key string) string
	// RenderChild renders one body child block via the shared
	// page_builder/block.twig include. It must write already-escaped HTML; the
	// section template injects its output verbatim. nil = render an empty body.
	RenderChild func(w io.Writer, child Block, path string) error
}

// Config is the full render input for section: the designer props, the runtime
// maccms/obj/param context, the body child blocks, the parent pb_path prefix
// and the shared resolvers.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Body      []Block    `json:"body,omitempty"`
	PBPath    string     `json:"pb_path,omitempty"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props defaults, a
// bare context, no body children and no resolvers (the body renders empty and
// no 更多/sort links are emitted).
func DefaultConfig() Config {
	return Config{
		Props:     DefaultProps(),
		Context:   Context{},
		Body:      nil,
		PBPath:    "",
		Resolvers: nil,
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
