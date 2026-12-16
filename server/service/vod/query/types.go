package query

import (
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
)

// ListItem is one vod list row (v11 VodService::list item shape).
//
// Deferred (returned as zero, to be wired by the integrator against D03/D04/
// D15 sources): seo_ai_status (04 search), has_role (D03 role table),
// check_state / check_reason / check_time (check_state column from a later
// migration). They are intentionally omitted from this struct rather than
// emitted with a fake value.
type ListItem struct {
	ID          uint32     `json:"id"`
	TypeID      uint16     `json:"type_id"`
	TypeID1     uint16     `json:"type_id_1"`
	Name        string     `json:"name"`
	En          string     `json:"en"`
	Status      int        `json:"status"`
	Level       uint8      `json:"level"`
	IsLocked    uint8      `json:"is_locked"`
	Copyright   uint8      `json:"copyright"`
	Pic         string     `json:"pic"`
	Remarks     string     `json:"remarks"`
	Hits        uint32     `json:"hits"`
	HitsDay     uint32     `json:"hits_day"`
	HitsWeek    uint32     `json:"hits_week"`
	HitsMonth   uint32     `json:"hits_month"`
	Score       float64    `json:"score"`
	PlayFlags   []string   `json:"play_flags"`
	PublishedAt *time.Time `json:"published_at"`
	RecycledAt  *time.Time `json:"recycled_at"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

// ListResult is the paginated list output (v11 {items, total}).
type ListResult struct {
	Items []ListItem `json:"items"`
	Total int        `json:"total"`
}

// PostersResult is the v11 posters output: the list result plus the
// recommended_count summary (issue #776).
type PostersResult struct {
	Items            []ListItem `json:"items"`
	Total            int        `json:"total"`
	RecommendedCount int        `json:"recommended_count"`
}

// SourceGroup is one play/down source with its urls grouped by source id (v11
// groupSources).
type SourceGroup struct {
	Flag   string      `json:"flag"`
	Server string      `json:"server"`
	Note   string      `json:"note"`
	SID    int         `json:"sid"`
	URLs   []SourceURL `json:"urls"`
}

// SourceURL is one episode url under a source (v11 groupSources url shape).
type SourceURL struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	NID  int    `json:"nid"`
}

// PersonGroups is the v11 groupPersons output: names grouped by role
// (1 actor / 2 director / 3 writer / 4 behind).
type PersonGroups struct {
	Actor    []string `json:"actor"`
	Director []string `json:"director"`
	Writer   []string `json:"writer"`
	Behind   []string `json:"behind"`
}

// Plot is one vod_plot row (v11 detail plots shape).
type Plot struct {
	NID    int    `json:"nid"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// Detail is the v11 VodService::detail shape: the main row plus the assembled
// split tables.
//
// The main table is embedded (entity.Vod) so the read shares the write model's
// column set and json names. Two documented divergences from v11 detail():
// pic_screenshot is the raw stored JSON string (the PlayListCodec decode is not
// replicated), and a few derived columns (score/score_all/score_num/
// share_count/hits_at/made_at) appear because the write model carries them.
// tags / classes / relations are D03 taxonomy/relation reads and are returned
// empty for the integrator to wire.
type Detail struct {
	entity.Vod
	PlaySources []SourceGroup                `json:"play_sources"`
	DownSources []SourceGroup                `json:"down_sources"`
	Persons     PersonGroups                 `json:"persons"`
	Plots       []Plot                       `json:"plots"`
	Tags        []string                     `json:"tags"`
	Classes     []string                     `json:"classes"`
	Relations   []any                        `json:"relations"`
	I18n        map[string]map[string]string `json:"i18n"`
}
