package task

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// Service owns the task state machine. Every write is a single condition
// update whose affected-row count is the concurrency verdict (v11 pattern:
// 条件更新查实际影响行数, unique key as last-resort guard). The caller injects
// the clock via Now for tests; it defaults to time.Now.
type Service struct {
	db  *gorm.DB
	Now func() time.Time
}

// New returns a Service backed by db.
func New(db *gorm.DB) *Service {
	return &Service{db: db, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// Enqueue creates (or returns) the task for a business key on a queue.
//
// Idempotency (同键幂等重投):
//   - The queue name must be registered in the QueueRegistry, otherwise
//     ErrUnknownQueue (正向防线).
//   - If a task with the same Key already exists, the canonical payload text is
//     compared byte-for-byte. Equal → the existing row is returned (with its
//     Result once done: 同键同参返回原结果). Different → ErrKeyConflict
//     (异参拒绝).
//   - Otherwise a new row is inserted with status=queued. The unique index on
//     Key is the last-resort guard against a concurrent double insert; on a
//     duplicate-key race the winner is re-read and the payload compared exactly
//     as above, so at most one row ever exists per key.
func (s *Service) Enqueue(ctx context.Context, spec EnqueueSpec) (Task, error) {
	if _, err := Registry.Get(spec.Queue); err != nil {
		return Task{}, err
	}
	if spec.Key == "" {
		return Task{}, errors.New("task: key is required")
	}
	if spec.Payload == "" {
		return Task{}, errors.New("task: payload is required")
	}
	maxAttempts := spec.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}

	now := s.now()
	row := Task{
		Key:         spec.Key,
		Queue:       spec.Queue,
		Payload:     spec.Payload,
		Status:      StatusQueued,
		MaxAttempts: maxAttempts,
		Recover:     spec.Recover,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	err := s.db.WithContext(ctx).Create(&row).Error
	if err == nil {
		return row, nil
	}
	if !isUniqueViolation(err) {
		return Task{}, err
	}

	// Duplicate key: another enqueue won the insert. Re-read and compare.
	return s.reconcileExisting(ctx, spec)
}

// reconcileExisting returns the existing task for spec.Key after comparing the
// payload: equal → the existing row; different → ErrKeyConflict.
func (s *Service) reconcileExisting(ctx context.Context, spec EnqueueSpec) (Task, error) {
	var existing Task
	if err := s.db.WithContext(ctx).Where("`key` = ?", spec.Key).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Task{}, ErrNotFound
		}
		return Task{}, err
	}
	if existing.Payload != spec.Payload {
		return Task{}, ErrKeyConflict
	}
	return existing, nil
}

// Get returns the task by id, or ErrNotFound.
func (s *Service) Get(ctx context.Context, id uint64) (Task, error) {
	var t Task
	if err := s.db.WithContext(ctx).First(&t, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Task{}, ErrNotFound
		}
		return Task{}, err
	}
	return t, nil
}

// claim performs the condition-update pickup and returns the raw post-condition
// state. It is shared by Claim (worker) and ClaimExclusive (trigger); the
// public methods differ only in how they interpret an already-running row.
func (s *Service) claim(ctx context.Context, id uint64) (ClaimOutcome, Task, error) {
	now := s.now()

	res := s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusQueued).
		Updates(map[string]any{
			"status":     StatusRunning,
			"attempts":   gorm.Expr("attempts + 1"),
			"started_at": now,
			"updated_at": now,
		})
	if res.Error != nil {
		return 0, Task{}, res.Error
	}
	if res.RowsAffected == 1 {
		t, err := s.Get(ctx, id)
		return ClaimedFresh, t, err
	}

	t, err := s.Get(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return AlreadyFinished, Task{}, nil
		}
		return 0, Task{}, err
	}
	if t.Status != StatusRunning {
		return AlreadyFinished, t, nil
	}
	return RecoveredFromCrash, t, nil
}

// Claim is the worker-side pickup (v11 BackupTaskService::claim): exactly one
// of any concurrent claims wins the queued→running transition (ClaimedFresh);
// every loser that finds the row already running observes RecoveredFromCrash.
//
// Outcomes:
//   - ClaimedFresh: this call won; execute the job.
//   - RecoveredFromCrash: a previous execution did not finish (single-consumer
//     queue semantics treat running as "the last execution died"). The caller
//     applies the task's Recover policy (ResumeAfterCrash).
//   - AlreadyFinished: the task is done/failed or does not exist; skip.
func (s *Service) Claim(ctx context.Context, id uint64) (ClaimOutcome, Task, error) {
	return s.claim(ctx, id)
}

