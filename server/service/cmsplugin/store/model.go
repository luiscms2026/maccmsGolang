package store

import "time"

// This file declares the GORM models for the D07 plugin persistence slice:
// the `plugin` main table and the 15 business tables owned by the four
// built-in plugins that ship migrations (adminloginbg, aivideo, mpt,
// kanjutheme). The other three plugins (aicontent, lulutheme, socialws) ship
// no migrations and own no tables.
//
// Column sets, nullability and unique indexes mirror the v11 migrations listed
// in docs/reference/domains/07-plugin.md section B and
// docs/reference/raw/table-owners.tsv. Two deliberate consolidations are noted
// inline: kanjutheme's post-create ALTER migrations (kind on playlist,
// client_id on ai_session, payload_json on ai_message, source on
// watch_calendar_item, and the uk_snap_day_vod unique-key change) are folded
// into the create model, because Go replays the *net* schema, not the PHP
// migration history. All tables are hard-delete only (no `deleted_at`), per
// section B "均无 deleted_at".
//
// Secondary (non-unique) indexes use globally-unique short names (idx_kp_*,
// idx_kas_*, ...) instead of the PHP per-table names, because SQLite requires
// index names to be unique across the whole database (MySQL allows them per
// table). The uniqueness (PK/UK) semantics are unchanged.
//
// v11 uses unsigned integer columns; Go models use the equivalent signed
// widths (int64/int32/int8). The uniqueness semantics (PK/UK) are preserved
// exactly; the underlying SQL column type is signed in GORM, which is a
// cosmetic difference for non-negative keys and IDs.

// PluginModel maps the v11 `plugin` lifecycle ledger table
// (database/migrations/20260922000101_create_plugin_table.php:34).
// id PK, slug UK, no soft delete.
type PluginModel struct {
	ID                int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Slug              string     `gorm:"column:slug;type:varchar(64);not null;uniqueIndex:uk_plugin_slug"`
	Name              string     `gorm:"column:name;type:varchar(100);not null;default:''"`
	Version           string     `gorm:"column:version;type:varchar(20);not null;default:''"`
	Author            string     `gorm:"column:author;type:varchar(100);not null;default:''"`
	Intro             string     `gorm:"column:intro;type:varchar(500);not null;default:''"`
	Image             string     `gorm:"column:image;type:varchar(500);not null;default:''"`
	Status            int8       `gorm:"column:status;type:tinyint;not null;default:0"`
	HooksJSON         string     `gorm:"column:hooks_snapshot;type:text;not null"`
	RoutesSnapshot    *string    `gorm:"column:routes_snapshot;type:text"`
	InstalledAt       *time.Time `gorm:"column:installed_at;type:datetime"`
	UpdatedAt         *time.Time `gorm:"column:updated_at;type:datetime"`
	Source            string     `gorm:"column:source;type:varchar(16);not null;default:'builtin'"`
	MarketVersion     *string    `gorm:"column:market_version;type:varchar(20)"`
	PackageHash       *string    `gorm:"column:package_hash;type:varchar(71)"`
	EntryClass        *string    `gorm:"column:entry_class;type:varchar(191)"`
	SignatureVerified bool       `gorm:"column:signature_verified;not null;default:true"`
	CatalogItemID     *string    `gorm:"column:catalog_item_id;type:varchar(64)"`
}

// TableName implements gorm.Tabler.
func (PluginModel) TableName() string { return "plugin" }

