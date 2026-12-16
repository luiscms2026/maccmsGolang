package schedule

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore adapts Store to a *gorm.DB over the v11 `schedule_lock` and
// `schedule_run` tables. TriggerRun runs in one transaction with the
// schedule_lock row locked via SELECT ... FOR UPDATE (clause.Locking), so two
// concurrent triggers for the same key serialize and the second observes the
// first's committed running state (v11 ScheduleService::trigger). The schema is
// created by migrations, not here. The SQLite dialector strips the FOR clause
// but still serializes via its own write lock when opened with
// `_txlock=immediate`, which the regression tests rely on.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// scheduleLockRow is the minimal `schedule_lock` projection this slice touches
// (v11: PK schedule_key; status, current_run_id, enabled tinyint, updated_at).
type scheduleLockRow struct {
	ScheduleKey  string `gorm:"column:schedule_key;primaryKey"`
	Status       string `gorm:"column:status"`
	CurrentRunID *int64 `gorm:"column:current_run_id"`
	Enabled      int8   `gorm:"column:enabled"`
}

// TableName pins the table to v11's schedule_lock.
func (scheduleLockRow) TableName() string { return "schedule_lock" }

// scheduleRunRow is the `schedule_run` projection. Timestamps are stored as the
// v11 'Y-m-d H:i:s' string; runToScheduleRunRow / toRun convert to/from the
// time.Time used by the public Run view.
type scheduleRunRow struct {
	ID          int64   `gorm:"column:id;primaryKey"`
	ScheduleKey string  `gorm:"column:schedule_key"`
	TriggerType string  `gorm:"column:trigger_type"`
	Status      string  `gorm:"column:status"`
	AdminID     *int64  `gorm:"column:admin_id"`
	StartedAt   string  `gorm:"column:started_at"`
	FinishedAt  *string `gorm:"column:finished_at"`
	Output      *string `gorm:"column:output"`
}

// TableName pins the table to v11's schedule_run.
func (scheduleRunRow) TableName() string { return "schedule_run" }

// toRun maps a stored row onto the public Run view. Times are parsed flexibly:
// the production MySQL dialector is opened with parseTime=true, so the driver
// returns DATETIME columns as time.Time and database/sql re-formats them as
// RFC3339Nano when scanned into a string column; the SQLite regression schema
// returns the bare v11 'Y-m-d H:i:s' string. Both are accepted so the row
// round-trips under either dialector (an unparseable value yields the zero
// time, which the watchdog treats as stuck — same as v11's behaviour against a
// corrupt row).
func (r scheduleRunRow) toRun() Run {
	run := Run{
		ID:          r.ID,
		ScheduleKey: r.ScheduleKey,
		TriggerType: r.TriggerType,
		Status:      r.Status,
		AdminID:     r.AdminID,
	}
	run.StartedAt = parseRunTime(r.StartedAt)
	if r.FinishedAt != nil {
		t := parseRunTime(*r.FinishedAt)
		run.FinishedAt = &t
	}
	run.Output = r.Output
	return run
}

// parseRunTime parses one schedule_run datetime value read from the store. It
// accepts the v11 'Y-m-d H:i:s' literal (SQLite regression schema) and the
// RFC3339/RFC3339Nano text database/sql produces when a parseTime=true MySQL
// dialector scans a DATETIME into a string column. An empty or unparseable
// value returns the zero time.
func parseRunTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// runToScheduleRunRow maps a public Run view onto a stored row.
func runToScheduleRunRow(run Run) scheduleRunRow {
	row := scheduleRunRow{
		ID:          run.ID,
		ScheduleKey: run.ScheduleKey,
		TriggerType: run.TriggerType,
		Status:      run.Status,
		AdminID:     run.AdminID,
		// Store in UTC so toRun's UTC parse round-trips the same instant and the
		// watchdog comparison (now.Sub(StartedAt)) stays correct regardless of
		// the clock's location.
		StartedAt: run.StartedAt.UTC().Format(timeLayout),
	}
	if run.FinishedAt != nil {
		s := run.FinishedAt.Format(timeLayout)
		row.FinishedAt = &s
	}
	row.Output = run.Output
	return row
}

