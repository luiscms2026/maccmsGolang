// Package datareplaceprune implements the D16 `data-replace:prune` command body
// (v11 app/common/command/DataReplacePrune.php): physically removes finished
// (done/failed) batch-replace tasks whose created_at is older than a retention
// window, together with their per-row original-value snapshots, in one
// transaction (child rows first, then parent tasks). queued/running tasks are
// never touched — those records are still needed by the three-state claim()
// adjudication, and a retention period judged on created_at has no meaning for
// a task whose lifecycle has not ended.
//
// Core facts reproduced from v11:
//
//   - The default retention is 365 days (DEFAULT_DAYS), deliberately more
//     conservative than notify.retain_days (90) / chatroom.retain_days (30):
//     data_replace_task_row.old_value is the only manual-rollback trail (v11
//     取舍 5 does no automatic rollback), so it is kept longer on purpose. The
//     default is a hard-coded constant — v11 does NOT wire it into ConfigService
//     (no new站长-adjustable key).
//   - The retention cutoff is `now - days*86400s`, compared as
//     `created_at < threshold` (strictly less than). Rows at or inside the
//     window survive.
//   - `--days` must be an integer in [0, 3650]; 0 means "skip" (no delete,
//     exit success), matching v11 DataReplacePrune's 0-3650 validation (unlike
//     cj:history-prune, which has no 0=skip contract). Negative or over-large
//     `--days` is a visible failure — a negative value would move the cutoff
//     into the future and sweep the whole finished-task table, so it fails
//     closed.
//   - The two DELETEs run in one transaction (12E independent review round-2
//     P2): child snapshots first, then parent tasks, so an interruption can
//     only leave the transient "task row still present, snapshot already gone"
//     state (self-healing on the next scheduled pass) — never the permanent
//     "snapshot rows without a parent" orphan.
//
// Out of scope for this slice (left to the integrator's serial wiring): the
// schedule registration (key data_replace_prune → command data-replace:prune,
// daily_at 04:30, per v11 ScheduleRegistry), the CLI option parsing (--days=N)
// with the 365-day default when omitted, and the exit-code mapping (a non-nil
// Run error → non-zero exit). The command body here returns a non-nil error for
// every failure (invalid days, missing dependency, store error) so the command
// layer can map it to a visible failure — it never fabricates a success.
package datareplaceprune

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/datareplace"
	"gorm.io/gorm"
)

// Retain-day bounds and the hard-coded default (v11 DataReplacePrune
// DEFAULT_DAYS=365 and the 0-3650 validation range).
const (
	// RetainDaysDefault is the --days fallback when the command's option is
	// omitted (v11 DEFAULT_DAYS).
	RetainDaysDefault = 365
	// RetainDaysMin is the inclusive lower bound for an explicit --days
	// (0 = "skip", delete nothing).
	RetainDaysMin = 0
	// RetainDaysMax is the inclusive upper bound for an explicit --days.
	RetainDaysMax = 3650
)

// ErrInvalidDays is returned when --days is outside [0, 3650] (negative,
// over-large, or not an integer). The command layer maps a non-nil error to a
// non-zero exit code, so an out-of-range days is a visible failure rather than
// a silent no-op or a destructive full-table sweep.
var ErrInvalidDays = errors.New("data-replace-prune: invalid days")

// ErrMissingDependency marks a mis-wired command (nil db): it fails closed
// instead of panicking or fabricating success.
var ErrMissingDependency = errors.New("data-replace-prune: missing dependency (database)")

// Result summarizes one data-replace:prune run.
type Result struct {
	// Days is the effective retain window that was used (0 when skipped).
	Days int
	// Deleted is the number of finished task rows physically removed (their
	// snapshots were removed first in the same transaction).
	Deleted int64
	// Skipped is true when the effective days was 0: the pass did nothing.
	Skipped bool
}

