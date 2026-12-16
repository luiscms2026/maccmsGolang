package seopush

import "time"

// Task is one `seo_push_task` row (migrations
// 20260919000301_create_seo_push_task_table.php,
// 20260924001902_add_domain_to_seo_push_task_table.php,
// 20261015116101_add_error_code_to_seo_push_task_table.php).
//
// endpoint stores only the registered endpoint code (baidu/baidufast/bing);
// the target URL is a code constant and never enters this table. `domain` is
// the per-domain quota bucket (register uses parse_url(host), registerBatch
// uses the fan-out site's canonical domain); historical pre-column rows are
// the empty string. This package (05) only ever writes status=queued rows —
// done/failed, response_status, error_code and error_message are written by
// the D16 seo.push worker and are only read back here for list/detail.
type Task struct {
	ID             int64     `gorm:"column:id;primaryKey;autoIncrement"`
	Endpoint       string    `gorm:"column:endpoint;size:20;not null"`
	URL            string    `gorm:"column:url;size:500;not null"`
	Domain         string    `gorm:"column:domain;size:190;not null;default:'';index:idx_domain_created_at,priority:1"`
	Status         Status    `gorm:"column:status;not null;default:0;index:idx_status"`
	ResponseStatus *int      `gorm:"column:response_status;type:smallint"`
	ErrorCode      string    `gorm:"column:error_code;size:32;not null;default:''"`
	ErrorMessage   *string   `gorm:"column:error_message;type:text"`
	AdminID        *int64    `gorm:"column:admin_id"`
	CreatedAt      time.Time `gorm:"column:created_at;index:idx_created_at;index:idx_domain_created_at,priority:2"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (Task) TableName() string { return "seo_push_task" }

// QuotaLock is one `seo_push_quota_lock` row (migration
// 20260919000302_create_seo_push_quota_lock_table.php): a single-column
// primary key of the server-local calendar day, used only to lock "a row that
// certainly exists" so the concurrent register/registerBatch quota count
// serializes onto a row lock instead of a range gap lock. It stores no count —
// the quota truth is always the actual seo_push_task row count.
type QuotaLock struct {
	// QuotaDate is the calendar day "2006-01-02" (v11 date column, primary key).
	QuotaDate string `gorm:"column:quota_date;primaryKey"`
}

// TableName returns the literal v11 table name.
func (QuotaLock) TableName() string { return "seo_push_quota_lock" }
