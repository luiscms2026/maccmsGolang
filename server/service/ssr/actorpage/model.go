package actorpage

import "time"

// MID is the actor module id shared by the type / content_tag / content_class
// tables (v11 ActorService::MID / ActorPublicService::MID = 8).
const MID int8 = 8

// Column shapes mirror the v11 `actor` / `actor_i18n` / `role` /
// `role_i18n` / `vod` / `vod_i18n` / `vod_person` tables (see
// docs/reference/raw/tables.tsv and the service/schema/actor + actor_i18n
// migrations). The structs are data contracts for GORM Scan into an explicit
// Select projection; the authoritative DDL lives in the schema migrations.
//
// All values are internal, never exposed verbatim: the projection layer
// (project.go) maps them into resolve.ActorCard, applying the per-language
// i18n overlay and the server-side URL generation.

// actorRow is the `actor` main-table projection. RecycledAt is the v11
// soft-delete marker (`recycled_at`, NULL=visible).
type actorRow struct {
	ID         uint32     `gorm:"column:id"`
	TypeID     uint16     `gorm:"column:type_id"`
	TypeID1    uint16     `gorm:"column:type_id_1"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Alias      string     `gorm:"column:alias"`
	Status     uint8      `gorm:"column:status"`
	Letter     string     `gorm:"column:letter"`
	Sex        string     `gorm:"column:sex"`
	Color      string     `gorm:"column:color"`
	Pic        string     `gorm:"column:pic"`
	Blurb      string     `gorm:"column:blurb"`
	Remarks    string     `gorm:"column:remarks"`
	Area       string     `gorm:"column:area"`
	Height     string     `gorm:"column:height"`
	Weight     string     `gorm:"column:weight"`
	Birthday   string     `gorm:"column:birthday"`
	BirthArea  string     `gorm:"column:birth_area"`
	Blood      string     `gorm:"column:blood"`
	Starsign   string     `gorm:"column:starsign"`
	School     string     `gorm:"column:school"`
	Works      string     `gorm:"column:works"`
	Level      uint8      `gorm:"column:level"`
	Hits       uint32     `gorm:"column:hits"`
	HitsDay    uint32     `gorm:"column:hits_day"`
	HitsWeek   uint32     `gorm:"column:hits_week"`
	HitsMonth  uint32     `gorm:"column:hits_month"`
	Score      float64    `gorm:"column:score"`
	ScoreNum   uint32     `gorm:"column:score_num"`
	Up         uint32     `gorm:"column:up"`
	Down       uint32     `gorm:"column:down"`
	JumpURL    string     `gorm:"column:jump_url"`
	Content    string     `gorm:"column:content"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// actorI18nRow is the `actor_i18n` translation projection. Tag/Class carry the
// merged 20261010110001 ALTER comma-joined name columns.
type actorI18nRow struct {
	ActorID   uint32 `gorm:"column:actor_id"`
	Lang      string `gorm:"column:lang"`
	Name      string `gorm:"column:name"`
	Alias     string `gorm:"column:alias"`
	Blurb     string `gorm:"column:blurb"`
	Content   string `gorm:"column:content"`
	Area      string `gorm:"column:area"`
	BirthArea string `gorm:"column:birth_area"`
	Starsign  string `gorm:"column:starsign"`
	School    string `gorm:"column:school"`
	Remarks   string `gorm:"column:remarks"`
	Works     string `gorm:"column:works"`
	Tag       string `gorm:"column:tag"`
	Class     string `gorm:"column:class"`
}

// roleRow is the `role` main-table projection used by the actor detail page's
// 参演角色 list (v11 RolePublicService::listForActor).
type roleRow struct {
	ID         uint32     `gorm:"column:id"`
	VodID      uint32     `gorm:"column:vod_id"`
	ActorID    uint32     `gorm:"column:actor_id"`
	ActorName  string     `gorm:"column:actor_name"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Status     uint8      `gorm:"column:status"`
	Remarks    string     `gorm:"column:remarks"`
	Pic        string     `gorm:"column:pic"`
	Sort       uint16     `gorm:"column:sort"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// roleI18nRow is the `role_i18n` translation projection.
type roleI18nRow struct {
	RoleID  uint32 `gorm:"column:role_id"`
	Lang    string `gorm:"column:lang"`
	Name    string `gorm:"column:name"`
	Remarks string `gorm:"column:remarks"`
}

// vodRow is the `vod` main-table projection used by the actor detail page's
// 相关作品 list (v11 VodPublicService::listForActor).
type vodRow struct {
	ID         uint32     `gorm:"column:id"`
	TypeID     uint16     `gorm:"column:type_id"`
	TypeID1    uint16     `gorm:"column:type_id_1"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Status     int        `gorm:"column:status"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	Remarks    string     `gorm:"column:remarks"`
	Area       string     `gorm:"column:area"`
	Year       uint16     `gorm:"column:year"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// vodI18nRow is the `vod_i18n` translation projection.
type vodI18nRow struct {
	VodID   uint32 `gorm:"column:vod_id"`
	Lang    string `gorm:"column:lang"`
	Name    string `gorm:"column:name"`
	Remarks string `gorm:"column:remarks"`
}

// vodPersonRow is the `vod_person` row (role=1 actors) backing the related-vod
// filter.
type vodPersonRow struct {
	VodID uint32 `gorm:"column:vod_id"`
	Name  string `gorm:"column:name"`
}

// classRow is the resolved actor extension-class name (content_class join).
type classRow struct {
	Name string `gorm:"column:name"`
}

// tagRow is the resolved actor tag name (content_tag join).
type tagRow struct {
	Name string `gorm:"column:name"`
}
