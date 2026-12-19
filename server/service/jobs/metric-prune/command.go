package metricprune

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// monitorDisabledMessage mirrors v11 MonitorSwitch::DISABLED_MESSAGE. The
// scheduler records this into run.output when monitor.enabled is off.
const monitorDisabledMessage = "monitor disabled"

// Config is the monitor-scope configuration the command reads (v11
// config('monitor')). Enabled is the monitor master switch; MetricRetainDays
// and RetainMinDays drive the hour and minute retention windows respectively.
type Config struct {
	// Enabled is monitor.enabled (v11 default true). When false the command
	// prints "monitor disabled" and exits 0 without reading or deleting any
	// metric row.
	Enabled bool
	// MetricRetainDays is monitor.metric_retain_days (v11 default 90).
	MetricRetainDays int
	// RetainMinDays is monitor.retain_min_days (v11 default 3, clamp 1..14).
	RetainMinDays int
}

// DefaultConfig returns the v11 factory defaults: enabled, 90 days for the hour
// table, 3 days for the minute table.
func DefaultConfig() Config {
	return Config{Enabled: true, MetricRetainDays: DefaultDays, RetainMinDays: DefaultMinuteDays}
}

// Processor is the real metric:prune command processor (v11 MetricPrune
// command body). Run returns the captured command output plus its status (nil
// error = exit 0 = success), so the 16-jobs schedule runner can record the
// output into schedule_run.output and map a non-nil error to a non-zero exit
// code (fail-closed — an invalid days or a persistence failure is a visible
// failure, never a silent success).
type Processor struct {
	pruner *Pruner
	config func() Config
}

// ProcessorOption configures a Processor.
type ProcessorOption func(*Processor)

// WithConfig overrides the monitor-scope config source. Defaults to
// DefaultConfig (enabled, 90/3). The integrator supplies a func that reads
// monitor.enabled / monitor.metric_retain_days / monitor.retain_min_days.
func WithConfig(fn func() Config) ProcessorOption {
	return func(p *Processor) { p.config = fn }
}

// WithClock overrides the time source (forwarded to the Pruner; tests use it
// to freeze the cutoff).
func WithClock(now func() time.Time) ProcessorOption {
	return func(p *Processor) { p.pruner.now = now }
}

// NewProcessor returns a Processor backed by store.
func NewProcessor(store Store, opts ...ProcessorOption) *Processor {
	p := &Processor{
		pruner: New(store),
		config: DefaultConfig,
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

// Run executes the metric:prune command once. daysFlag is the already-extracted
// `--days` option value; an empty string means the option was omitted (the
// scheduler always omits it, so the configured monitor.metric_retain_days
// applies). It returns the command output and a nil error on success.
//
// Semantics (v11 MetricPrune::execute):
//
//   - monitor disabled: return "monitor disabled", nil — no read, no delete.
//   - explicit --days: parsed strictly as an integer; a non-integer value is a
//     failure (never coerced to 0, which would clear almost the whole table).
//   - hour window: explicit --days > config; out of range [1, 3650] fails.
//   - minute window: always monitor.retain_min_days; out of range [1, 14]
//     fails.
//
// A failure in either pass is returned as a non-nil error (non-zero exit), even
// when the earlier pass already deleted rows — matching v11, where the minute
// prune runs after the hour prune and its failure still fails the command
// (fail-closed, never a false success).
func (p *Processor) Run(ctx context.Context, daysFlag string) (string, error) {
	cfg := p.config()

	if !cfg.Enabled {
		return monitorDisabledMessage, nil
	}

	days := cfg.MetricRetainDays
	if days < MinDays {
		// A not-wired/zero config value falls back to the v11 factory default.
		days = DefaultDays
	}
	if daysFlag != "" {
		n, err := strconv.Atoi(daysFlag)
		if err != nil {
			return "", fmt.Errorf("metricprune: --days 必须是整数: %q", daysFlag)
		}
		days = n
	}

	hourDeleted, err := p.pruner.PruneHour(ctx, days)
	if err != nil {
		return "", err
	}

	minuteDays := cfg.RetainMinDays
	if minuteDays < MinuteMinDays {
		minuteDays = DefaultMinuteDays
	}
	minuteDeleted, err := p.pruner.PruneMinutes(ctx, minuteDays)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(
		"已清理指标小时聚合（保留 %d 天）：metric_hour=%d\n已清理指标分钟粒度（保留 %d 天）：metric_minute=%d",
		days, hourDeleted, minuteDays, minuteDeleted,
	), nil
}
