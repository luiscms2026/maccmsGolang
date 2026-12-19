package securityprune

import (
	"context"
	"fmt"
)

// Command is the command-level entry for security:prune, mirroring v11
// SecurityPrune::execute: monitor-switch gating, the --days option default,
// the security.anomaly_retain_days fallback, output formatting and the exit
// status. It wraps Service (the real handler); the schedule registration and
// CLI option parsing (string → *int) live outside this package and are the
// integrator's serial-wiring concern.
//
// Fail-closed contract: any dependency read failure (monitor switch, config)
// and any prune failure is returned as an error (caller maps to exit 1); the
// command never fabricates a success output on error. The single legitimate
// non-pruning success is the monitor-disabled skip (v11 MonitorSwitch): it
// returns the explicit "monitor disabled" output with a nil error, which is a
// documented no-op, not a fake success.
type Command struct {
	svc               *Service
	monitorEnabled    func(ctx context.Context) (bool, error)
	anomalyRetainDays func(ctx context.Context) (int, error)
}

// CommandOption configures a Command.
type CommandOption func(*Command)

// WithMonitorEnabled injects the monitor master-switch read (v11
// MonitorSwitch::enabled, config monitor.enabled). The default is always
// enabled (v11 default true).
func WithMonitorEnabled(fn func(ctx context.Context) (bool, error)) CommandOption {
	return func(c *Command) { c.monitorEnabled = fn }
}

// WithAnomalyRetainDays injects the security.anomaly_retain_days config read.
// The default returns DefaultAnomalyRetainDays (30), mirroring v11
// `get('security')['anomaly_retain_days'] ?? 30`.
func WithAnomalyRetainDays(fn func(ctx context.Context) (int, error)) CommandOption {
	return func(c *Command) { c.anomalyRetainDays = fn }
}

// NewCommand returns a Command over svc with v11 defaults: monitor enabled,
// anomaly_retain_days = 30.
func NewCommand(svc *Service, opts ...CommandOption) *Command {
	c := &Command{
		svc:               svc,
		monitorEnabled:    func(context.Context) (bool, error) { return true, nil },
		anomalyRetainDays: func(context.Context) (int, error) { return DefaultAnomalyRetainDays, nil },
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Run executes security:prune. days==nil means the --days option was not passed
// (v11 default: ip_block uses DefaultDays=90; access_anomaly and
// monitor_abnormal_access use the configured anomaly_retain_days). A non-nil
// days outside [MinDays, MaxDays] returns ErrInvalidDays (exit 1) with no data
// touched. On success it returns the v11-formatted summary line and a nil error.
func (c *Command) Run(ctx context.Context, days *int) (string, error) {
	enabled, err := c.monitorEnabled(ctx)
	if err != nil {
		return "", fmt.Errorf("security:prune: read monitor switch: %w", err)
	}
	if !enabled {
		return MonitorDisabledMessage, nil
	}

	var (
		pruneDays   int
		anomalyDays *int
	)
	if days == nil {
		pruneDays = DefaultDays
		ad, err := c.anomalyRetainDays(ctx)
		if err != nil {
			return "", fmt.Errorf("security:prune: read security.anomaly_retain_days: %w", err)
		}
		anomalyDays = &ad
	} else {
		pruneDays = *days
		anomalyDays = nil
	}

	res, err := c.svc.Prune(ctx, pruneDays, anomalyDays)
	if err != nil {
		return "", err
	}

	// The anomaly window shown in the output is `days` when --days was passed,
	// otherwise the clamped anomaly_retain_days (v11 min(365, max(1, ...))).
	retain := pruneDays
	if anomalyDays != nil {
		retain = clampAnomalyDays(*anomalyDays)
	}

	return fmt.Sprintf(
		"已清理：access_anomaly=%d monitor_abnormal_access=%d（保留 %d 天）ip_block=%d（保留 %d 天）",
		res.AccessAnomaly, res.MonitorAbnormalAccess, retain, res.IPBlock, pruneDays,
	), nil
}
