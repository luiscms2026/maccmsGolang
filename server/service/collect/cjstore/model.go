// Package cjstore provides the production GORM adapters for the D10 custom-rule
// collection (CJ) persistence boundaries. It implements cjnode.NodeStore and
// cjnode.ContentStore against the v11 `cj_node`, `cj_content` and `cj_history`
// tables (database/migrations/20260910000012_create_collect_tables.php:35,72,83).
//
// The package is self-contained: it depends only on *gorm.DB (already a server
// dependency) and the cjnode interface/domain types, so the integrator wires it
// without editing the cjnode package. The three conditional content operations
// (InsertURLIfNew, AdvanceContent, CompleteContent) and the node/content delete
// cascades run in single transactions guarded by the stated WHERE conditions,
// which is what makes think-queue at-least-once re-delivery idempotent — the
// exact v11 semantics (UrlJob's INSERT IGNORE dedupe, ContentJob/PublishJob's
// `WHERE id=? AND status=?` conditional updates, CjNodeService::delete /
// CjContentService::delete history cascade).
//
// Column sets, nullability and indexes mirror the v11 migration. The two
// secondary indexes use globally-unique names (idx_cjn_mid, idx_cjc_node_status)
// instead of the PHP per-table names, because SQLite requires index names to be
// unique across the whole database (MySQL allows them per table); the
// index-column semantics are unchanged. v11 uses unsigned integer columns; the
// Go models use the equivalent signed widths (int64/int32/int16/int8), a
// cosmetic difference for non-negative keys and ids. The v10-only
// `down_attachment` / `watermark` columns exist on the model for schema
// completeness (default 0) but are not part of the cjnode.Node domain shape and
// are never written by the adapter.
//
// Central migration registration (the integrator's ensure_tables / business
// GORM bootstrap) is out of scope here: Models() returns the three models for
// the integrator to AutoMigrate.
package cjstore

// CjNodeModel is the GORM model for the v11 `cj_node` table
// (20260910000012_create_collect_tables.php:35). id PK, idx mid, no soft
// delete. The nullable text/datetime columns are *string so a nil value maps
// to SQL NULL; the field names are deliberately not CreatedAt/UpdatedAt/
// DeletedAt so GORM never auto-fills timestamps on Create.
type CjNodeModel struct {
	ID               int64   `gorm:"column:id;primaryKey;autoIncrement"`
	Name             string  `gorm:"column:name;type:varchar(60);not null;default:''"`
	Mid              int8    `gorm:"column:mid;type:tinyint;not null;default:1;index:idx_cjn_mid"`
	SourceCharset    string  `gorm:"column:source_charset;type:varchar(8);not null;default:''"`
	SourceType       int8    `gorm:"column:source_type;type:tinyint;not null;default:0"`
	URLPage          *string `gorm:"column:url_page;type:text"`
	PagesizeStart    int16   `gorm:"column:pagesize_start;type:smallint;not null;default:0"`
	PagesizeEnd      int32   `gorm:"column:pagesize_end;type:int;not null;default:0"`
	PageBase         string  `gorm:"column:page_base;type:varchar(255);not null;default:''"`
	ParNum           int8    `gorm:"column:par_num;type:tinyint;not null;default:1"`
	URLContain       string  `gorm:"column:url_contain;type:varchar(100);not null;default:''"`
	URLExcept        string  `gorm:"column:url_except;type:varchar(100);not null;default:''"`
	URLStart         string  `gorm:"column:url_start;type:varchar(100);not null;default:''"`
	URLEnd           string  `gorm:"column:url_end;type:varchar(100);not null;default:''"`
	TitleRule        string  `gorm:"column:title_rule;type:varchar(100);not null;default:''"`
	TitleHTMLRule    *string `gorm:"column:title_html_rule;type:text"`
	TypeRule         string  `gorm:"column:type_rule;type:varchar(100);not null;default:''"`
	TypeHTMLRule     *string `gorm:"column:type_html_rule;type:text"`
	ContentRule      string  `gorm:"column:content_rule;type:varchar(100);not null;default:''"`
	ContentHTMLRule  *string `gorm:"column:content_html_rule;type:text"`
	ContentPageStart string  `gorm:"column:content_page_start;type:varchar(100);not null;default:''"`
	ContentPageEnd   string  `gorm:"column:content_page_end;type:varchar(100);not null;default:''"`
	ContentPageRule  int8    `gorm:"column:content_page_rule;type:tinyint;not null;default:0"`
	ContentPage      int8    `gorm:"column:content_page;type:tinyint;not null;default:0"`
	ContentNextpage  string  `gorm:"column:content_nextpage;type:varchar(100);not null;default:''"`
	DownAttachment   int8    `gorm:"column:down_attachment;type:tinyint;not null;default:0"`
	Watermark        int8    `gorm:"column:watermark;type:tinyint;not null;default:0"`
	CollOrder        int8    `gorm:"column:coll_order;type:tinyint;not null;default:0"`
	CustomizeConfig  *string `gorm:"column:customize_config;type:json"`
	ProgramConfig    *string `gorm:"column:program_config;type:json"`
	LastRunStr       *string `gorm:"column:last_run_at;type:datetime"`
	CreatedStr       *string `gorm:"column:created_at;type:datetime"`
	UpdatedStr       *string `gorm:"column:updated_at;type:datetime"`
}

// TableName implements gorm.Tabler.
func (CjNodeModel) TableName() string { return "cj_node" }

// CjContentModel is the GORM model for the v11 `cj_content` table
// (20260910000012_create_collect_tables.php:72). id PK, composite index
// (node_id, status), no soft delete. Data is the serialized extracted-field
// map (v11 stores the JSON text in a mediumtext column).
type CjContentModel struct {
	ID         int64   `gorm:"column:id;primaryKey;autoIncrement"`
	NodeID     int64   `gorm:"column:node_id;not null;default:0;index:idx_cjc_node_status,priority:1"`
	Status     int8    `gorm:"column:status;type:tinyint;not null;default:1;index:idx_cjc_node_status,priority:2"`
	URL        string  `gorm:"column:url;type:varchar(512);not null;default:''"`
	Title      string  `gorm:"column:title;type:varchar(255);not null;default:''"`
	DataStr    *string `gorm:"column:data;type:mediumtext"`
	CreatedStr *string `gorm:"column:created_at;type:datetime"`
}

// TableName implements gorm.Tabler.
func (CjContentModel) TableName() string { return "cj_content" }

// CjHistoryModel is the GORM model for the v11 `cj_history` table
// (20260910000012_create_collect_tables.php:83). md5(url) is the char(32)
// primary key; created_at is used for the expiry prune (CjHistoryPrune).
type CjHistoryModel struct {
	Md5        string  `gorm:"column:md5;type:char(32);primaryKey"`
	CreatedStr *string `gorm:"column:created_at;type:datetime"`
}

// TableName implements gorm.Tabler.
func (CjHistoryModel) TableName() string { return "cj_history" }

// Models returns the GORM models for the three CJ tables, for the integrator's
// central migration registration (ensure_tables / business GORM bootstrap).
// The adapter itself never migrates; the SQLite AutoMigrate contract tests call
// db.AutoMigrate(Models()...) directly.
func Models() []any {
	return []any{&CjNodeModel{}, &CjContentModel{}, &CjHistoryModel{}}
}
