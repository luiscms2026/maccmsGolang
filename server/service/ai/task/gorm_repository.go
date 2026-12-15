package task

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormRepository adapts Repository to a *gorm.DB over the v11 `ai_task` table
// (migration 20260920000601 plus the scope / system_prompt / task_kind /
// params / result alters). Each Mark* transition is one raw conditional UPDATE
// guarded by the expected old status, so it genuinely serializes concurrent
// claims and late duplicate deliveries at the database level (the RowsAffected
// count is the mutex; there is never a read-then-write).
//
// The schema itself is created by migrations (owned by the D16a task-base
// slice), not here. This adapter only expresses the Repository contract over
// that column shape; its test builds a minimal synthetic ai_task schema in
// SQLite to prove the conditional-update semantics.
type GormRepository struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormRepository returns a GormRepository backed by db. Timestamps default
// to time.Now and are written in the v11 `Y-m-d H:i:s` layout.
func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db, now: time.Now}
}

var _ Repository = (*GormRepository)(nil)

// SetNow overrides the timestamp clock (test hook; same package).
func (r *GormRepository) SetNow(fn func() time.Time) {
	if fn != nil {
		r.now = fn
	}
}

func (r *GormRepository) nowString() string { return r.now().Format(createdLayout) }

// taskInsertRow is the GORM insert shape for ai_task. It exists so Create can
// populate the auto-increment id portably (MySQL and SQLite both report the
// id through the driver's LastInsertId); the columns pinned via Select are the
// ones Insert writes, so zero values (status=0, attempts=0) are still emitted.
type taskInsertRow struct {
	ID              int64   `gorm:"primaryKey;column:id"`
	Status          Status  `gorm:"column:status"`
	Scope           string  `gorm:"column:scope"`
	Driver          string  `gorm:"column:driver"`
	Model           string  `gorm:"column:model"`
	Prompt          string  `gorm:"column:prompt"`
	PromptVersion   string  `gorm:"column:prompt_version"`
	MaxOutputTokens int     `gorm:"column:max_output_tokens"`
	Context         *string `gorm:"column:context"`
	SystemPrompt    *string `gorm:"column:system_prompt"`
	TaskKind        string  `gorm:"column:task_kind"`
	Params          *string `gorm:"column:params"`
	Attempts        int     `gorm:"column:attempts"`
	CreatedAt       string  `gorm:"column:created_at"`
	UpdatedAt       string  `gorm:"column:updated_at"`
}

// TableName pins the ai_task table for Create (GORM's default naming would
// otherwise derive task_insert_rows from the struct name).
func (taskInsertRow) TableName() string { return "ai_task" }

