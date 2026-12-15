// Package entity holds the D02 GORM models for the vod main table and its
// split tables, plus VodService — the single write entry whose save() is the
// one transaction owner for every vod write.
//
// Table shapes mirror v11 database/migrations/20260910000004_create_vod_tables.php
// and the follow-up ALTERs merged into the final DDL (see domains/02-vod.md §B):
// `vod` soft-deletes via its physical `recycled_at` column (never GORM's
// `deleted_at`), the split tables are physically delete-then-inserted, and the
// unique keys below are the last line of defence for the write path.
//
// The models are data contracts only: the authoritative column types, nulls,
// defaults, collations and index names live in the Go migrations, not in these
// struct tags. The `uniqueIndex` labels are per-table (MySQL index names are
// per-table too; the migrations reuse `uk_vod_sid` / `uk_vod_sid_nid` across
// the play and down tables), so the download tables carry distinct labels to
// stay usable under SQLite's global index namespace in tests.
package entity

import (
	"time"
)

// Vod is the vod main-table row (`vod`). It carries the full column set of the
// merged migration; the publish status machine (0待审 1已审 2驳回 3草稿 4定时)
// and the soft-delete marker `recycled_at` are plain columns.
type Vod struct {
	ID      uint32 `gorm:"column:id;primaryKey" json:"id"`
	TypeID  uint16 `gorm:"column:type_id;not null;default:0" json:"type_id"`
	TypeID1 uint16 `gorm:"column:type_id_1;not null;default:0" json:"type_id_1"`
	GroupID uint16 `gorm:"column:group_id;not null;default:0" json:"group_id"`

	Name        string `gorm:"column:name;size:255;not null;default:''" json:"name"`
	Sub         string `gorm:"column:sub;size:255;not null;default:''" json:"sub"`
	En          string `gorm:"column:en;size:255;not null;default:''" json:"en"`
	Status      int    `gorm:"column:status;not null;default:0" json:"status"` // 0待审 1已审 2驳回 3草稿 4定时
	AuditRemark string `gorm:"column:audit_remark;size:255;not null;default:''" json:"audit_remark"`
	Letter      string `gorm:"column:letter;size:1;not null;default:''" json:"letter"`
	Color       string `gorm:"column:color;size:6;not null;default:''" json:"color"`

	Pic         string `gorm:"column:pic;size:1024;not null;default:''" json:"pic"`
	PicThumb    string `gorm:"column:pic_thumb;size:1024;not null;default:''" json:"pic_thumb"`
	PicSlide    string `gorm:"column:pic_slide;size:1024;not null;default:''" json:"pic_slide"`
	PicOriginal string `gorm:"column:pic_original;size:1024;not null;default:''" json:"pic_original"`
	// pic_screenshot is a nullable JSON column: leave it NULL unless set, because
	// MySQL rejects the empty string ("Invalid JSON text") on insert.
	PicShot *string `gorm:"column:pic_screenshot" json:"pic_screenshot"` // JSON array (migration type json)

	Blurb       string     `gorm:"column:blurb;size:255;not null;default:''" json:"blurb"`
	Remarks     string     `gorm:"column:remarks;size:100;not null;default:''" json:"remarks"`
	Pubdate     string     `gorm:"column:pubdate;size:100;not null;default:''" json:"pubdate"`
	PublishedAt *time.Time `gorm:"column:published_at" json:"published_at"`

	Total   uint32 `gorm:"column:total;not null;default:0" json:"total"`
	Serial  string `gorm:"column:serial;size:20;not null;default:'0'" json:"serial"`
	TV      string `gorm:"column:tv;size:30;not null;default:''" json:"tv"`
	Weekday string `gorm:"column:weekday;size:30;not null;default:''" json:"weekday"`
	Area    string `gorm:"column:area;size:20;not null;default:''" json:"area"`
	Lang    string `gorm:"column:lang;size:20;not null;default:''" json:"lang"`
	Year    uint16 `gorm:"column:year;not null;default:0" json:"year"`
	Version string `gorm:"column:version;size:30;not null;default:''" json:"version"`
	State   string `gorm:"column:state;size:30;not null;default:''" json:"state"`
	Author  string `gorm:"column:author;size:60;not null;default:''" json:"author"`

	JumpURL string `gorm:"column:jump_url;size:150;not null;default:''" json:"jump_url"`
	Tpl     string `gorm:"column:tpl;size:30;not null;default:''" json:"tpl"`
	TplPlay string `gorm:"column:tpl_play;size:30;not null;default:''" json:"tpl_play"`
	TplDown string `gorm:"column:tpl_down;size:30;not null;default:''" json:"tpl_down"`

	IsEnd     uint8 `gorm:"column:is_end;not null;default:0" json:"is_end"`
	IsLocked  uint8 `gorm:"column:is_locked;not null;default:0" json:"is_locked"`
	Level     uint8 `gorm:"column:level;not null;default:0" json:"level"`
	Copyright uint8 `gorm:"column:copyright;not null;default:0" json:"copyright"`

	Points     uint16 `gorm:"column:points;not null;default:0" json:"points"`
	PointsPlay uint16 `gorm:"column:points_play;not null;default:0" json:"points_play"`
	PointsDown uint16 `gorm:"column:points_down;not null;default:0" json:"points_down"`

	Hits      uint32 `gorm:"column:hits;not null;default:0" json:"hits"`
	HitsDay   uint32 `gorm:"column:hits_day;not null;default:0" json:"hits_day"`
	HitsWeek  uint32 `gorm:"column:hits_week;not null;default:0" json:"hits_week"`
	HitsMonth uint32 `gorm:"column:hits_month;not null;default:0" json:"hits_month"`

	Duration string  `gorm:"column:duration;size:10;not null;default:''" json:"duration"`
	Up       uint32  `gorm:"column:up;not null;default:0" json:"up"`
	Down     uint32  `gorm:"column:down;not null;default:0" json:"down"`
	Score    float64 `gorm:"column:score;not null;default:0.0" json:"score"`
	ScoreAll uint32  `gorm:"column:score_all;not null;default:0" json:"score_all"`
	ScoreNum uint32  `gorm:"column:score_num;not null;default:0" json:"score_num"`
	TrySee   uint16  `gorm:"column:try_see;not null;default:0" json:"try_see"`

	DoubanID    uint32  `gorm:"column:douban_id;not null;default:0" json:"douban_id"`
	DoubanScore float64 `gorm:"column:douban_score;not null;default:0.0" json:"douban_score"`
	Reurl       string  `gorm:"column:reurl;size:255;not null;default:''" json:"reurl"`

	Pwd        string `gorm:"column:pwd;size:10;not null;default:''" json:"pwd"`
	PwdURL     string `gorm:"column:pwd_url;size:255;not null;default:''" json:"pwd_url"`
	PwdPlay    string `gorm:"column:pwd_play;size:10;not null;default:''" json:"pwd_play"`
	PwdPlayURL string `gorm:"column:pwd_play_url;size:255;not null;default:''" json:"pwd_play_url"`
	PwdDown    string `gorm:"column:pwd_down;size:10;not null;default:''" json:"pwd_down"`
	PwdDownURL string `gorm:"column:pwd_down_url;size:255;not null;default:''" json:"pwd_down_url"`

	Content    string `gorm:"column:content;type:mediumtext" json:"content"`
	HasPlot    uint8  `gorm:"column:has_plot;not null;default:0" json:"has_plot"`
	ShareCount uint32 `gorm:"column:share_count;not null;default:0" json:"share_count"`

	HitsAt *time.Time `gorm:"column:hits_at" json:"hits_at"`
	MadeAt *time.Time `gorm:"column:made_at" json:"made_at"`

	// RecycledAt is the v11 soft-delete marker: non-NULL means "in the recycle
	// bin". It is a physical column, not GORM's DeletedAt.
	RecycledAt *time.Time `gorm:"column:recycled_at" json:"recycled_at"`
	CreatedAt  *time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at" json:"updated_at"`

	// Generated columns (duration_seconds, duration_seconds_is_null from ALTER
	// 20261107182301) are DB-managed and owned by the migrations, not modeled.
}

