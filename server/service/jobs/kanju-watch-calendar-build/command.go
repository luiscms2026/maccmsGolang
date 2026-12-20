// Package kanjuwatchcalendarbuild implements the D07 `kanju:watch-calendar-build`
// command body (v11 app/common/command/KanjuWatchCalendarBuild.php → the
// kanjutheme WatchCalendarService::buildWeek). The scheduled run materializes
// the kanju 追剧日历 weekly snapshots; a manual `--week` run materializes a
// single Monday's week.
//
// v11 references:
//   - app/common/command/KanjuWatchCalendarBuild.php:18 (configure + execute)
//   - app/common/service/plugin/kanjutheme/WatchCalendarService.php buildWeek()
//   - app/common/service/schedule/ScheduleRegistry.php kanju_watch_calendar_build
//     (daily_at 03:40, toggleable)
//
// The command body reproduces the v11 execute() contract exactly:
//
//   - skipped (kanjutheme 插件未启用): prints a comment line and exits 0 —
//     every site the scheduler runs on must end normally even without the
//     plugin (#1486), without touching any table.
//   - contended build lock: prints a comment line and exits 0 — the losing
//     invocation is not a failure.
//   - success: prints `追剧日历：N 批次，M 条` and exits 0.
//   - a real build error (invalid week, store failure, lock failure): returns a
//     non-nil error so the caller (schedule.run worker / CLI) marks the run
//     failed — fail-closed, never a fabricated success line.
//
// The materialization itself (frozen-day retention, UK week_start_date
// rebuild-in-place, MIN_GAP_DAYS / COL_MIN scheduling, Valkey build lock,
// auto ∪ pin − exclude) is owned by the kanjutheme slice
// (service/cmsplugin/kanjutheme WatchCalendarService.BuildWeek); this package
// only owns the v11 option handling and the output rendering. Registering
// `kanju_watch_calendar_build` in the shared ScheduleRegistry and wiring the
// dispatch switch are the integrator's serial concern (shared registry, out of
// this slice's write scope).
package kanjuwatchcalendarbuild

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/kanjutheme"
)

// CommandName is the v11 schedule command name.
const CommandName = "kanju:watch-calendar-build"

// v11 output lines (the Console <comment>/<info> style tags are dropped; the
// schedule.run worker stores the plain text into run.output).
const (
	msgPluginDisabled = "kanjutheme 插件未启用，跳过"
	msgLockContended  = "已有构建任务在跑，本次跳过"
)

// ErrNotConfigured is returned by Run when the builder is missing — a wiring
// defect, not "no work to do". A non-nil error makes the caller mark the run
// failed rather than record a fabricated success line.
var ErrNotConfigured = errors.New("kanju-watch-calendar-build: not configured (missing builder)")

// Builder is the watch-calendar build seam. *kanjutheme.WatchCalendarService
// satisfies it (BuildWeek); the command body owns only the v11 option handling
// and output rendering. Tests may substitute a synthetic builder to exercise
// the output/exit mapping without a database.
type Builder interface {
	BuildWeek(ctx context.Context, weekStart string) (kanjutheme.BuildResult, error)
}

// Compile-time guarantee that the real service satisfies the command seam.
var _ Builder = (*kanjutheme.WatchCalendarService)(nil)

// Command is the kanju:watch-calendar-build command body.
type Command struct {
	builder Builder
}

// New returns a Command over builder. builder is required: a nil builder makes
// Run fail closed (ErrNotConfigured) instead of reporting a false success.
func New(builder Builder) *Command {
	return &Command{builder: builder}
}

// Run executes the command body and returns the captured output plus its status
// (nil error = exit 0). week is the optional --week option (a Y-m-d date; the
// service resolves it to that week's Monday). An empty week matches the
// scheduled run: materialize every natural week covered by today..today+13.
// skipped (plugin disabled) and contended-lock runs exit 0 with a message; only
// a real build error (or a missing builder) is non-nil.
func (c *Command) Run(ctx context.Context, week string) (string, error) {
	if c.builder == nil {
		return "", ErrNotConfigured
	}
	res, err := c.builder.BuildWeek(ctx, strings.TrimSpace(week))
	if err != nil {
		return "", fmt.Errorf("%s: %w", CommandName, err)
	}
	return Summary(res), nil
}

// Summary renders a BuildWeek result as the v11 command output. It is the exact
// Go equivalent of KanjuWatchCalendarBuild::execute's three output branches.
func Summary(res kanjutheme.BuildResult) string {
	switch {
	case res.Skipped:
		return msgPluginDisabled
	case !res.Locked:
		return msgLockContended
	default:
		return fmt.Sprintf("追剧日历：%d 批次，%d 条", res.Batches, res.Rows)
	}
}