// AdminLoginBgImageModel maps `plugin_adminloginbg_image`
// (plugin/adminloginbg/migrations/20260922000201...php:27). id PK, annex_id UK.
type AdminLoginBgImageModel struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	AnnexID   int64     `gorm:"column:annex_id;not null;uniqueIndex:uk_adminloginbg_image_annex_id"`
	Copyright string    `gorm:"column:copyright;type:varchar(255);not null;default:''"`
	Sort      int32     `gorm:"column:sort;not null;default:0;index:idx_abgi_status_sort,priority:2"`
	Status    int8      `gorm:"column:status;type:tinyint;not null;default:1;index:idx_abgi_status_sort,priority:1"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (AdminLoginBgImageModel) TableName() string { return "plugin_adminloginbg_image" }

// AivideoTaskModel maps `plugin_aivideo_task`
// (plugin/aivideo/migrations/20261010230101...php:21). id PK, no business UK.
type AivideoTaskModel struct {
	ID          int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Mid         int8       `gorm:"column:mid;type:tinyint;not null;default:1;index:idx_avt_obj,priority:1"`
	ObjID       int32      `gorm:"column:obj_id;not null;default:0;index:idx_avt_obj,priority:2"`
	ObjName     string     `gorm:"column:obj_name;type:varchar(255);not null;default:''"`
	Subject     string     `gorm:"column:subject;type:varchar(255);not null;default:''"`
	Script      *string    `gorm:"column:script;type:text"`
	Terms       string     `gorm:"column:terms;type:varchar(1000);not null;default:''"`
	Params      *string    `gorm:"column:params;type:text"`
	RemoteID    string     `gorm:"column:remote_id;type:varchar(64);not null;default:''"`
	Progress    int8       `gorm:"column:progress;type:tinyint;not null;default:0"`
	ResultURL   string     `gorm:"column:result_url;type:varchar(1024);not null;default:'';index:idx_avt_result"`
	Error       string     `gorm:"column:error;type:varchar(500);not null;default:''"`
	Status      int8       `gorm:"column:status;type:tinyint;not null;default:0;index:idx_avt_status"`
	AdminID     int32      `gorm:"column:admin_id;not null;default:0"`
	CreatedAt   time.Time  `gorm:"column:created_at;type:datetime;not null"`
	SubmittedAt *time.Time `gorm:"column:submitted_at;type:datetime"`
	UpdatedAt   time.Time  `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (AivideoTaskModel) TableName() string { return "plugin_aivideo_task" }

// MptRuleModel maps `plugin_mpt_rule`
// (plugin/mpt/migrations/20260922000401...php:31). id PK, UK (scope_type,scope_id).
type MptRuleModel struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	ScopeType string    `gorm:"column:scope_type;type:varchar(10);not null;default:'';uniqueIndex:uk_scope,priority:1"`
	ScopeID   int32     `gorm:"column:scope_id;not null;default:0;uniqueIndex:uk_scope,priority:2"`
	Points    int32     `gorm:"column:points;not null;default:0"`
	Status    int8      `gorm:"column:status;type:tinyint;not null;default:1"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (MptRuleModel) TableName() string { return "plugin_mpt_rule" }

// MptUnlockModel maps `plugin_mpt_unlock`
// (plugin/mpt/migrations/20260922000402...php:43). id PK, UK (user_id,scope_type,scope_id).
type MptUnlockModel struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int32     `gorm:"column:user_id;not null;default:0;uniqueIndex:uk_user_scope,priority:1"`
	ScopeType string    `gorm:"column:scope_type;type:varchar(10);not null;default:'';uniqueIndex:uk_user_scope,priority:2"`
	ScopeID   int32     `gorm:"column:scope_id;not null;default:0;uniqueIndex:uk_user_scope,priority:3"`
	RuleID    *int64    `gorm:"column:rule_id"`
	Points    int32     `gorm:"column:points;not null;default:0"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (MptUnlockModel) TableName() string { return "plugin_mpt_unlock" }

// KanjuPlaylistModel maps `plugin_kanjutheme_playlist`
// (20261011223001...php:20 + 20261120120000 add kind). UK share_code and
// UK (user_id,system_key).
type KanjuPlaylistModel struct {
	ID         int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID     int32     `gorm:"column:user_id;not null;index:idx_kp_user;index:idx_kp_user_is_system,priority:1;uniqueIndex:uk_user_system_key,priority:1"`
	Title      string    `gorm:"column:title;type:varchar(80);not null"`
	Summary    string    `gorm:"column:summary;type:varchar(200);not null;default:''"`
	Cover      string    `gorm:"column:cover;type:varchar(500);not null;default:''"`
	IsSystem   int8      `gorm:"column:is_system;type:tinyint;not null;default:0;index:idx_kp_user_is_system,priority:2"`
	SystemKey  *string   `gorm:"column:system_key;type:varchar(16);uniqueIndex:uk_user_system_key,priority:2"`
	Kind       string    `gorm:"column:kind;type:varchar(10);not null;default:'movies'"`
	Visibility int8      `gorm:"column:visibility;type:tinyint;not null;default:0;index:idx_kp_vis_fav,priority:1;index:idx_kp_vis_created,priority:1"`
	ShareCode  *string   `gorm:"column:share_code;type:varchar(16);uniqueIndex:uk_share_code"`
	FavCount   int32     `gorm:"column:fav_count;not null;default:0;index:idx_kp_vis_fav,priority:2"`
	CreatedAt  time.Time `gorm:"column:created_at;type:datetime;not null;index:idx_kp_vis_created,priority:2"`
	UpdatedAt  time.Time `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuPlaylistModel) TableName() string { return "plugin_kanjutheme_playlist" }

// KanjuPlaylistItemModel maps `plugin_kanjutheme_playlist_item`
// (20261011223002...php:12). UK (playlist_id,vod_id).
type KanjuPlaylistItemModel struct {
	ID         int64     `gorm:"column:id;primaryKey;autoIncrement"`
	PlaylistID int64     `gorm:"column:playlist_id;not null;uniqueIndex:uk_playlist_vod,priority:1;index:idx_kpi_playlist"`
	VodID      int32     `gorm:"column:vod_id;not null;uniqueIndex:uk_playlist_vod,priority:2"`
	Sort       int32     `gorm:"column:sort;not null;default:0"`
	CreatedAt  time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuPlaylistItemModel) TableName() string { return "plugin_kanjutheme_playlist_item" }

// KanjuAiSessionModel maps `plugin_kanjutheme_ai_session`
// (20261011223003...php:12 + 20261014201500 guest client_id).
type KanjuAiSessionModel struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    *int32    `gorm:"column:user_id;index:idx_kas_user_updated,priority:1"`
	ClientID  *string   `gorm:"column:client_id;type:varchar(36);index:idx_kas_client_updated,priority:1"`
	Title     string    `gorm:"column:title;type:varchar(80);not null"`
	Preview   string    `gorm:"column:preview;type:varchar(200);not null;default:''"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;type:datetime;not null;index:idx_kas_user_updated,priority:2;index:idx_kas_client_updated,priority:2"`
}