// Output renders the result as the v11 DataReplacePrune command output (the
// <info> lines, without the Symfony console tags). The schedule.run worker
// records this text into run.output.
func (r Result) Output() string {
	if r.Skipped {
		return "保留天数为 0，跳过清理"
	}
	if r.Deleted == 0 {
		return "没有超过保留期的已完结任务"
	}
	return fmt.Sprintf("已清理 %d 条超过 %d 天的已完结批量替换任务（含原值快照）", r.Deleted, r.Days)
}

// Command is the data-replace:prune command handler (v11
// DataReplacePrune::execute). It owns the retention-window resolution and the
// two-table transactional prune, expressed over *gorm.DB so the integrator's
// schedule command runner can wire it directly (GORM is already a server
// dependency; no external service, network or real data is involved).
type Command struct {
	db  *gorm.DB
	now func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Command backed by db. now defaults to time.Now (server local,
// matching v11's naive date literal); tests may override the unexported field.
func New(db *gorm.DB) *Command {
	return &Command{db: db, now: time.Now}
}

// Run executes the command (v11 DataReplacePrune::execute).
//
// daysOpt is the raw --days option value; an empty string means "not provided"
// and resolves the window to RetainDaysDefault. A provided value must be an
// integer in [0, 3650] (v11 filter_var FILTER_VALIDATE_INT + bounds check);
// anything else returns ErrInvalidDays. A resolved or provided 0 skips without
// touching the database. A nil db fails closed with ErrMissingDependency. Any
// store error is returned verbatim — the command never fabricates a success and
// never prunes with a window it could not validate.
func (c *Command) Run(ctx context.Context, daysOpt string) (Result, error) {
	days, err := resolveDays(daysOpt)
	if err != nil {
		return Result{}, err
	}
	if days == 0 {
		return Result{Skipped: true}, nil
	}
	if c.db == nil {
		return Result{}, ErrMissingDependency
	}
	return c.prune(ctx, days)
}

// resolveDays maps the raw --days option (empty = omitted) to a validated
// retain window. A provided value is validated as a bare decimal integer (the
// v11 FILTER_VALIDATE_INT shape: no leading/trailing whitespace, no fraction,
// optional sign); an omitted value returns RetainDaysDefault.
func resolveDays(daysOpt string) (int, error) {
	if daysOpt == "" {
		return RetainDaysDefault, nil
	}
	d, err := strconv.Atoi(daysOpt)
	if err != nil || d < RetainDaysMin || d > RetainDaysMax {
		return 0, ErrInvalidDays
	}
	return d, nil
}

// prune deletes finished (done/failed) data_replace_task rows older than `days`
// days (by created_at), removing their data_replace_task_row snapshots first in
// the same transaction (v11: 子表后父表).
//
//   - The expired set is `status IN (done, failed) AND created_at < threshold`
//     (strictly less-than). queued/running tasks — even very old ones — are
//     never selected.
//   - When the set is empty the pass succeeds with Deleted=0 (v11's "没有超过
//     保留期的已完结任务" line) without opening a transaction.
//   - The two DELETEs are one transaction so a mid-way failure rolls both back,
//     never leaving snapshot rows without a parent task.
func (c *Command) prune(ctx context.Context, days int) (Result, error) {
	threshold := c.now().Add(-time.Duration(days) * 86400 * time.Second)

	var expired []uint64
	err := c.db.WithContext(ctx).
		Model(&datareplace.DataReplaceTask{}).
		Where("status IN ?", []datareplace.Status{datareplace.StatusDone, datareplace.StatusFailed}).
		Where("created_at < ?", threshold).
		Pluck("id", &expired).Error
	if err != nil {
		return Result{}, err
	}
	if len(expired) == 0 {
		return Result{Days: days}, nil
	}

	var deleted int64
	err = c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("task_id IN ?", expired).
			Delete(&datareplace.DataReplaceTaskRow{}).Error; err != nil {
			return err
		}
		res := tx.Where("id IN ?", expired).Delete(&datareplace.DataReplaceTask{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Days: days, Deleted: deleted}, nil
}