// TableName pins the main table name.
func (Vod) TableName() string { return "vod" }

// VodI18n is one `vod_i18n` row (vod translation). PK is (vod_id, lang).
type VodI18n struct {
	VodID     uint32     `gorm:"column:vod_id;primaryKey" json:"vod_id"`
	Lang      string     `gorm:"column:lang;primaryKey;size:12" json:"lang"`
	Name      string     `gorm:"column:name;size:255;not null;default:''" json:"name"`
	Sub       string     `gorm:"column:sub;size:255;not null;default:''" json:"sub"`
	Blurb     string     `gorm:"column:blurb;size:255;not null;default:''" json:"blurb"`
	Remarks   string     `gorm:"column:remarks;size:100;not null;default:''" json:"remarks"`
	Content   string     `gorm:"column:content;type:mediumtext" json:"content"`
	Status    uint8      `gorm:"column:status;not null;default:0" json:"status"` // 0机翻 1人工
	Source    string     `gorm:"column:source;size:10;not null;default:'manual'" json:"source"`
	UpdatedAt *time.Time `gorm:"column:updated_at" json:"updated_at"`
}

// TableName pins the i18n table name.
func (VodI18n) TableName() string { return "vod_i18n" }

// VodPerson is one `vod_person` row. UK (vod_id, role, name).
type VodPerson struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID   uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_role_name" json:"vod_id"`
	Role    uint8  `gorm:"column:role;not null;default:1;uniqueIndex:uk_vod_role_name" json:"role"` // 1演员 2导演 3编剧 4幕后
	ActorID uint32 `gorm:"column:actor_id;not null;default:0" json:"actor_id"`
	Name    string `gorm:"column:name;size:100;not null;default:'';uniqueIndex:uk_vod_role_name" json:"name"`
	Sort    uint16 `gorm:"column:sort;not null;default:0" json:"sort"`
}

