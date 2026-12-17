// Package datareplace implements DataReplaceTaskService — the D16 批量数据替换
// service. It owns the data_replace_task / data_replace_task_row tables and the
// three methods that back POST /admin/data-replace/preview, POST
// /admin/data-replace and POST /admin/batch-player:
//
//   - PreviewGeneric / PreviewPlayer: read-only; the fingerprint is a sha256 over
//     `id + 当前字段内容` for every matched row (v11 fingerprintPart), so a later
//     content change invalidates it even when the matched id set is unchanged.
//   - SubmitGeneric / SubmitPlayer: recompute the same fingerprint and compare it
//     with the client's via constant-time compare; a mismatch is 409
//     data_replace_fingerprint_stale and NO task row is created.
//   - Execute: phase 1 scans matched rows page-by-page WITHOUT a lock (id > last
//     cursor, LIMIT CHUNK_SIZE); phase 2 locks each chunk by primary key
//     (WHERE id IN (...) FOR UPDATE) and re-checks the current value per row — a
//     row changed since phase 1 is skipped and its old_value/current_value are
//     snapshotted, never silently overwritten.
//
// It reuses the generic task foundation's verdict enum (service/jobs/task
// ClaimOutcome) and the registered data.replace queue name, but builds its own
// task table because the columns (kind / match_mode / search_value / fingerprint
// / matched/replaced/skipped_count) are datareplace-specific. The HTTP routes
// (V04983/V05044/V05095/V05159) are wired by the integrator; this package is the
// service layer only.
//
// v11 references: app/common/service/data/DataReplaceTaskService.php,
// app/common/service/data/DataFieldWhitelist.php,
// app/common/job/Data/DataReplaceJob.php; domains/16-jobs.md §A/B/G05.
package datareplace

import (
	"time"
)

// Kind distinguishes the two batch-replace endpoints (v11 data_replace_task.kind).
type Kind int8

const (
	// KindDataReplace is POST /admin/data-replace (generic table/field replace).
	KindDataReplace Kind = 0
	// KindBatchPlayer is POST /admin/batch-player (player/server flag replace).
	KindBatchPlayer Kind = 1
)

// Status is the task three-state machine (v11 queued→running→done|failed).
type Status int8

const (
	StatusQueued  Status = 0
	StatusRunning Status = 1
	StatusDone    Status = 2
	StatusFailed  Status = 3
)

// String returns the stable status name used in views.
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// MatchMode is the match strategy (v11 data_replace_task.match_mode).
type MatchMode int8

const (
	// MatchExact is whole-value equality.
	MatchExact MatchMode = 0
	// MatchContains is substring match (LIKE %escaped%).
	MatchContains MatchMode = 1
)

// parseMatchMode maps the API literal onto the integer enum (v11 parseMatchMode:
// anything other than "exact" is "contains").
func parseMatchMode(s string) MatchMode {
	if s == "exact" {
		return MatchExact
	}
	return MatchContains
}

// String returns the API literal for the mode.
func (m MatchMode) String() string {
	if m == MatchExact {
		return "exact"
	}
	return "contains"
}

// RowStatus is data_replace_task_row.status (replaced / skipped).
type RowStatus int8

const (
	// RowReplaced means the row was actually replaced.
	RowReplaced RowStatus = 0
	// RowSkipped means the recheck found the value had changed since phase 1.
	RowSkipped RowStatus = 1
)

// String returns the API literal for the row status.
func (r RowStatus) String() string {
	if r == RowSkipped {
		return "skipped"
	}
	return "replaced"
}

// Tuning constants mirrored from v11 DataReplaceTaskService.
const (
	// ChunkSize is both the cursor page size and the FOR UPDATE chunk size
	// (v11 CHUNK_SIZE=500): small enough to keep per-chunk lock time short,
	// large enough to avoid an excessive transaction count.
	ChunkSize = 500
	// SampleSize is the preview sample / detail rows page size (SAMPLE_SIZE).
	SampleSize = 20
	// SampleValueChars truncates a long field value in a preview sample
	// (SAMPLE_VALUE_CHARS, issue #253).
	SampleValueChars = 500
)

// Task table names (v11 SELF_TABLES guard: a super-admin replace must never
// target the task tables themselves).
const (
	taskTable = "data_replace_task"
	rowTable  = "data_replace_task_row"
)

