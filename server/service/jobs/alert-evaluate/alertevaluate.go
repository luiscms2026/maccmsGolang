// Package alertevaluate implements the D15 `alert:evaluate` command body: the
// v11 `php think alert:evaluate` processor that evaluates every enabled
// `metric` alert rule each minute through the
// ops/alert.AlertEvaluateService state machine (pending → triggered → recovered).
// v11 references: app/common/command/AlertEvaluate.php (monitor switch + output)
// and app/common/service/alert/AlertEvaluateService.php (the state machine),
// tested by tests/Feature/Alert/AlertEvaluateCommandTest.php.
//
// Core facts reproduced from v11:
//
//   - The command evaluates the `metric` source only; the hourly `analytics`
//     detector is a separate command (`alert:evaluate-analytics`, v10
//     `anomaly` stage) and deliberately not this slice.
//   - `monitor.enabled` is the master switch (v11 MonitorSwitch, config
//     `monitor.enabled`, default true). When it is off the command prints
//     `monitor disabled` and evaluates nothing — no Valkey read, no rule
//     touched. The config-backed monitor switch is the integrator's wiring;
//     this package only consumes the `Monitor` seam.
//   - The exit code is always 0: a single rule that is skipped (insufficient
//     sample / Valkey unavailable) or errored only affects its own counters,
//     which stay visible in the summary — never a silent success, never a
//     non-zero exit (v11 AlertEvaluateService / AlertEvaluate.php).
//
// Fail-closed (不伪报成功):
//
//   - A missing monitor switch or a missing evaluate service is a wiring
//     defect, not a "no work to do": Run returns ErrNotConfigured (a non-nil
//     error → the schedule worker marks the run failed), never a fabricated
//     "evaluated=0" success line.
//   - A Valkey read failure surfaces as `skipped` in the summary (the
//     ops/alert evaluator already maps metrics.ErrMetricsUnavailable to
//     skipped, never to "read zero"), so the output honestly reports that this
//     round did not evaluate those rules.
//
// The package is self-contained: it wraps the already-built
// ops/alert.AlertEvaluateService (real Store + real MetricReader + Notifier
// seam) and only owns the monitor-switch gate and the v11 summary rendering.
// Tests run against an in-memory alert Store and a synthetic MetricReader; no
// database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// production monitor-switch implementation (reads config `monitor.enabled`,
// default true), the notification channel drivers (ops/alert's Notifier seam is
// currently the no-op default — notification dispatch is a separate slice), and
// the scheduler registration (`alert_evaluate` → `alert:evaluate` every cycle,
// every minute). The command dispatch lives in the 16 jobs domain
// (initialize/schedule_worker.go), not in this package.
package alertevaluate

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
)

// DisabledMessage is the v11 MonitorSwitch::DISABLED_MESSAGE: printed when
// monitor.enabled is off, and the command does not evaluate.
const DisabledMessage = "monitor disabled"

// ErrNotConfigured is returned by Run when a required dependency (the monitor
// switch or the evaluate service) is missing. The command layer maps a non-nil
// error to a non-zero exit code, so a mis-wired command is a visible failure
// rather than a fabricated success summary.
var ErrNotConfigured = errors.New("alert-evaluate: not configured (missing monitor switch or evaluate service)")

// Monitor is the monitor master-switch seam (v11 MonitorSwitch). Enabled reads
// config.monitor.enabled (default true when the config key is absent). The
// config-backed implementation is the integrator's wiring; tests and local
// development use a trivial double.
type Monitor interface {
	// Enabled reports whether monitoring (and thus alert evaluation) is on.
	Enabled() bool
}

// Command is the alert:evaluate command body. It owns the monitor-switch gate
// and the summary rendering; the actual evaluation is delegated to the real
// ops/alert.AlertEvaluateService built by the integrator (real GORM Store over
// `alert_rule`/`alert_event` + real metrics.MetricsService reader over the
// Valkey minute buckets + the Notifier seam).
type Command struct {
	monitor  Monitor
	evaluate *alert.AlertEvaluateService
}

// New returns an alert:evaluate Command. monitor and evaluate are both required:
// a nil monitor switch or a nil evaluate service makes Run fail closed
// (ErrNotConfigured) instead of reporting a false success.
func New(monitor Monitor, evaluate *alert.AlertEvaluateService) *Command {
	return &Command{monitor: monitor, evaluate: evaluate}
}

// Run executes one alert:evaluate pass and returns the command output (the v11
// summary line, or `monitor disabled`). It returns a non-nil error only when
// the command is not configured (nil monitor switch or nil evaluate service);
// a configured command always returns a nil error even when rules are skipped
// or errored, mirroring the v11 "exit code is always 0" contract — the
// skipped/errored counts stay visible in the output.
func (c *Command) Run(ctx context.Context) (string, error) {
	if c.monitor == nil || c.evaluate == nil {
		return "", ErrNotConfigured
	}
	if !c.monitor.Enabled() {
		return DisabledMessage, nil
	}
	return Summary(c.evaluate.EvaluateAll(ctx, alert.SourceMetric)), nil
}

// Summary renders one evaluation pass as the v11 command output:
//
//	告警评估完成：evaluated=%d skipped=%d errored=%d triggered=%d recovered=%d notified=%d suppressed=%d
//
// mirroring AlertEvaluate::summary() verbatim (the <info> style tags are
// dropped; the schedule worker stores the plain text into run.output). The
// skipped/errored counters are what keep the always-exit-0 command honest: a
// round that could not read metrics reports skipped, not a fabricated
// "evaluated".
func Summary(stat alert.Stat) string {
	return fmt.Sprintf(
		"告警评估完成：evaluated=%d skipped=%d errored=%d triggered=%d recovered=%d notified=%d suppressed=%d",
		stat.Evaluated,
		stat.Skipped,
		stat.Errored,
		stat.Triggered,
		stat.Recovered,
		stat.Notified,
		stat.Suppressed,
	)
}
