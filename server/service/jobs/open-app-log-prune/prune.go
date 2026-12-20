// Package openapplogprune implements the D17 `open-app-log:prune` command
// handler (v11 app/common/command/OpenAppLogPrune.php): the schedule/CLI
// command layer that resolves the `--days` option, executes the prune through
// the already-delivered D17 command body (service/openapp/logging.LogPruner),
// and renders the v11 output / exit-code contract.
//
// Core facts reproduced from v11:
//
//   - `--days` is optional. When omitted the command uses
//     `config.open_app.log_retain_days` (default 90; 0 = "do not prune"). This
//     package exposes ResolveDays for the omitted-option resolution and the
//     explicit-option validation; the integrator reads the actual config value
//     and passes it as `raw == ""` → 90 (or its configured default) the same
//     way v11 does in OpenAppLogPrune::execute.
//   - An explicit `--days` must be an integer in [0, 3650]; a non-integer, a
//     negative value or a value over 3650 is a visible failure (non-nil error
//     → exit code 1). A negative days would otherwise move the cutoff into the
//     future and DELETE the whole table, so it fails closed.
//   - `--days=0` prints "保留天数为 0，跳过清理" and exits 0 without deleting
//     anything (the "0 = 不清理" contract).
//   - Otherwise it deletes open_app_log rows whose created_at is older than
//     `now - days*86400s` (strictly less-than) and prints the deletion count.
//
// The actual DELETE is owned by service/openapp/logging.LogPruner (the D17
// command body, already delivered and independently reviewed under S21701);
// this package deliberately reuses it rather than duplicating the prune SQL, so
// there is a single source of truth for the cutoff comparison and the
// append-only open_app_log row shape. The only thing this command layer adds is
// option resolution and output rendering, which LogPruner explicitly left to
// the command layer.
//
// Out of scope for this slice (left to the integrator's serial wiring, shared
// files not writable by this task): the schedule command registration
// (the `open_app_log_prune` key → `open-app-log:prune` command entry in
// service/jobs/schedule/registry.go, daily at 05:00 per v11), and the
// scheduleCommandRunner dispatch case in initialize/schedule_worker.go that maps
// the key to this handler (resolving --days from config and mapping a non-nil
// Run error to exit code 1). Neither file is writable by this package's task.
package openapplogprune

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/logging"
	"gorm.io/gorm"
)

// Retain-day bounds and default, re-exported from the D17 command body so the
// command layer and its caller (the schedule dispatch) share one set of values.
const (
	// DefaultDays is the retain days used when --days is omitted (v11
	// config.open_app.log_retain_days default 90).
	DefaultDays = logging.LogRetainDaysDefault
	// MinDays is the inclusive lower bound for an explicit --days (0 = skip).
	MinDays = logging.LogRetainDaysMin
	// MaxDays is the inclusive upper bound for an explicit --days.
	MaxDays = logging.LogRetainDaysMax
)

// ErrInvalidDays is returned by ResolveDays when the --days option is not an
// integer in [0, 3650]. The caller maps a non-nil error to exit code 1 (v11
// prints "--days 必须是 0-3650 之间的整数" and returns 1).
var ErrInvalidDays = errors.New("open-app-log:prune: --days 必须是 0-3650 之间的整数")

// Handler is the open-app-log:prune command handler. It owns no SQL of its own:
// the DELETE runs inside service/openapp/logging.LogPruner; this layer resolves
// --days and renders the command output.
type Handler struct {
	pruner *logging.LogPruner
}

// NewHandler returns a Handler backed by db. A nil db is not rejected here —
// Run surfaces it as a visible failure (LogPruner fails closed on a nil db
// instead of panicking or fabricating success).
func NewHandler(db *gorm.DB) *Handler {
	return &Handler{pruner: logging.NewLogPruner(db)}
}

// ResolveDays resolves the effective retain days from the raw --days option
// value, mirroring v11 OpenAppLogPrune::execute:
//
//   - raw == "" (option omitted): DefaultDays (90). The integrator may instead
//     pass the configured open_app.log_retain_days here; this method only
//     implements the omitted-option default.
//   - otherwise: raw must parse as a base-10 integer in [MinDays, MaxDays];
//     a non-integer, negative or over-large value returns ErrInvalidDays (the
//     caller maps it to exit code 1).
//
// Whitespace around the value is tolerated (the CLI value is expected to be
// bare, but a stray space must not turn a valid value into a failure).
func ResolveDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultDays, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < MinDays || n > MaxDays {
		return 0, ErrInvalidDays
	}
	return n, nil
}

// Run executes the prune for the given days and returns the rendered command
// output (v11's <info> lines). A non-nil error is a visible failure the caller
// maps to exit code 1 — it never fabricates success.
//
//   - days == 0: renders "保留天数为 0，跳过清理" and returns nil error (exit 0),
//     deleting nothing.
//   - days in [1, MaxDays]: deletes open_app_log rows with
//     created_at < now - days*86400s and renders the deletion count.
//   - days out of range: LogPruner returns its ErrInvalidDays, propagated
//     verbatim.
//   - nil db / DB error: propagated verbatim (fail-closed), never rewritten
//     into a success or a zero result.
//
// Run is safe to call with a days value produced by ResolveDays; it re-validates
// the bounds through LogPruner so a directly-constructed out-of-range days also
// fails closed.
func (h *Handler) Run(ctx context.Context, days int) (string, error) {
	res, err := h.pruner.Prune(ctx, days)
	if err != nil {
		return "", err
	}
	if res.Skipped {
		return "保留天数为 0，跳过清理", nil
	}
	return fmt.Sprintf("已清理 %d 条超过 %d 天的应用调用流水", res.Deleted, days), nil
}
