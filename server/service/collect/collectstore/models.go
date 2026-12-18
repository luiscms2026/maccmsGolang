// Package collectstore is the GORM persistence adapter for the D10 采集三表
// (`collect` / `collect_run` / `resource_site_check`). It implements the five
// persistence boundaries the pure collect slices depend on, so those slices
// stay ORM-free:
//
//   - collectcfg.Store    (collect table CRUD)
//   - binding.Store       (collect.binding JSON column + type table)
//   - run.Repository      (collect_run lifecycle: parent-row lock + start/cancel/resume)
//   - progress.Repository (collect_run breakpoint atomic conditional UPDATE)
//   - sitecheck.Store     (resource_site_check url_hash UK upsert)
//
// The GORM models below carry the exact v11 column shapes (see the PHP
// migrations 20260910000012_create_collect_tables.php,
// 20260914000002_create_collect_run_table.php,
// 20260914000003_add_collect_ingest_rule_columns.php,
// 20260922000401_add_collect_health_columns.php and
// 20260923000201_create_resource_site_check_table.php). Table creation /
// central migration registration is the integrator's concern: this package
// only defines the models and the adapter, and tests verify the contract with
// a local SQLite AutoMigrate (never touching the central registry).
//
// JSON columns (`binding`/`filter_from`/`filter_year`/`inrule`/`uprule` on
// `collect`, `param` on `collect_run`) are stored via gorm.io/datatypes.JSON.
// `appkey` is stored in plaintext (v11 明文入库) and the output masking stays
// in the collectcfg service layer, never in this adapter.
package collectstore

import (
	"time"

	"gorm.io/datatypes"
)

// Collect is the GORM model for the v11 `collect` table. The JSON columns
// (binding / filter_from / filter_year / inrule / uprule) are nullable JSON
// arrays/objects; `appkey` is the plaintext secret (masked only at the
// service/HTTP output boundary). The check_status/checked_at/check_latency_ms/
// check_error columns are written only by recordCheckResult (sitecheck) and
// its future collect-side sync — never by collectcfg.
type Collect struct {
	ID             int64          `gorm:"column:id;primaryKey;autoIncrement"`
	Name           string         `gorm:"column:name;type:varchar(60);not null;default:''"`
	URL            string         `gorm:"column:url;type:varchar(255);not null;default:''"`
	Type           int            `gorm:"column:type;not null;default:1"`
	Mid            int            `gorm:"column:mid;not null;default:1;index:idx_mid"`
	AppID          string         `gorm:"column:appid;type:varchar(60);not null;default:''"`
	AppKey         string         `gorm:"column:appkey;type:varchar(60);not null;default:''"`
	Param          string         `gorm:"column:param;type:varchar(255);not null;default:''"`
	Filter         int            `gorm:"column:filter;not null;default:0"`
	FilterFrom     datatypes.JSON `gorm:"column:filter_from;type:json"`
	FilterYear     datatypes.JSON `gorm:"column:filter_year;type:json"`
	Opt            int            `gorm:"column:opt;not null;default:0"`
	SyncPicOpt     int            `gorm:"column:sync_pic_opt;not null;default:0"`
	Binding        datatypes.JSON `gorm:"column:binding;type:json"`
	InRule         datatypes.JSON `gorm:"column:inrule;type:json"`
	UpRule         datatypes.JSON `gorm:"column:uprule;type:json"`
	URLRole        int            `gorm:"column:urlrole;not null;default:0"`
	CheckStatus    int            `gorm:"column:check_status;not null;default:0"`
	CheckedAt      *string        `gorm:"column:checked_at;type:datetime;index:idx_collect_checked_at"`
	CheckLatencyMs *int           `gorm:"column:check_latency_ms"`
	CheckError     string         `gorm:"column:check_error;type:varchar(64);not null;default:''"`
	CreatedAt      string         `gorm:"column:created_at;type:datetime"`
	UpdatedAt      string         `gorm:"column:updated_at;type:datetime"`
}

// TableName returns the literal v11 table name.
func (Collect) TableName() string { return "collect" }

// CollectRun is the GORM model for the v11 `collect_run` table. `param` is the
// run-start snapshot JSON (run.Params); `status` is the tinyint state machine
// (progress.Status: 0=queued 1=running 2=done 3=failed 4=cancelled).
type CollectRun struct {
	ID           int64          `gorm:"column:id;primaryKey;autoIncrement"`
	CollectID    int64          `gorm:"column:collect_id;not null;default:0;index:idx_collect_created"`
	Status       int8           `gorm:"column:status;not null;default:0;index:idx_status"`
	Param        datatypes.JSON `gorm:"column:param;type:json"`
	CurrentPage  int            `gorm:"column:current_page;not null;default:0"`
	TotalPages   int            `gorm:"column:total_pages;not null;default:0"`
	SuccessCount int            `gorm:"column:success_count;not null;default:0"`
	SkippedCount int            `gorm:"column:skipped_count;not null;default:0"`
	FailedCount  int            `gorm:"column:failed_count;not null;default:0"`
	LastError    *string        `gorm:"column:last_error;type:text"`
	CreatedAt    time.Time      `gorm:"column:created_at"`
	UpdatedAt    time.Time      `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (CollectRun) TableName() string { return "collect_run" }

// ResourceSiteCheck is the GORM model for the v11 `resource_site_check` table.
// `url_hash` (sha256 of the normalized URL) is the unique key; the adapter's
// Upsert relies on the uk_url_hash unique index to collapse equivalent URLs to
// one row.
type ResourceSiteCheck struct {
	ID             int64   `gorm:"column:id;primaryKey;autoIncrement"`
	URLHash        string  `gorm:"column:url_hash;type:char(64);not null;default:'';uniqueIndex:uk_url_hash"`
	URL            string  `gorm:"column:url;type:varchar(255);not null;default:''"`
	Status         int     `gorm:"column:check_status;not null;default:0"`
	CheckedAt      *string `gorm:"column:checked_at;type:datetime;index:idx_checked_at"`
	CheckLatencyMs *int    `gorm:"column:check_latency_ms"`
	CheckError     string  `gorm:"column:check_error;type:varchar(64);not null;default:''"`
	CreatedAt      string  `gorm:"column:created_at;type:datetime"`
	UpdatedAt      string  `gorm:"column:updated_at;type:datetime"`
}

// TableName returns the literal v11 table name.
func (ResourceSiteCheck) TableName() string { return "resource_site_check" }
