package userplogpanel

// Row is one points-log entry (p in the template), assigned by the /user/plog
// controller. It is self-contained: this package imports no domain model. The
// v11 UserCenterPages::plog() + LegacyUserService::plogList() build each row as
// {plog_id, user_id, user_id_1, plog_type, plog_points, plog_type_text,
// plog_remarks, plog_time, user_name, order_status} — this package reads only
// the four fields the template consumes.
type Row struct {
	// PlogType is p.plog_type (the v10 numeric code, 1..16 in the v11 labels;
	// other/legacy codes render an empty title).
	PlogType int `json:"plog_type"`
	// PlogPoints is p.plog_points (the signed points value — /user/plog hands
	// a signed value per issue #1627).
	PlogPoints int `json:"plog_points"`
	// PlogRemarks is p.plog_remarks (the human remark; when non-empty it
	// overrides the type label as the row title).
	PlogRemarks string `json:"plog_remarks"`
	// PlogTime is p.plog_time (unix seconds). 0 = unset (renders an empty
	// mac_day text and the epoch datetime attribute).
	PlogTime int64 `json:"plog_time"`
}

// Paging mirrors the __PAGING__ object (PageBuilderMacPaging::pageParam) the
// template reads. It carries only the fields the template consumes; the
// page_num_min / page_num_max keys the pager also emits are unused here.
type Paging struct {
	// RecordTotal is record_total (drives the pager visibility).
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

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with an empty bridge: the clean "/user/plog" URL default, and
// UTC date formatting.
type Resolvers struct {
	// URL mirrors mac_url('user/plog', {filter}). It receives the resolved
	// filter value ("" / "income" / "expense") and returns the tab href. nil
	// = use DefaultURL.
	URL func(filter string) string
	// DayFmt mirrors mac_day (the visible date text, "Y-m-d H:i:s"). nil uses
	// the UTC default; a 0 timestamp yields "".
	DayFmt func(unix int64) string
	// ISOFmt mirrors Twig `|date('c')` (the <time datetime>). nil uses the UTC
	// RFC3339-with-offset default.
	ISOFmt func(unix int64) string
}

// Config is the full render input for user_plog_panel: the designer props
// (empty), the controller-assigned list / __PAGING__ / param.filter, and the
// resolvers for the SSR/shared concerns.
type Config struct {
	Props Props `json:"props"`
	// Filter is param.filter ("" / "income" / "expense"), trimmed by Render;
	// it drives the active tab highlight.
	Filter string `json:"filter,omitempty"`
	// Rows is list.
	Rows []Row `json:"list"`
	// Paging is __PAGING__.
	Paging Paging `json:"__paging__"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), no
// filter, no rows, zero paging, and nil resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
	}
}
