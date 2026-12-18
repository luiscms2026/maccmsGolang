package cachewarm

import (
	"time"

	"gorm.io/datatypes"
)

// Task is one `static_warm_task` row (v11 migration
// 20260923000401_create_static_warm_task_tables.php). status is 0=queued
// 1=running 2=done 3=failed. This package (05) only ever writes status=queued
// rows (Register) and status=failed rows on the fail-closed enqueue path
// (MarkRegisterFailed); running/done, success_count/failed_count and
// started_at/finished_at are written by the D16 static.warm worker and are
// only read back here for list/detail progress.
//
// URLs is the explicit list of page URLs this task warms. It is the simplified
// Go-side contract the card specifies (register(urls, force_refresh)); v11
// stores page_types/type_ids instead and resolves URLs at runtime, which the
// D16 worker + the SSR integration own. Stored as a JSON array via
// datatypes.JSONSlice so the list round-trips byte-for-byte.
type Task struct {
	ID           int64                       `gorm:"column:id;primaryKey;autoIncrement"`
	Status       Status                      `gorm:"column:status;not null;default:0;index:idx_status"`
	RequestedBy  *int64                      `gorm:"column:requested_by"`
	URLs         datatypes.JSONSlice[string] `gorm:"column:urls;type:json;not null"`
	ForceRefresh bool                        `gorm:"column:force_refresh;not null;default:0"`
	TotalPlanned *int                        `gorm:"column:total_planned"`
	SuccessCount int                         `gorm:"column:success_count;not null;default:0"`
	FailedCount  int                         `gorm:"column:failed_count;not null;default:0"`
	ErrorMessage *string                     `gorm:"column:error_message;type:text"`
	CreatedAt    time.Time                   `gorm:"column:created_at"`
	StartedAt    *time.Time                  `gorm:"column:started_at"`
	FinishedAt   *time.Time                  `gorm:"column:finished_at"`
}

// TableName returns the literal v11 table name.
func (Task) TableName() string { return "static_warm_task" }

// Lock is one `static_warm_lock` row: a single global row keyed by the fixed
// lock_key "static_warm" (unlike schedule_lock there is exactly one warm task
// kind). status is idle/running; current_task_id points at the running task.
type Lock struct {
	LockKey       string    `gorm:"column:lock_key;primaryKey;size:32"`
	Status        string    `gorm:"column:status;size:16;not null;default:idle"`
	CurrentTaskID *int64    `gorm:"column:current_task_id"`
	UpdatedAt     time.Time `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (Lock) TableName() string { return "static_warm_lock" }
