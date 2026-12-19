// Package notifyprune implements the D12 `notify:prune` command (v11
// app/common/command/NotifyPrune.php): the real command handler that resolves
// the effective retention window (--days option, or config.notify.retain_days
// default 90 when the option is omitted), runs the prune body, and renders the
// command output. It is fail-closed: a non-nil error maps to a non-zero exit
// code (a visible failure recorded in schedule_run.output), never a silent
// no-op and never a fake success.
//
// The pure prune body lives in server/service/notify/prune (the Pruner over a
// narrow Store interface, mirroring v11 NotifyPrune's SELECT-expired-broadcast
// -ids → delete notify_read → delete notify ordering). This package supplies
// the two missing halves the prune slice deliberately left out:
//
//  1. the GORM store adapter (gorm_store.go) that maps prune.Store onto the
//     real `notify` / `notify_read` tables — the "real handler" persistence;
//  2. the command handler (this file) that resolves days from config when
//     --days is omitted, parses the --days=N option, and maps a Prune error to
//     a non-zero exit code (fail-closed), exactly the responsibilities the
//     prune package's "Out of scope" note hands to the 16-jobs command layer.
//
// Scheduler registration is the integrator's serial wiring: `notify:prune` is
// already a ScheduleRegistry entry (key `notify_prune`, daily 04:20); this
// package only exposes the handler the schedule command runner dispatches to.
// The `notify` / `notify_read` table DDL is owned by the D12 notify migration
// (database/migrations/20260910000010_create_notify_tables.php), not here — the
// GormStore never AutoMigrates, mirroring server/service/notify/notifystore.
package notifyprune

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/prune"
)

// DefaultRetainDays is the v11 config.notify.retain_days fallback when the
// command's --days option is omitted (ConfigService.php `notify.retain_days`
// default 90). The production config adapter returns this value when the scope
// key is absent; the handler itself never fabricates it behind the adapter's
// back.
const DefaultRetainDays = 90

// Config resolves the effective retention window when --days is omitted. The
// production adapter reads config.notify.retain_days (default 90, bounds
// 0-3650, see v11 ConfigService.php); tests inject a fixed value.
type Config interface {
	// RetainDays returns config.notify.retain_days. A returned value outside
	// [0, prune.RetainDaysMax] is rejected by the prune body (ErrInvalidDays →
	// non-zero exit), never silently swept.
	RetainDays(ctx context.Context) (int, error)
}

// ErrStoreNotWired is returned when the command runs with a nil store: the
// real handler must never execute (or panic) against an absent persistence
// boundary, and must never report success.
var ErrStoreNotWired = errors.New("notify:prune: store not wired (missing dependency)")

// ErrConfigNotWired is returned when --days is omitted and no config adapter is
// wired. A nil config is a wiring bug, not a reason to silently assume 90 days.
var ErrConfigNotWired = errors.New("notify:prune: config not wired (missing dependency)")

// Handler implements the notify:prune command body.
type Handler struct {
	store  prune.Store
	pruner *prune.Pruner
	config Config
}

// New returns a Handler: the prune body over store, config for the default
// retention days. store must be non-nil (a real GormStore in production);
// config must be non-nil for the config-driven path (Run with days == nil).
func New(store prune.Store, config Config) *Handler {
	return &Handler{store: store, pruner: prune.New(store), config: config}
}

// Run executes notify:prune and returns its command output. days is the parsed
// --days value: nil resolves config.notify.retain_days (via the wired Config),
// a non-nil pointer uses the explicit value (validated by the prune body).
// A non-nil error means the command failed and the caller must surface a
// non-zero exit code — never treat it as a silent skip.
func (h *Handler) Run(ctx context.Context, days *int) (string, error) {
	effective, err := h.resolveDays(ctx, days)
	if err != nil {
		return "", err
	}
	res, err := h.pruner.Prune(ctx, effective)
	if err != nil {
		return "", err
	}
	return renderOutput(res, effective), nil
}

// resolveDays applies v11 NotifyPrune::execute's day selection: an explicit
// --days wins; otherwise config.notify.retain_days (default 90). A nil store or
// a nil config is a fail-closed error before any store access.
func (h *Handler) resolveDays(ctx context.Context, days *int) (int, error) {
	if h == nil || h.store == nil {
		return 0, ErrStoreNotWired
	}
	if days != nil {
		// The prune body validates the [0, RetainDaysMax] range (ErrInvalidDays
		// → non-zero exit); a negative days would otherwise move the cutoff into
		// the future and sweep the whole table.
		return *days, nil
	}
	if h.config == nil {
		return 0, ErrConfigNotWired
	}
	d, err := h.config.RetainDays(ctx)
	if err != nil {
		return 0, fmt.Errorf("notify:prune: resolve retain_days: %w", err)
	}
	return d, nil
}

// renderOutput renders the v11 command output (NotifyPrune::execute's <info>
// lines, without the ThinkPHP console tags — schedule_run.output is plain
// text). days == 0 reports the skip; otherwise the deleted notify count.
func renderOutput(res prune.Result, days int) string {
	if res.Skipped {
		return "保留天数为 0，跳过清理"
	}
	return fmt.Sprintf("已清理 %d 条超过 %d 天的通知", res.Deleted, days)
}

// ParseDays parses the optional --days=N option from a command argument list
// (the v11 CLI form `notify:prune --days=N`). It returns:
//
//   - (nil, nil) when no --days option is present (use config);
//   - (&n, nil) when --days=N is present and N is a valid integer (the prune
//     body then validates the [0, RetainDaysMax] range);
//   - (nil, error) when --days is malformed (not `--days=N`) or N is not an
//     integer — a fail-closed parse error, never a silent fallback to config.
//
// The Go schedule runner dispatches by registry key with no CLI arguments, so
// the production path calls Run(ctx, nil) (config-driven); ParseDays exists for
// the command-line/manual form and for the G08 acceptance (`--days=1/0/99999`).
func ParseDays(args []string) (*int, error) {
	var days *int
	for _, arg := range args {
		const opt = "--days="
		switch {
		case arg == "--days":
			return nil, errors.New("notify:prune: --days requires a value (--days=N)")
		case strings.HasPrefix(arg, opt):
			v := strings.TrimPrefix(arg, opt)
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, fmt.Errorf("notify:prune: invalid --days %q: must be an integer", v)
			}
			days = &n
		default:
			return nil, fmt.Errorf("notify:prune: unknown argument %q", arg)
		}
	}
	return days, nil
}
