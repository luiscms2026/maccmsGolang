// Package annexprune implements the D16 `annex:prune` command handler
// (v11 app/common/command/AnnexPrune.php): resolve the retention window — an
// explicit --days option or the config.upload.retain_days default (30) — validate
// it, and delegate the physical orphan cleanup to the annex service's Prune
// (server/service/jobs/annex), which removes only unreferenced (mid==0) rows
// older than the window plus their objects and exempts the configured watermark.
//
// The command body is expressed as a pure, testable handler. The schedule
// registration (`annex_prune`, daily_at 04:40) and the CLI option parsing /
// exit-code mapping are the integrator's wiring — the handler returns a non-nil
// error for every failure (invalid days, config read failure, mis-wiring,
// prune failure) so the command layer can map it to a non-zero exit code. It
// never fabricates a success and never prunes with a window it could not
// validate (a negative days would otherwise move the cutoff into the future and
// sweep the whole unreferenced table).
package annexprune

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Retain-day bounds and the config default (v11 AnnexPrune 0-3650 validation
// and config.upload.retain_days default 30).
const (
	// RetainDaysDefault is the config.upload.retain_days fallback the wiring
	// layer applies when the config table has no explicit value (v11 default 30).
	RetainDaysDefault = 30
	// RetainDaysMin is the inclusive lower bound for an explicit --days
	// (0 = "do not prune", skip with no delete).
	RetainDaysMin = 0
	// RetainDaysMax is the inclusive upper bound for an explicit --days.
	RetainDaysMax = 3650
)

// ErrInvalidDays is returned when --days (or the config-derived retain window)
// is not a valid integer in [0, 3650]. The command layer maps a non-nil error
// to a non-zero exit code, so an out-of-range days is a visible failure rather
// than a silent no-op or a destructive full-table sweep.
var ErrInvalidDays = errors.New("annex-prune: invalid days")

// ErrMissingPruner marks a mis-wired command (nil pruner): it fails closed
// instead of panicking.
var ErrMissingPruner = errors.New("annex-prune: pruner not wired (missing dependency)")

// ErrMissingRetainDays marks a mis-wired command (nil retain-days resolver when
// --days is omitted): it fails closed instead of guessing a window.
var ErrMissingRetainDays = errors.New("annex-prune: retain_days resolver not wired (missing dependency)")

// Pruner is the annex orphan-cleanup boundary. *annex.Service satisfies it (its
// Prune removes only unreferenced mid==0 rows older than days, exempting the
// configured watermark, and keeps a row when its object delete fails).
type Pruner interface {
	Prune(ctx context.Context, days int) (int, error)
}

// RetainDays resolves the config.upload.retain_days value used when --days is
// omitted. It returns the effective retain window (the wiring applies
// RetainDaysDefault when the config table has no explicit value) and an error
// when the config cannot be read — the command then fails closed rather than
// pruning with a guessed window.
type RetainDays func() (int, error)

// Command is the annex:prune command handler (v11 AnnexPrune::execute).
type Command struct {
	pruner     Pruner
	retainDays RetainDays
}

// New returns a Command backed by pruner and retainDays. Both are required;
// a nil pruner or nil retainDays fails closed on the path that needs it.
func New(pruner Pruner, retainDays RetainDays) *Command {
	return &Command{pruner: pruner, retainDays: retainDays}
}

// Compile-time proof that the production annex service satisfies the prune
// boundary the command consumes, so the integrator's wiring cannot drift
// without a build failure.
var _ Pruner = (*annex.Service)(nil)

// Result summarizes one annex:prune run.
type Result struct {
	// Days is the effective retain window that was used (0 when skipped).
	Days int
	// Pruned is the number of unreferenced rows (and their objects) physically
	// removed by the annex service.
	Pruned int
	// Skipped is true when the effective days was 0: the pass did nothing.
	Skipped bool
}

// Output renders the result as the v11 AnnexPrune command output (the <info>
// lines, without the Symfony console tags). The schedule.run worker records
// this text into run.output.
func (r Result) Output() string {
	if r.Skipped {
		return "保留天数为 0，跳过清理"
	}
	return fmt.Sprintf("已清理 %d 个超过 %d 天未被引用的孤儿附件", r.Pruned, r.Days)
}

// Run executes the command (v11 AnnexPrune::execute).
//
// daysOpt is the raw --days option value; an empty string means "not provided"
// and resolves the window from retainDays(). A provided value must be an
// integer in [0, 3650] (v11 filter_var FILTER_VALIDATE_INT + bounds check);
// anything else returns ErrInvalidDays. A resolved or provided 0 skips without
// calling the pruner. Any store/config/prune failure is returned verbatim —
// the command never fabricates a success and never prunes with a window it
// could not validate.
func (c *Command) Run(ctx context.Context, daysOpt string) (Result, error) {
	days, err := c.resolveDays(daysOpt)
	if err != nil {
		return Result{}, err
	}
	if days == 0 {
		return Result{Skipped: true}, nil
	}
	if c.pruner == nil {
		return Result{}, ErrMissingPruner
	}
	n, err := c.pruner.Prune(ctx, days)
	if err != nil {
		return Result{}, err
	}
	return Result{Days: days, Pruned: n}, nil
}

// resolveDays maps the raw --days option (empty = omitted) to a validated
// retain window. A provided value is validated as a bare decimal integer (the
// v11 FILTER_VALIDATE_INT shape: no leading/trailing whitespace, no fraction,
// optional sign); an omitted value is read from the retain-days resolver and
// validated against the same bounds so a corrupt config value cannot drive a
// destructive sweep.
func (c *Command) resolveDays(daysOpt string) (int, error) {
	if daysOpt != "" {
		d, err := strconv.Atoi(daysOpt)
		if err != nil || d < RetainDaysMin || d > RetainDaysMax {
			return 0, ErrInvalidDays
		}
		return d, nil
	}
	if c.retainDays == nil {
		return 0, ErrMissingRetainDays
	}
	d, err := c.retainDays()
	if err != nil {
		return 0, err
	}
	if d < RetainDaysMin || d > RetainDaysMax {
		return 0, fmt.Errorf("annex-prune: config.upload.retain_days=%d outside [0,%d]: %w", d, RetainDaysMax, ErrInvalidDays)
	}
	return d, nil
}
