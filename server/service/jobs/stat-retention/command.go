// Package statretention implements the D15 「留存计算」 command body: the
// stat:retention command (`php think stat:retention --days=N [--at=Y-m-d]`,
// v11 app/common/command/StatRetention.php). It owns only the command layer —
// argument parsing and validation (--days default 7 with strict integer
// parsing, --at default "yesterday"), the call into the already-delivered
// retention business logic, and output rendering.
//
// The business logic (visitor dedup by (ip_truncated, device_category), the
// DELETE+INSERT idempotent upsert, reference-day resolution, rate derivation)
// lives entirely in service/ops/retention (the Go counterpart of
// app/common/service/analytics/StatRetentionService.php). This package must not
// re-implement it — it only drives it and shapes the command output.
//
// Fail-closed: any invalid --days (non-integer or out of [1,365]), invalid
// --at, or store/service failure returns a non-nil error, which the caller maps
// to a non-zero exit code — the command never reports success when nothing was
// computed, and a nil compute dependency is an error, not a panic.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the CLI
// option parsing in the process entrypoint and the exit-code mapping, and the
// scheduler registration (a ScheduleRegistry entry keyed stat_retention with
// command "stat:retention", plus the command dispatch in the schedule.run
// worker). This package is the real handler those wires plug into.
package statretention

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/retention"
)

// DefaultDays is the interval-day count used when --days is absent, mirroring
// v11 StatRetention::execute (getOption('days') === null → 7).
const DefaultDays = 7

// Command-layer sentinel errors. They are returned directly (or wrapped) so
// callers can use errors.Is; the process entrypoint maps any non-nil Run error
// to a non-zero exit code.
var (
	// ErrInvalidDaysOption is returned when --days is not a base-10 integer.
	// v11 guards this with filter_var(...) === false, so "abc" (and anything
	// strconv.Atoi rejects) fails loudly instead of silently coercing to 0 —
	// a silent 0 would then be rejected by the service's range check, but the
	// explicit integer check is the second line of defence the v11 class
	// documents as required.
	ErrInvalidDaysOption = errors.New("stat:retention: --days 必须是整数")

	// ErrNotWired is returned when Run is called on a Command constructed with
	// a nil compute dependency — fail-closed, never a fake success.
	ErrNotWired = errors.New("stat:retention: compute dependency not wired")
)

// BatchComputer is the boundary to the retention business logic. It returns one
// cell per interval 1..days, each anchored so cohort_date + interval equals the
// reference day. *retention.Service satisfies it; tests inject a fake to pin
// argument passing and error propagation independently of the store.
type BatchComputer interface {
	ComputeBatch(ctx context.Context, days int, at string) ([]retention.Cell, error)
}

// Command implements the stat:retention command body.
type Command struct {
	compute BatchComputer
}

// New returns a Command backed by compute. A nil compute makes Run fail closed
// with ErrNotWired rather than panic (缺依赖绝不返回假成功).
func New(compute BatchComputer) *Command {
	return &Command{compute: compute}
}

// Run executes the command body.
//
//   - daysOption is the raw --days option value; "" means "absent" and selects
//     DefaultDays. Any other value must be a base-10 integer (strconv.Atoi),
//     mirroring v11's filter_var(...) === false strict check.
//   - atOption is the raw --at option value; "" means "absent" and the
//     retention service resolves the reference day to yesterday (v11 passes
//     null to computeBatch).
//
// It returns the rendered command output (a total line plus one
// "cohort_date=... interval_days=... cohort_size=... returned_count=..." line
// per cell) and a non-nil error for any invalid input or store/service
// failure. The caller maps a non-nil error to a non-zero exit code; this method
// never reports success without a successful ComputeBatch.
func (c *Command) Run(ctx context.Context, daysOption, atOption string) (string, error) {
	if c.compute == nil {
		return "", ErrNotWired
	}

	days := DefaultDays
	if daysOption != "" {
		n, err := strconv.Atoi(daysOption)
		if err != nil {
			return "", fmt.Errorf("%w: %q", ErrInvalidDaysOption, daysOption)
		}
		days = n
	}

	cells, err := c.compute.ComputeBatch(ctx, days, atOption)
	if err != nil {
		return "", err
	}

	return render(cells), nil
}

// render formats the v11 command output: a total line then one cell line per
// interval. retention_rate is deliberately not printed — v11 prints only the
// two counts and derives the rate at read time (AnalyticsQueryService::rate).
func render(cells []retention.Cell) string {
	var b strings.Builder
	fmt.Fprintf(&b, "已计算 %d 个留存格子\n", len(cells))
	for _, cell := range cells {
		fmt.Fprintf(&b, "  cohort_date=%s interval_days=%d cohort_size=%d returned_count=%d\n",
			cell.CohortDate, cell.IntervalDays, cell.CohortSize, cell.ReturnedCount)
	}
	return b.String()
}