// TriggerRun implements Store.
func (s *GormStore) TriggerRun(ctx context.Context, key string, adminID int64, toggleable bool, now time.Time, watchdog time.Duration) (Run, error) {
	var out Run
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lk scheduleLockRow
		err := tx.WithContext(ctx).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("schedule_key = ?", key).
			First(&lk).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrLockRowMissing
		}
		if err != nil {
			return err
		}

		var current *Run
		if lk.CurrentRunID != nil {
			var curRow scheduleRunRow
			err := tx.WithContext(ctx).Where("id = ?", *lk.CurrentRunID).First(&curRow).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err == nil {
				cur := curRow.toRun()
				current = &cur
			}
		}

		abortErr, reset := evaluateTriggerLock(toggleable, lk.Enabled != 0, lk.Status, current, now, watchdog)
		if abortErr != nil {
			return abortErr
		}

		if reset {
			if err := tx.WithContext(ctx).Model(&scheduleRunRow{}).
				Where("id = ? AND status = ?", *lk.CurrentRunID, RunStatusRunning).
				Updates(map[string]any{
					"status":      RunStatusFailed,
					"finished_at": now.UTC().Format(timeLayout),
					"output":      watchdogOutput(watchdog),
				}).Error; err != nil {
				return err
			}
		}

		run := Run{
			ScheduleKey: key,
			TriggerType: triggerTypeManual,
			Status:      RunStatusRunning,
			AdminID:     &adminID,
			StartedAt:   now,
		}
		row := runToScheduleRunRow(run)
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}

		if err := tx.WithContext(ctx).Model(&scheduleLockRow{}).
			Where("schedule_key = ?", key).
			Updates(map[string]any{
				"status":         RunStatusRunning,
				"current_run_id": row.ID,
			}).Error; err != nil {
			return err
		}

		out = row.toRun()
		return nil
	})
	if err != nil {
		return Run{}, err
	}
	return out, nil
}

// FailRun implements Store. It delegates to FinishRun with the failed status
// (the enqueue-failure compensation path).
func (s *GormStore) FailRun(ctx context.Context, key string, runID int64, now time.Time, output string) error {
	return s.FinishRun(ctx, key, runID, RunStatusFailed, output, now)
}

// GetRun implements Store.
func (s *GormStore) GetRun(ctx context.Context, runID int64) (Run, error) {
	var row scheduleRunRow
	err := s.db.WithContext(ctx).Where("id = ?", runID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Run{}, ErrRunNotFound
	}
	if err != nil {
		return Run{}, err
	}
	return row.toRun(), nil
}

// FinishRun implements Store: mark the run terminal (success/failed) with
// output and reset the schedule_lock to idle in one transaction. Both writes
// are conditional (run guarded by status='running', lock guarded by
// current_run_id=runID), mirroring v11 RunJob's status update + finally reset.
func (s *GormStore) FinishRun(ctx context.Context, key string, runID int64, status string, output string, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).Model(&scheduleRunRow{}).
			Where("id = ? AND status = ?", runID, RunStatusRunning).
			Updates(map[string]any{
				"status":      status,
				"finished_at": now.UTC().Format(timeLayout),
				"output":      output,
			}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&scheduleLockRow{}).
			Where("schedule_key = ? AND current_run_id = ?", key, runID).
			Updates(map[string]any{
				"status":         "idle",
				"current_run_id": nil,
			}).Error; err != nil {
			return err
		}
		return nil
	})
}

// SetEnabled implements Store.
func (s *GormStore) SetEnabled(ctx context.Context, key string, enabled bool, _ time.Time) error {
	var count int64
	if err := s.db.WithContext(ctx).Model(&scheduleLockRow{}).
		Where("schedule_key = ?", key).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrLockRowMissing
	}
	val := int8(0)
	if enabled {
		val = 1
	}
	return s.db.WithContext(ctx).Model(&scheduleLockRow{}).
		Where("schedule_key = ?", key).Update("enabled", val).Error
}

// ListRuns implements Store.
func (s *GormStore) ListRuns(ctx context.Context, key string, page, perPage int) (RunPage, error) {
	page, perPage = normalizePage(page, perPage)
	var total int64
	if err := s.db.WithContext(ctx).Model(&scheduleRunRow{}).
		Where("schedule_key = ?", key).Count(&total).Error; err != nil {
		return RunPage{}, err
	}
	var rows []scheduleRunRow
	if err := s.db.WithContext(ctx).Where("schedule_key = ?", key).
		Order("id DESC").Limit(perPage).Offset((page - 1) * perPage).
		Find(&rows).Error; err != nil {
		return RunPage{}, err
	}
	items := make([]Run, len(rows))
	for i, r := range rows {
		items[i] = r.toRun()
	}
	return RunPage{Items: items, Total: total}, nil
}

// DisabledKeys implements Store.
func (s *GormStore) DisabledKeys(ctx context.Context) ([]string, error) {
	var keys []string
	if err := s.db.WithContext(ctx).Model(&scheduleLockRow{}).
		Where("enabled = ?", 0).Pluck("schedule_key", &keys).Error; err != nil {
		return nil, err
	}
	return keys, nil
}

// LatestRunsByKey implements Store.
func (s *GormStore) LatestRunsByKey(ctx context.Context) (map[string]Run, error) {
	var rows []scheduleRunRow
	if err := s.db.WithContext(ctx).Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]Run, len(rows))
	for _, r := range rows {
		if _, ok := out[r.ScheduleKey]; !ok {
			out[r.ScheduleKey] = r.toRun()
		}
	}
	return out, nil
}
