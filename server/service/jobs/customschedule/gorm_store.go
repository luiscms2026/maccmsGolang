package customschedule

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `custom_schedule_task`
// table. The schema is created by migrations (see migrations.go), not here. The
// SQLite dialector used by the regression tests strips the FOR clause but still
// serializes via its own write lock when opened with `_txlock=immediate`, which
// the ClaimRun/name-uniqueness tests rely on.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// taskRow is the `custom_schedule_task` projection. Param is stored as JSON
// text; timestamps are stored as the v11 'Y-m-d H:i:s' UTC literal (see
// formatTime/parseTime).
type taskRow struct {
	ID           int64   `gorm:"column:id;primaryKey"`
	Name         string  `gorm:"column:name"`
	Description  string  `gorm:"column:description"`
	ActionType   string  `gorm:"column:action_type"`
	Param        string  `gorm:"column:param"`
	ScheduleType string  `gorm:"column:schedule_type"`
	IntervalSec  *int64  `gorm:"column:interval_sec"`
	Weeks        *string `gorm:"column:weeks"`
	Hours        *string `gorm:"column:hours"`
	Status       int8    `gorm:"column:status"`
	LastRunAt    *string `gorm:"column:last_run_at"`
	LastStatus   *string `gorm:"column:last_status"`
	LastError    *string `gorm:"column:last_error"`
	NextRunAt    string  `gorm:"column:next_run_at"`
	ClaimSeq     int64   `gorm:"column:claim_seq"`
	CreatedBy    int64   `gorm:"column:created_by"`
	CreatedAt    string  `gorm:"column:created_at"`
	UpdatedAt    string  `gorm:"column:updated_at"`
}

// TableName pins the table to v11's custom_schedule_task.
func (taskRow) TableName() string { return "custom_schedule_task" }

// rowToTask maps a stored row onto the public Task view.
func (r taskRow) rowToTask() (Task, error) {
	task := Task{
		ID:           r.ID,
		Name:         r.Name,
		Description:  r.Description,
		ActionType:   r.ActionType,
		ScheduleType: r.ScheduleType,
		IntervalSec:  r.IntervalSec,
		Weeks:        r.Weeks,
		Hours:        r.Hours,
		Status:       int(r.Status),
		NextRunAt:    parseTime(r.NextRunAt),
		ClaimSeq:     r.ClaimSeq,
		CreatedBy:    r.CreatedBy,
		CreatedAt:    parseTime(r.CreatedAt),
		UpdatedAt:    parseTime(r.UpdatedAt),
	}
	if r.Param == "" || r.Param == "null" {
		task.Param = map[string]any{}
	} else if err := json.Unmarshal([]byte(r.Param), &task.Param); err != nil {
		return Task{}, err
	}
	if r.LastRunAt != nil {
		t := parseTime(*r.LastRunAt)
		task.LastRunAt = &t
	}
	task.LastStatus = r.LastStatus
	task.LastError = r.LastError
	return task, nil
}

// taskToRow maps a public Task view onto a stored row.
func taskToRow(t Task) (taskRow, error) {
	row := taskRow{
		ID:           t.ID,
		Name:         t.Name,
		Description:  t.Description,
		ActionType:   t.ActionType,
		ScheduleType: t.ScheduleType,
		IntervalSec:  t.IntervalSec,
		Weeks:        t.Weeks,
		Hours:        t.Hours,
		Status:       int8(t.Status),
		NextRunAt:    formatTime(t.NextRunAt),
		ClaimSeq:     t.ClaimSeq,
		CreatedBy:    t.CreatedBy,
		CreatedAt:    formatTime(t.CreatedAt),
		UpdatedAt:    formatTime(t.UpdatedAt),
	}
	param := t.Param
	if param == nil {
		param = map[string]any{}
	}
	b, err := json.Marshal(param)
	if err != nil {
		return taskRow{}, err
	}
	row.Param = string(b)
	if t.LastRunAt != nil {
		s := formatTime(*t.LastRunAt)
		row.LastRunAt = &s
	}
	row.LastStatus = t.LastStatus
	row.LastError = t.LastError
	return row, nil
}

// List implements Store.
func (s *GormStore) List(ctx context.Context, page, perPage int, status *int, actionType *string) (TaskPage, error) {
	page, perPage = normalizePage(page, perPage)
	q := s.db.WithContext(ctx).Model(&taskRow{})
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	if actionType != nil {
		q = q.Where("action_type = ?", *actionType)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return TaskPage{}, err
	}
	var rows []taskRow
	if err := q.Order("id ASC").Limit(perPage).Offset((page - 1) * perPage).Find(&rows).Error; err != nil {
		return TaskPage{}, err
	}
	items := make([]Task, len(rows))
	for i, r := range rows {
		t, err := r.rowToTask()
		if err != nil {
			return TaskPage{}, err
		}
		items[i] = t
	}
	return TaskPage{Items: items, Total: total}, nil
}