// TableName implements gorm.Tabler.
func (KanjuAiSessionModel) TableName() string { return "plugin_kanjutheme_ai_session" }

// KanjuAiMessageModel maps `plugin_kanjutheme_ai_message`
// (20261011223004...php:13 + 20261014201500 payload_json).
type KanjuAiMessageModel struct {
	ID          int64     `gorm:"column:id;primaryKey;autoIncrement"`
	SessionID   int64     `gorm:"column:session_id;not null;index:idx_kam_session_id,priority:1"`
	Role        string    `gorm:"column:role;type:varchar(16);not null"`
	Content     string    `gorm:"column:content;type:mediumtext;not null"`
	PayloadJSON *string   `gorm:"column:payload_json;type:json"`
	CreatedAt   time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuAiMessageModel) TableName() string { return "plugin_kanjutheme_ai_message" }

// KanjuWatchCalendarSnapshotModel maps `plugin_kanjutheme_watch_calendar_snapshot`
// (20261014213000...php:12). UK week_start_date.
type KanjuWatchCalendarSnapshotModel struct {
	ID            int64     `gorm:"column:id;primaryKey;autoIncrement"`
	WeekStartDate time.Time `gorm:"column:week_start_date;type:date;not null;uniqueIndex:uk_week_start"`
	GeneratedAt   time.Time `gorm:"column:generated_at;type:datetime;not null"`
	ItemCount     int32     `gorm:"column:item_count;not null;default:0"`
}

// TableName implements gorm.Tabler.
func (KanjuWatchCalendarSnapshotModel) TableName() string {
	return "plugin_kanjutheme_watch_calendar_snapshot"
}

// KanjuWatchCalendarItemModel maps `plugin_kanjutheme_watch_calendar_item`
// (20261014213000...php:26 + 20261026110600 source +
// 20261027140000 uk_snap_day_vod). UK (snapshot_id,bucket_date,vod_id).
type KanjuWatchCalendarItemModel struct {
	ID                 int64     `gorm:"column:id;primaryKey;autoIncrement"`
	SnapshotID         int64     `gorm:"column:snapshot_id;not null;uniqueIndex:uk_snap_day_vod,priority:1;index:idx_kci_snap_day_kind_heat,priority:1"`
	VodID              int32     `gorm:"column:vod_id;not null;uniqueIndex:uk_snap_day_vod,priority:3"`
	BucketDate         time.Time `gorm:"column:bucket_date;type:date;not null;uniqueIndex:uk_snap_day_vod,priority:2;index:idx_kci_snap_day_kind_heat,priority:2"`
	ContentKind        string    `gorm:"column:content_kind;type:varchar(16);not null;default:'series';index:idx_kci_snap_day_kind_heat,priority:3"`
	Title              string    `gorm:"column:title;type:varchar(120);not null;default:''"`
	PosterURL          string    `gorm:"column:poster_url;type:varchar(500);not null;default:''"`
	Year               int32     `gorm:"column:year;not null;default:0"`
	HeatScore          float64   `gorm:"column:heat_score;type:decimal(12,2);not null;default:0;index:idx_kci_snap_day_kind_heat,priority:4"`
	LatestEpisodeLabel string    `gorm:"column:latest_episode_label;type:varchar(80);not null;default:''"`
	ForecastJSON       *string   `gorm:"column:forecast_json;type:json"`
	Source             string    `gorm:"column:source;type:varchar(8);not null;default:'auto'"`
	CreatedAt          time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuWatchCalendarItemModel) TableName() string {
	return "plugin_kanjutheme_watch_calendar_item"
}