// TableName pins the person table name.
func (VodPerson) TableName() string { return "vod_person" }

// VodPlaySource is one `vod_play_source` row. UK (vod_id, sid).
type VodPlaySource struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID      uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_sid" json:"vod_id"`
	SID        uint8  `gorm:"column:sid;not null;default:0;uniqueIndex:uk_vod_sid" json:"sid"`
	Flag       string `gorm:"column:flag;size:30;not null;default:''" json:"flag"`
	Server     string `gorm:"column:server;size:30;not null;default:''" json:"server"`
	Note       string `gorm:"column:note;size:255;not null;default:''" json:"note"`
	EpisodeNum uint16 `gorm:"column:episode_num;not null;default:0" json:"episode_num"`
}

// TableName pins the play-source table name.
func (VodPlaySource) TableName() string { return "vod_play_source" }

// VodPlayURL is one `vod_play_url` row. UK (vod_id, sid, nid).
type VodPlayURL struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID    uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_sid_nid" json:"vod_id"`
	SourceID uint64 `gorm:"column:source_id;not null" json:"source_id"`
	SID      uint8  `gorm:"column:sid;not null;default:0;uniqueIndex:uk_vod_sid_nid" json:"sid"`
	NID      uint16 `gorm:"column:nid;not null;default:0;uniqueIndex:uk_vod_sid_nid" json:"nid"`
	Name     string `gorm:"column:name;size:100;not null;default:''" json:"name"`
	URL      string `gorm:"column:url;size:1024;not null;default:''" json:"url"`
}

// TableName pins the play-url table name.
func (VodPlayURL) TableName() string { return "vod_play_url" }

// VodDownSource is one `vod_down_source` row. UK (vod_id, sid).
type VodDownSource struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID      uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_down_sid" json:"vod_id"`
	SID        uint8  `gorm:"column:sid;not null;default:0;uniqueIndex:uk_vod_down_sid" json:"sid"`
	Flag       string `gorm:"column:flag;size:30;not null;default:''" json:"flag"`
	Server     string `gorm:"column:server;size:30;not null;default:''" json:"server"`
	Note       string `gorm:"column:note;size:255;not null;default:''" json:"note"`
	EpisodeNum uint16 `gorm:"column:episode_num;not null;default:0" json:"episode_num"`
}

// TableName pins the down-source table name.
func (VodDownSource) TableName() string { return "vod_down_source" }

// VodDownURL is one `vod_down_url` row. UK (vod_id, sid, nid).
type VodDownURL struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID    uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_down_sid_nid" json:"vod_id"`
	SourceID uint64 `gorm:"column:source_id;not null" json:"source_id"`
	SID      uint8  `gorm:"column:sid;not null;default:0;uniqueIndex:uk_vod_down_sid_nid" json:"sid"`
	NID      uint16 `gorm:"column:nid;not null;default:0;uniqueIndex:uk_vod_down_sid_nid" json:"nid"`
	Name     string `gorm:"column:name;size:100;not null;default:''" json:"name"`
	URL      string `gorm:"column:url;size:1024;not null;default:''" json:"url"`
}

// TableName pins the down-url table name.
func (VodDownURL) TableName() string { return "vod_down_url" }

// VodPlot is one `vod_plot` row. UK (vod_id, nid).
type VodPlot struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID  uint32 `gorm:"column:vod_id;not null;uniqueIndex:uk_vod_nid" json:"vod_id"`
	NID    uint16 `gorm:"column:nid;not null;default:0;uniqueIndex:uk_vod_nid" json:"nid"`
	Name   string `gorm:"column:name;size:255;not null;default:''" json:"name"`
	Detail string `gorm:"column:detail;type:mediumtext" json:"detail"`
}

// TableName pins the plot table name.
func (VodPlot) TableName() string { return "vod_plot" }
