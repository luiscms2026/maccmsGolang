package favslisttemplate

// Item is the resolved fav content object (u.data), flattened by the SSR/theme
// bridge. It is self-contained: this package imports no domain model. The v11
// UserRecordMemberTwigService builds u.data as
// {id, name, pic, link, type:{type_id,type_name,link}} — this package reads
// only the fields the template consumes.
type Item struct {
	// Link is item.link (the resolved content URL). Empty falls back to the
	// v11 literal href="javascript:;".
	Link string `json:"link"`
	// Name is item.name (the content title). Empty marks a removed/unknown
	// fav ("内容已下架" / content_removed).
	Name string `json:"name"`
	// Pic is item.pic (the cover URL; the SSR bridge already resolved it via
	// mac_url_img, and the template's lazy_img applies mac_url_img again — an
	// idempotent re-resolution — through the ImgURL resolver).
	Pic string `json:"pic"`
	// TypeID is item.type.type_id (used by mac_type_cover for mids 1/2/12).
	TypeID int `json:"type_id"`
	// TypeName is item.type.type_name (the flattened category name; empty falls
	// back to the module default tag).
	TypeName string `json:"type_name"`
}

// Row is one fav row (u in the template): the record identity (ulog_*) plus the
// resolved content object (data).
type Row struct {
	// UlogID is u.ulog_id (the user_record id, used by data-ulog-id and the
	// unfav button).
	UlogID int `json:"ulog_id"`
	// UlogMid is u.ulog_mid: 1 vod, 2 art/novel, 3 topic, 8 actor, 12 manga.
	UlogMid int `json:"ulog_mid"`
	// UlogTime is u.ulog_time (unix seconds). 0 = unset (renders an empty
	// mac_day text and the epoch datetime attribute).
	UlogTime int64 `json:"ulog_time"`
	// Data is u.data (the resolved content object).
	Data Item `json:"data"`
}

// Paging mirrors the __PAGING__ object (PageBuilderMacPaging::pageParam) the
// template reads. It carries only the fields the template consumes; the
// page_num_min / page_num_max keys the pager also emits are unused here.
type Paging struct {
	// RecordTotal is record_total (drives the count badges and the pager).
	RecordTotal int `json:"record_total"`
	// PageTotal is page_total (the pager renders only when > 1).
	PageTotal int `json:"page_total"`
	// PageCurrent is page_current (the "on" page number).
	PageCurrent int `json:"page_current"`
	// PageURL is page_url (the mac_url_page input with its PAGELINK
	// placeholder).
	PageURL string `json:"page_url"`
	// PageSp is page_sp (the data-page-sp attribute value).
	PageSp string `json:"page_sp"`
	// PagePrev / PageNext are the prev/next page numbers (the pager renders the
	// prev/next links only when non-zero).
	PagePrev int `json:"page_prev"`
	PageNext int `json:"page_next"`
	// PageNum is the page-number list (page_num).
	PageNum []int `json:"page_num"`
}

// ModuleLabel mirrors mac_module_label(mid) for the favs_list module-default
// type tag (mids 2 and 12 only).
type ModuleLabel struct {
	// Name is the module entry label (default 小说 / 漫画).
	Name string
	// Lang is the i18n key (default string_art / string_manga), empty when the
	// label was renamed via a single top-level category.
	Lang string
}

// DefaultModuleLabels are the v11 mac_module_label built-in defaults for the
// mids favs_list consults (PageBuilderMacBridge::macModuleLabel).
var DefaultModuleLabels = map[int]ModuleLabel{
	2:  {Name: "小说", Lang: "string_art"},
	12: {Name: "漫画", Lang: "string_manga"},
}

// TypeCover is the resolved category cover classification (v11
// TypeCover::forType / mac_type_cover). Only ratio/W/H/orient are read (the
// favs_list template uses orient for the portrait modifier and W/H for the
// aspect-ratio style).
type TypeCover struct {
	Ratio  string
	W      int
	H      int
	Orient string // "h" (w > h) or "v" (w <= h, incl. 1-1)
}

// Cover orientations (v11 TypeCover::orientFromWh: w > h -> h, otherwise v).
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// CoverResolver resolves the cover for a category type id (v11 mac_type_cover).
// It returns nil when the type has no configured cover. A nil CoverResolver
// means "no cover data available".
type CoverResolver func(typeID int) *TypeCover

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with an empty bridge: image unchanged, empty lazy placeholder,
// no cover, the built-in module-label defaults, UTC date formatting.
type Resolvers struct {
	// ImgURL mirrors mac_url_img. nil returns the trimmed value unchanged.
	ImgURL func(string) string
	// LazyPlaceholder mirrors mac_lazy_placeholder (the lazy <img> src). nil
	// returns "".
	LazyPlaceholder func() string
	// TypeCover mirrors mac_type_cover. nil = no cover data.
	TypeCover CoverResolver
	// ModuleLabel mirrors mac_module_label(mid) for mids 2/12. nil = the
	// DefaultModuleLabels.
	ModuleLabel func(mid int) ModuleLabel
	// DayFmt mirrors mac_day (the visible date text, "Y-m-d H:i:s"). nil uses
	// the UTC default; a 0 timestamp yields "".
	DayFmt func(unix int64) string
	// ISOFmt mirrors Twig `|date('c')` (the <time datetime>). nil uses the UTC
	// RFC3339-with-offset default.
	ISOFmt func(unix int64) string
}

// Config is the full render input for favs_list: the designer props (empty),
// the controller-assigned list / __PAGING__ / param.mid, the site home path
// (maccms.path) and the resolvers for the SSR/shared concerns.
type Config struct {
	Props  Props  `json:"props"`
	Rows   []Row  `json:"list"`
	Paging Paging `json:"__paging__"`
	// Path is maccms.path (the empty-state home href); empty defaults to "/".
	Path string `json:"path,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), no
// rows, zero paging, path "/", and nil resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
		Path:  "/",
	}
}