// KanjuPlaylistFavoriteModel maps `plugin_kanjutheme_playlist_favorite`
// (20261124217301...php:14). UK (user_id,playlist_id).
type KanjuPlaylistFavoriteModel struct {
	ID         int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID     int32     `gorm:"column:user_id;not null;uniqueIndex:uk_user_playlist,priority:1;index:idx_kpf_user"`
	PlaylistID int64     `gorm:"column:playlist_id;not null;uniqueIndex:uk_user_playlist,priority:2;index:idx_kpf_playlist"`
	CreatedAt  time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuPlaylistFavoriteModel) TableName() string { return "plugin_kanjutheme_playlist_favorite" }

// KanjuReportEventModel maps `plugin_kanjutheme_report_event`
// (20261014240000...php:12). id PK.
type KanjuReportEventModel struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int32      `gorm:"column:user_id;not null;default:0;index:idx_kre_user_created,priority:1"`
	ClientID  string     `gorm:"column:client_id;type:varchar(64);not null;default:''"`
	EventType string     `gorm:"column:event_type;type:varchar(32);not null;default:'user_feedback';index:idx_kre_type"`
	VodID     int32      `gorm:"column:vod_id;not null;default:0"`
	Message   string     `gorm:"column:message;type:text;not null"`
	ClientAt  *time.Time `gorm:"column:client_at;type:datetime"`
	CreatedAt time.Time  `gorm:"column:created_at;type:datetime;not null;index:idx_kre_user_created,priority:2"`
}

// TableName implements gorm.Tabler.
func (KanjuReportEventModel) TableName() string { return "plugin_kanjutheme_report_event" }

// KanjuSkipSettingModel maps `plugin_kanjutheme_skip_setting`
// (20261014240000...php:31). UK (user_id,vod_id).
type KanjuSkipSettingModel struct {
	ID            int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID        int32     `gorm:"column:user_id;not null;uniqueIndex:uk_user_vod,priority:1"`
	VodID         int32     `gorm:"column:vod_id;not null;uniqueIndex:uk_user_vod,priority:2"`
	IntroEndSec   int32     `gorm:"column:intro_end_sec;not null;default:0"`
	OutroStartSec int32     `gorm:"column:outro_start_sec;not null;default:0"`
	UpdatedAt     time.Time `gorm:"column:updated_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuSkipSettingModel) TableName() string { return "plugin_kanjutheme_skip_setting" }

// KanjuPreferenceLabelModel maps `plugin_kanjutheme_preference_label`
// (20261014240000...php:47). id PK.
type KanjuPreferenceLabelModel struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int32     `gorm:"column:user_id;not null;index:idx_kpl_user"`
	Label     string    `gorm:"column:label;type:varchar(64);not null;default:''"`
	CreatedAt time.Time `gorm:"column:created_at;type:datetime;not null"`
}

// TableName implements gorm.Tabler.
func (KanjuPreferenceLabelModel) TableName() string { return "plugin_kanjutheme_preference_label" }

// KanjuAiImageJobModel maps `plugin_kanjutheme_ai_image_job`
// (20261014240000...php:61). id PK.
type KanjuAiImageJobModel struct {
	ID           int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID       int32      `gorm:"column:user_id;not null;index:idx_kij_user_created,priority:1"`
	SessionID    *int64     `gorm:"column:session_id"`
	Prompt       string     `gorm:"column:prompt;type:varchar(500);not null;default:''"`
	Status       string     `gorm:"column:status;type:varchar(16);not null;default:'pending'"`
	ImageURL     string     `gorm:"column:image_url;type:varchar(500);not null;default:''"`
	ErrorMessage string     `gorm:"column:error_message;type:varchar(255);not null;default:''"`
	QuotaCharged bool       `gorm:"column:quota_charged;not null;default:false"`
	CreatedAt    time.Time  `gorm:"column:created_at;type:datetime;not null;index:idx_kij_user_created,priority:2"`
	CompletedAt  *time.Time `gorm:"column:completed_at;type:datetime"`
}

// TableName implements gorm.Tabler.
func (KanjuAiImageJobModel) TableName() string { return "plugin_kanjutheme_ai_image_job" }