// optStr returns a pointer to s when s is non-empty, else nil (SQL NULL),
// mirroring the v11 nullable columns' default.
func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Insert implements Repository. It writes a queued row (status=0, attempts=0)
// with the NOT NULL columns plus the caller's optional context / system_prompt
// / params; output / output_tokens / cost_cents / error / result stay NULL.
func (r *GormRepository) Insert(ctx context.Context, in EnqueueInput) (int64, error) {
	ts := r.nowString()
	row := taskInsertRow{
		Status:          StatusQueued,
		Scope:           in.Scope,
		Driver:          in.Driver,
		Model:           in.Model,
		Prompt:          in.Prompt,
		PromptVersion:   in.PromptVersion,
		MaxOutputTokens: in.MaxOutputTokens,
		Context:         optStr(in.Context),
		SystemPrompt:    optStr(in.SystemPrompt),
		TaskKind:        in.TaskKind,
		Params:          optStr(in.Params),
		Attempts:        0,
		CreatedAt:       ts,
		UpdatedAt:       ts,
	}
	err := r.db.WithContext(ctx).
		Select("status", "scope", "driver", "model", "prompt", "prompt_version", "max_output_tokens",
			"context", "system_prompt", "task_kind", "params", "attempts", "created_at", "updated_at").
		Create(&row).Error
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

// Find implements Repository.
func (r *GormRepository) Find(ctx context.Context, id int64) (*Task, bool, error) {
	var (
		row             Task
		status          int
		output          sql.NullString
		outputTokens    sql.NullInt64
		costCents       sql.NullInt64
		errStr          sql.NullString
		contextStr      sql.NullString
		systemPromptStr sql.NullString
		paramsStr       sql.NullString
		resultStr       sql.NullString
	)
	err := r.db.WithContext(ctx).Raw(
		`SELECT id, status, scope, driver, model, prompt, prompt_version, max_output_tokens,
		        context, system_prompt, task_kind, params, attempts,
		        output, output_tokens, cost_cents, error, result, created_at, updated_at
		   FROM ai_task WHERE id = ?`, id,
	).Row().Scan(
		&row.ID, &status, &row.Scope, &row.Driver, &row.Model, &row.Prompt, &row.PromptVersion, &row.MaxOutputTokens,
		&contextStr, &systemPromptStr, &row.TaskKind, &paramsStr, &row.Attempts,
		&output, &outputTokens, &costCents, &errStr, &resultStr, &row.CreatedAt, &row.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	row.Status = Status(status)
	row.Context = contextStr.String
	row.SystemPrompt = systemPromptStr.String
	row.Params = paramsStr.String
	row.Output = output.String
	row.OutputTokens = int(outputTokens.Int64)
	row.CostCents = int(costCents.Int64)
	row.Error = errStr.String
	row.Result = resultStr.String
	return &row, true, nil
}

// MarkProcessing implements Repository: the guarded queued→processing claim.
func (r *GormRepository) MarkProcessing(ctx context.Context, id int64) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE ai_task SET status = ?, updated_at = ? WHERE id = ? AND status = ?",
		StatusProcessing, r.nowString(), id, StatusQueued,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// MarkDone implements Repository: the guarded processing→done completion. The
// result column is written in the same UPDATE as status=done so a reader that
// sees done necessarily sees the post-processing result (v11 P2-7: no
// "done first, result later" intermediate state).
func (r *GormRepository) MarkDone(ctx context.Context, id int64, out DoneInput) (bool, error) {
	var resultVal any
	if out.Result != nil {
		resultVal = *out.Result
	}
	res := r.db.WithContext(ctx).Exec(
		`UPDATE ai_task
		    SET status = ?, output = ?, output_tokens = ?, cost_cents = ?, result = ?, updated_at = ?
		  WHERE id = ? AND status = ?`,
		StatusDone, out.Output, out.OutputTokens, out.CostCents, resultVal, r.nowString(), id, StatusProcessing,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// MarkFailed implements Repository: the guarded processing→failed transition.
func (r *GormRepository) MarkFailed(ctx context.Context, id int64, reason string) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE ai_task SET status = ?, error = ?, updated_at = ? WHERE id = ? AND status = ?",
		StatusFailed, reason, r.nowString(), id, StatusProcessing,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ClaimRetry implements retryClaimer over ai_task: the guarded CAS that hands a
// retry-waiting processing row to one worker by clearing its recorded transient
// error only when status=1, attempts and the previous error text still match.
func (r *GormRepository) ClaimRetry(ctx context.Context, id int64, expectedAttempts int, expectedError string) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE ai_task SET error = NULL, updated_at = ? WHERE id = ? AND status = ? AND attempts = ? AND error = ?",
		r.nowString(), id, StatusProcessing, expectedAttempts, expectedError,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// RecordTransientError implements Repository: it records a retryable failure on
// a processing task without changing its status and increments attempts.
func (r *GormRepository) RecordTransientError(ctx context.Context, id int64, reason string) error {
	res := r.db.WithContext(ctx).Exec(
		"UPDATE ai_task SET error = ?, attempts = attempts + 1, updated_at = ? WHERE id = ? AND status = ?",
		reason, r.nowString(), id, StatusProcessing,
	)
	if res.Error != nil {
		return res.Error
	}
	return nil
}