// Get implements Store.
func (s *GormStore) Get(ctx context.Context, id int64) (Task, error) {
	var row taskRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return row.rowToTask()
}

// Create implements Store.
func (s *GormStore) Create(ctx context.Context, task Task) (Task, error) {
	row, err := taskToRow(task)
	if err != nil {
		return Task{}, err
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return Task{}, ErrNameDuplicate
		}
		return Task{}, err
	}
	return s.Get(ctx, row.ID)
}

// Update implements Store.
func (s *GormStore) Update(ctx context.Context, id int64, attrs TaskAttrs, now time.Time) (Task, error) {
	param := attrs.Param
	if param == nil {
		param = map[string]any{}
	}
	paramJSON, err := json.Marshal(param)
	if err != nil {
		return Task{}, err
	}

	res := s.db.WithContext(ctx).Model(&taskRow{}).Where("id = ?", id).Updates(map[string]any{
		"name":          attrs.Name,
		"description":   attrs.Description,
		"action_type":   attrs.ActionType,
		"param":         string(paramJSON),
		"schedule_type": attrs.ScheduleType,
		"interval_sec":  attrs.IntervalSec,
		"weeks":         attrs.Weeks,
		"hours":         attrs.Hours,
		"status":        attrs.Status,
		"next_run_at":   formatTime(attrs.NextRunAt),
		"updated_at":    formatTime(now),
	})
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			return Task{}, ErrNameDuplicate
		}
		return Task{}, res.Error
	}
	// RowsAffected is unreliable here (MySQL reports 0 when no value changed),
	// so existence is confirmed by re-reading: a concurrently deleted row
	// surfaces ErrNotFound.
	return s.Get(ctx, id)
}

// Delete implements Store.
func (s *GormStore) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&taskRow{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// BatchStatus implements Store: set status on the existing ids and return the
// count of existing ids (not affected rows).
func (s *GormStore) BatchStatus(ctx context.Context, ids []int64, status int) (int, error) {
	var count int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []int64
		if err := tx.Model(&taskRow{}).Where("id IN ?", ids).Pluck("id", &existing).Error; err != nil {
			return err
		}
		if len(existing) == 0 {
			return nil
		}
		if err := tx.Model(&taskRow{}).Where("id IN ?", existing).
			Updates(map[string]any{"status": status, "updated_at": formatTime(time.Now().UTC())}).Error; err != nil {
			return err
		}
		count = len(existing)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// ClaimRun implements Store: the optimistic-concurrency condition update
// (WHERE id AND next_run_at = expectedNextRunAt AND claim_seq = expectedClaimSeq).
// claim_seq is bumped unconditionally so the condition-update affected-row count
// is a reliable concurrency verdict (issue #18); zero affected rows → ErrBusy.
func (s *GormStore) ClaimRun(ctx context.Context, id int64, expectedNextRunAt time.Time, expectedClaimSeq int64, now time.Time, nextRunAt time.Time) (Task, error) {
	res := s.db.WithContext(ctx).Model(&taskRow{}).
		Where("id = ? AND next_run_at = ? AND claim_seq = ?", id, formatTime(expectedNextRunAt), expectedClaimSeq).
		Updates(map[string]any{
			"next_run_at": formatTime(nextRunAt),
			"last_run_at": formatTime(now),
			"updated_at":  formatTime(now),
			"claim_seq":   gorm.Expr("claim_seq + 1"),
		})
	if res.Error != nil {
		return Task{}, res.Error
	}
	if res.RowsAffected == 0 {
		// The condition update matched nothing: either the row is gone or the
		// dispatcher / a concurrent run already claimed it (the optimistic lock
		// field moved). Report busy (v11 CustomScheduleTaskBusy); a missing row
		// is distinguished by a follow-up existence check.
		if _, err := s.Get(ctx, id); errors.Is(err, ErrNotFound) {
			return Task{}, ErrNotFound
		}
		return Task{}, ErrBusy
	}
	return s.Get(ctx, id)
}

// isUniqueViolation reports whether err is a unique-constraint violation on any
// supported dialect (SQLite / MySQL). The unique index uk_name is the
// last-resort guard against a concurrent duplicate-name insert.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return containsFold(msg, "unique constraint") ||
		containsFold(msg, "duplicate entry") ||
		containsFold(msg, "duplicate key")
}

func containsFold(s, substr string) bool {
	if len(substr) == 0 {
		return true
	}
	if len(substr) > len(s) {
		return false
	}
	for i := 0; i+len(substr) <= len(s); i++ {
		if equalFoldASCII(s[i:i+len(substr)], substr) {
			return true
		}
	}
	return false
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
