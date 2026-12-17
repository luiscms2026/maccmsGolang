package public

import "time"

// ListItem is one public list row (v11 VodPublicService::formatListItem,
// app/common/service/VodPublicService.php:1224). The name/sub/remarks fields
// carry the requested-language value (with the default-language fallback when
// a non-default language lacks a translation); the *_fallback flags record
// that fallback.
type ListItem struct {
	ID       uint32 `json:"id"`
	TypeID   uint16 `json:"type_id"`
	TypeID1  uint16 `json:"type_id_1"`
	Name     string `json:"name"`
	NameFall bool   `json:"name_fallback"`
	Sub      string `json:"sub"`
	SubFall  bool   `json:"sub_fallback"`
	En       string `json:"en"`
	Letter   string `json:"letter"`
	Pic      string `json:"pic"`
	PicThumb string `json:"pic_thumb"`
	Remarks  string `json:"remarks"`
	RemFall  bool   `json:"remarks_fallback"`

	Year    uint16  `json:"year"`
	Area    string  `json:"area"`
	Lang    string  `json:"lang"`
	State   string  `json:"state"`
	Version string  `json:"version"`
	Score   float64 `json:"score"`

	Hits      uint32 `json:"hits"`
	HitsDay   uint32 `json:"hits_day"`
	HitsWeek  uint32 `json:"hits_week"`
	HitsMonth uint32 `json:"hits_month"`
	IsEnd     uint8  `json:"is_end"`

	UpdatedAt *time.Time `json:"updated_at"`
}

// ListResult is the paginated public list output (v11 {items, total, page,
// per_page}).
type ListResult struct {
	Items   []ListItem `json:"items"`
	Total   int        `json:"total"`
	Page    int        `json:"page"`
	PerPage int        `json:"per_page"`
}

// PersonGroups is the v11 groupPersons output: names grouped by role
// (1 actor / 2 director / 3 writer / 4 behind), always present (never null).
type PersonGroups struct {
	Actor    []string `json:"actor"`
	Director []string `json:"director"`
	Writer   []string `json:"writer"`
	Behind   []string `json:"behind"`
}

// Plot is one vod_plot row (v11 plotsFor shape).
type Plot struct {
	NID    int    `json:"nid"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// Detail is the public vod detail (v11 VodPublicService::buildDetail shape,
// app/common/service/VodPublicService.php:1265): the list-item fields (with
// fallback-enriched name/sub/remarks) plus the detail-only columns, the
// content/blurb translation with fallback flags, the grouped persons and the
// plots.
//
// Fields owned by cross-domain reads are returned empty and recorded in doc.go
// for the integrator: tags/classes (D03 taxonomy), play_sources/down_sources
// (D03 player/downloader dict enrichment + D08/D18 present() gating),
// access_restricted/trysee_minutes/purchase (D08/D18), and the area/lang/
// state/version i18n overlay (vod_i18n columns not yet on the shared write
// model). They are intentionally omitted here rather than emitted with a fake
// value.
type Detail struct {
	// ListItem fields.
	ID       uint32 `json:"id"`
	TypeID   uint16 `json:"type_id"`
	TypeID1  uint16 `json:"type_id_1"`
	Name     string `json:"name"`
	NameFall bool   `json:"name_fallback"`
	Sub      string `json:"sub"`
	SubFall  bool   `json:"sub_fallback"`
	En       string `json:"en"`
	Letter   string `json:"letter"`
	Pic      string `json:"pic"`
	PicThumb string `json:"pic_thumb"`
	Remarks  string `json:"remarks"`
	RemFall  bool   `json:"remarks_fallback"`

	Year    uint16  `json:"year"`
	Area    string  `json:"area"`
	Lang    string  `json:"lang"`
	State   string  `json:"state"`
	Version string  `json:"version"`
	Score   float64 `json:"score"`

	Hits      uint32 `json:"hits"`
	HitsDay   uint32 `json:"hits_day"`
	HitsWeek  uint32 `json:"hits_week"`
	HitsMonth uint32 `json:"hits_month"`
	IsEnd     uint8  `json:"is_end"`

	UpdatedAt *time.Time `json:"updated_at"`

	// Detail-only columns (v11 buildDetail extras).
	Content     string  `json:"content"`
	ContentFall bool    `json:"content_fallback"`
	Blurb       string  `json:"blurb"`
	BlurbFall   bool    `json:"blurb_fallback"`
	PicSlide    string  `json:"pic_slide"`
	Total       uint32  `json:"total"`
	Serial      string  `json:"serial"`
	TV          string  `json:"tv"`
	Weekday     string  `json:"weekday"`
	Duration    string  `json:"duration"`
	Pubdate     string  `json:"pubdate"`
	DoubanID    uint32  `json:"douban_id"`
	DoubanScore float64 `json:"douban_score"`
	JumpURL     string  `json:"jump_url"`
	Copyright   uint8   `json:"copyright"`
	TrySee      uint16  `json:"try_see"`
	Up          uint32  `json:"up"`
	Down        uint32  `json:"down"`
	ScoreNum    uint32  `json:"score_num"`

	Persons PersonGroups `json:"persons"`
	Plots   []Plot       `json:"plots"`

	// Deferred cross-domain reads (see doc.go); always empty in this slice.
	Tags        []string `json:"tags"`
	Classes     []string `json:"classes"`
	PlaySources []any    `json:"play_sources"`
	DownSources []any    `json:"down_sources"`
}
