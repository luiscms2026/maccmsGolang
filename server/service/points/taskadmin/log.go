package taskadmin

import (
	"context"
	"time"
)

// LogFilter narrows the admin task-log list (v11 TaskService::adminListLogs
// query params). A nil UserID/TaskID/Status means "no filter". From/To are the
// log_date closed-interval bounds ("2006-01-02" or "2006-01-02 15:04:05"); both
// must be empty or both present — a lone bound is rejected validation_failed.
type LogFilter struct {
	UserID *int64
	TaskID *int64
	Status *int
	From   string
	To     string
}

// LogService implements the D18 任务记录后台只读列表 + 批量删除 slice
// (v11 TaskLog controller + TaskService::adminListLogs/adminDeleteLogs). It
// owns the query-shape validation (status range, from/to pairing and the 90-day
// span limit); the store owns the filter application, the id-desc ordering, the
// pagination and the user_name/task_name resolution.
type LogService struct {
	store LogStore
	now   func() time.Time
}

// NewLogService builds a task-log admin service over the given store.
func NewLogService(store LogStore) *LogService {
	return &LogService{store: store, now: time.Now}
}

// LogStore is the persistence boundary for the task_log admin read/delete. A
// GORM adapter implements it against the v11 task_log / user / task tables;
// in-memory test doubles back tests and local dev. The method names differ
// from AdminStore (List/Delete) so a single in-memory double can implement both
// interfaces.
type LogStore interface {
	// ListLogs returns one page of task_log rows ordered id desc (with the
	// resolved user_name / task_name, empty string when the referenced row is
	// gone), filtered by the already-validated filter, plus the total
	// matching-row count. page is 1-indexed; perPage is the page size (the HTTP
	// adapter bounds it to 1..100).
	ListLogs(ctx context.Context, f LogFilter, page, perPage int) ([]AdminTaskLog, int, error)
	// DeleteLogs removes the rows with the given ids (already validated:
	// non-empty, deduped, positive, ≤1000) and returns the number of rows
	// actually deleted.
	DeleteLogs(ctx context.Context, ids []int64) (int, error)
}

// maxLogRange is the v11 LOG_MAX_RANGE_SECONDS (90 days): the widest allowed
// [from,to] span for the task_log admin list, mirroring MailService's
// adminListLogs bound.
const maxLogRange = 90 * 24 * time.Hour

// logDateLayouts are the accepted log_date bound forms (v11 `strtotime`
// accepts both a date and a full datetime; the column is a DATE).
var logDateLayouts = []string{"2006-01-02", "2006-01-02 15:04:05"}

// List returns one page of task_log rows ordered id desc, filtered by f.
// It validates the filter first: a status outside {0,1,2}, a lone from/to, an
// unparseable bound, to < from, or a span over 90 days returns
// ErrAdminValidation (validation_failed, 422), mirroring v11's cross-field
// rules in adminListLogs.
func (s *LogService) List(ctx context.Context, f LogFilter, page, perPage int) ([]AdminTaskLog, int, error) {
	if err := validateLogFilter(f); err != nil {
		return nil, 0, err
	}
	return s.store.ListLogs(ctx, f, page, perPage)
}

// Delete removes the task_log rows with the given ids and returns the deleted
// count. The ids are deduped (v11 adminDeleteLogs `array_unique`); an empty
// result, more than 1000 ids, or any non-positive id returns ErrAdminValidation
// (validation_failed, 422), mirroring TaskLogIdsValidate. There is no
// `{all:true}` form and no extra guard on status=1 (claimable) rows — v11
// deliberately allows deleting them (the member forfeits the unclaimed reward).
func (s *LogService) Delete(ctx context.Context, ids []int64) (int, error) {
	deduped := dedupIDs(ids)
	if len(deduped) == 0 {
		return 0, ErrAdminValidation
	}
	if len(deduped) > 1000 {
		return 0, ErrAdminValidation
	}
	for _, id := range deduped {
		if id < 1 {
			return 0, ErrAdminValidation
		}
	}
	return s.store.DeleteLogs(ctx, deduped)
}

// validateLogFilter enforces the v11 AdminTaskLogsListValidate + the service
// cross-field rules for from/to. user_id / task_id use v11 strict_uint: a
// negative value is validation_failed (the Go int64 arrives as a signed value
// from the query parser, so the non-negativity is enforced here rather than in
// the HTTP layer).
func validateLogFilter(f LogFilter) error {
	if f.UserID != nil && *f.UserID < 0 {
		return ErrAdminValidation
	}
	if f.TaskID != nil && *f.TaskID < 0 {
		return ErrAdminValidation
	}
	if f.Status != nil && (*f.Status < 0 || *f.Status > 2) {
		return ErrAdminValidation
	}

	hasFrom := f.From != ""
	hasTo := f.To != ""
	if hasFrom != hasTo {
		return ErrAdminValidation
	}
	if hasFrom && hasTo {
		from, err := parseLogDate(f.From)
		if err != nil {
			return ErrAdminValidation
		}
		to, err := parseLogDate(f.To)
		if err != nil {
			return ErrAdminValidation
		}
		if to.Before(from) {
			return ErrAdminValidation
		}
		if to.Sub(from) > maxLogRange {
			return ErrAdminValidation
		}
	}
	return nil
}

// parseLogDate parses a log_date bound in either the v11 date or datetime form.
func parseLogDate(s string) (time.Time, error) {
	for _, layout := range logDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, ErrAdminValidation
}

// dedupIDs removes duplicates while preserving first-seen order.
func dedupIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