// DataReplaceTask is the data_replace_task row (v11 §B): kind, status,
// table_name/field_name, match_mode, search/replace values, filters (JSON),
// fingerprint and the matched/replaced/skipped counters.
type DataReplaceTask struct {
	ID            uint64     `gorm:"primaryKey"`
	Kind          Kind       `gorm:"not null;default:0"`
	Status        Status     `gorm:"index;not null;default:0"`
	TargetTable   string     `gorm:"column:table_name;size:191;not null"`
	FieldName     string     `gorm:"column:field_name;size:191;not null"`
	MatchMode     MatchMode  `gorm:"column:match_mode;not null;default:0"`
	SearchValue   string     `gorm:"column:search_value;type:text;not null"`
	ReplaceValue  string     `gorm:"column:replace_value;type:text;not null"`
	Filters       *string    `gorm:"column:filters;type:text"`
	Fingerprint   string     `gorm:"column:fingerprint;size:64;not null"`
	MatchedCount  int64      `gorm:"column:matched_count;not null;default:0"`
	ReplacedCount *int64     `gorm:"column:replaced_count"`
	SkippedCount  *int64     `gorm:"column:skipped_count"`
	ErrorMessage  *string    `gorm:"column:error_message;type:text"`
	CreatedBy     *uint64    `gorm:"column:created_by"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
	StartedAt     *time.Time `gorm:"column:started_at"`
	FinishedAt    *time.Time `gorm:"column:finished_at"`
}

// TableName pins the task table.
func (DataReplaceTask) TableName() string { return taskTable }

// DataReplaceTaskRow is one per-row snapshot for manual review (v11 §B): a
// skipped row records old_value + current_value, a replaced row records
// old_value (current_value is null).
type DataReplaceTaskRow struct {
	ID           uint64    `gorm:"primaryKey"`
	TaskID       uint64    `gorm:"column:task_id;index;not null"`
	RowID        uint64    `gorm:"column:row_id;not null"`
	Status       RowStatus `gorm:"column:status;not null;default:0"`
	OldValue     string    `gorm:"column:old_value;type:text"`
	CurrentValue *string   `gorm:"column:current_value;type:text"`
	CreatedAt    time.Time `gorm:"column:created_at"`
}

// TableName pins the row table.
func (DataReplaceTaskRow) TableName() string { return rowTable }

// Filter carries the optional narrowing conditions shared by preview and submit
// (v11 normalizeFilters): id range, category, and the super-admin-only arbitrary
// WHERE (not supported in this slice — see ErrWhereUnsupported).
type Filter struct {
	IDMin  *uint64 `json:"id_min,omitempty"`
	IDMax  *uint64 `json:"id_max,omitempty"`
	TypeID *uint64 `json:"type_id,omitempty"`
	Where  string  `json:"where,omitempty"`
}

// PreviewSample is one row of a preview response (id + truncated value).
type PreviewSample struct {
	ID    uint64
	Value string
}

// Preview is the read-only preview result (v11 buildPreview).
type Preview struct {
	Table        string
	Field        string
	MatchMode    string
	Search       string
	MatchedCount int
	Fingerprint  string
	Sample       []PreviewSample
}

// ExecuteResult is the execute() summary (matched/replaced/skipped).
type ExecuteResult struct {
	Matched  int
	Replaced int
	Skipped  int
}

// RowView is one data_replace_task_row in a task detail view.
type RowView struct {
	RowID        uint64
	Status       string
	OldValue     string
	CurrentValue *string
}

// TaskView is the task detail returned by submit/detail (v11 detail()).
type TaskView struct {
	ID            uint64
	Kind          string
	Status        string
	Table         string
	Field         string
	MatchMode     string
	Search        string
	Replace       string
	Filters       map[string]any
	MatchedCount  int64
	ReplacedCount *int64
	SkippedCount  *int64
	ErrorMessage  *string
	CreatedBy     *uint64
	CreatedAt     time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	// TaskIDs lists every registered task id for a batch-player target=all
	// submit (each table registers its own task); empty for single-table paths.
	TaskIDs       []uint64
	Rows          []RowView
	RowsTotal     int64
	RowsTruncated bool
}

// FieldInfo is one replaceable field of a table (v11 listFields).
type FieldInfo struct {
	Field string
	Type  string
}

// TableFields is one table's replaceable field list (v11 listFields).
type TableFields struct {
	Table  string
	Fields []FieldInfo
}