// ClaimExclusive is the manual-trigger variant of Claim with a watchdog. It
// performs the same condition-update pickup, but when the row is already
// running it distinguishes a live execution (StartedAt within watchdog) from a
// stuck one (StartedAt older than watchdog):
//
//   - ClaimedFresh: won the transition; execute.
//   - ClaimedRunning: a live execution holds the task — the foundation-level
//     analogue of v11 422 schedule_already_running (同任务并发触发一个运行、
//     另一个 422).
//   - RecoveredFromCrash: started_at is older than watchdog; the previous
//     execution is presumed dead (v11 WATCHDOG_TIMEOUT_SECONDS=1800 analogue).
//   - AlreadyFinished: done/failed/missing.
//
// The watchdog is supplied by the caller (schedule uses 1800s) so the generic
// foundation does not hard-code a policy constant.
func (s *Service) ClaimExclusive(ctx context.Context, id uint64, watchdog time.Duration) (ClaimOutcome, Task, error) {
	outcome, t, err := s.claim(ctx, id)
	if err != nil || outcome != RecoveredFromCrash {
		return outcome, t, err
	}
	if t.StartedAt != nil && s.now().Sub(*t.StartedAt) > watchdog {
		return RecoveredFromCrash, t, nil
	}
	return ClaimedRunning, t, nil
}

// RestartAfterCrash confirms a RecoverRerun task "will really re-run" by
// refreshing started_at under a `WHERE status=running` condition update (留痕),
// the v11 BackupTaskService::restartAfterCrash equivalent. The affected-row
// count is deliberately ignored (MySQL counts changed values, not matched
// rows); the caller proceeds based on the Claim outcome, not this write.
func (s *Service) RestartAfterCrash(ctx context.Context, id uint64) error {
	now := s.now()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(map[string]any{"started_at": now, "updated_at": now}).Error
}

// ResetForRetry rolls a running task back to queued for an intentional,
// self-initiated retry (v11 resetForRetry): the worker is still alive and
// knows the error is transient, so the next delivery must be ClaimedFresh, not
// RecoveredFromCrash.
func (s *Service) ResetForRetry(ctx context.Context, id uint64) error {
	now := s.now()
	return s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(map[string]any{"status": StatusQueued, "updated_at": now}).Error
}

// Retry handles a transient failure while running with the limited-retry
// budget: if Attempts < MaxAttempts it resets the task back to queued (returns
// retried=true); otherwise it records the terminal failure (retried=false).
// This is the v11 `--tries` limit expressed in the row, so "失败终态留痕 +
// 有限重试" stays a single reusable rule instead of living in every worker.
func (s *Service) Retry(ctx context.Context, id uint64, errCode, errMsg string) (bool, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if t.Status != StatusRunning {
		return false, ErrNotRunning
	}
	if t.Attempts < t.MaxAttempts {
		return true, s.ResetForRetry(ctx, id)
	}
	return false, s.Fail(ctx, id, errCode, errMsg)
}

// ResumeAfterCrash resolves a RecoveredFromCrash claim according to the task's
// Recover policy:
//
//   - RecoverRerun (backup): refreshes started_at and returns resume=true — the
//     caller re-executes and then Finish.
//   - RecoverFail (restore / data.replace): marks the task failed and returns
//     resume=false — never auto re-run, manual handling only.
//
// This is the single place that encodes the 备份/还原/替换重投分型
// (domains/16-jobs.md §C, G07).
func (s *Service) ResumeAfterCrash(ctx context.Context, id uint64) (bool, Task, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return false, Task{}, err
	}
	if t.Status != StatusRunning {
		return false, t, ErrNotRunning
	}
	switch t.Recover {
	case RecoverRerun:
		if err := s.RestartAfterCrash(ctx, id); err != nil {
			return false, t, err
		}
		return true, t, nil
	default: // RecoverFail
		if err := s.Fail(ctx, id, "recover_failed",
			"上一次执行异常终止，禁止自动重跑，已置为失败待人工处理"); err != nil {
			return false, t, err
		}
		return false, t, nil
	}
}

// Finish marks a running task done with an optional JSON result (v11 markDone,
// condition update `WHERE status=running`).
func (s *Service) Finish(ctx context.Context, id uint64, result string) error {
	now := s.now()
	updates := map[string]any{
		"status":      StatusDone,
		"finished_at": now,
		"updated_at":  now,
	}
	if result != "" {
		updates["result"] = result
	}
	res := s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotRunning
	}
	return nil
}

// isUniqueViolation reports whether err is a unique-constraint violation on
// any supported dialect (SQLite / MySQL). It is a defensive helper for the
// Enqueue double-insert race; the unique index on Key is the last-resort guard.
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

// Fail marks a queued or running task failed, recording the error for
// visibility (失败终态留痕, v11 markFailed `WHERE status IN (queued,running)`).
func (s *Service) Fail(ctx context.Context, id uint64, errCode, errMsg string) error {
	now := s.now()
	res := s.db.WithContext(ctx).
		Model(&Task{}).
		Where("id = ? AND status IN ?", id, []Status{StatusQueued, StatusRunning}).
		Updates(map[string]any{
			"status":        StatusFailed,
			"error_code":    errCode,
			"error_message": errMsg,
			"finished_at":   now,
			"updated_at":    now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotRunning
	}
	return nil
}
