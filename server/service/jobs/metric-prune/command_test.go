package metricprune

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func newTestProcessor(store *MemoryStore, cfg Config) *Processor {
	return NewProcessor(store,
		WithConfig(func() Config { return cfg }),
		WithClock(func() time.Time { return fixedNow }),
	)
}

// TestCommandMonitorDisabled pins the monitor master switch: when
// monitor.enabled is off the command returns "monitor disabled" with a nil
// error and touches no metric row.
func TestCommandMonitorDisabled(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-1000 * 24 * time.Hour))
	store.SeedMinute(fixedNow.Add(-1000 * 24 * time.Hour))

	out, err := newTestProcessor(store, Config{Enabled: false, MetricRetainDays: 1, RetainMinDays: 1}).Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run(disabled) err = %v, want nil", err)
	}
	if out != monitorDisabledMessage {
		t.Fatalf("Run(disabled) output = %q, want %q", out, monitorDisabledMessage)
	}
	if store.HourCount() != 1 || store.MinuteCount() != 1 {
		t.Fatalf("monitor disabled must not delete: hours=%d minutes=%d", store.HourCount(), store.MinuteCount())
	}
}

// TestCommandDefaultDays pins the no-argument invocation: with the default
// config the hour window is 90 days and the minute window is 3 days.
func TestCommandDefaultDays(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-100 * 24 * time.Hour)) // over 90 days → deleted
	store.SeedHour(fixedNow.Add(-10 * 24 * time.Hour))  // inside window → survives
	store.SeedMinute(fixedNow.Add(-10 * 24 * time.Hour))

	out, err := newTestProcessor(store, DefaultConfig()).Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run() err = %v, want nil", err)
	}
	if store.HourCount() != 1 {
		t.Fatalf("hour rows after default Run = %d, want 1", store.HourCount())
	}
	if store.MinuteCount() != 0 {
		t.Fatalf("minute rows after default Run = %d, want 0 (retain_min_days=3)", store.MinuteCount())
	}
	if !strings.Contains(out, "metric_hour=1") || !strings.Contains(out, "metric_minute=1") {
		t.Fatalf("output = %q, want metric_hour=1 and metric_minute=1", out)
	}
}

// TestCommandConfigOverride pins the config-read path: a configured
// metric_retain_days of 5 applies when --days is omitted (the 6-day-old row is
// deleted, the 4-day-old row survives).
func TestCommandConfigOverride(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-6 * 24 * time.Hour)) // over 5 days → deleted
	store.SeedHour(fixedNow.Add(-4 * 24 * time.Hour)) // inside window → survives

	cfg := DefaultConfig()
	cfg.MetricRetainDays = 5
	_, err := newTestProcessor(store, cfg).Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run() err = %v, want nil", err)
	}
	if store.HourCount() != 1 {
		t.Fatalf("hour rows after config override = %d, want 1", store.HourCount())
	}
	buckets := store.HourBuckets()
	if !buckets[0].Equal(fixedNow.Add(-4 * 24 * time.Hour)) {
		t.Fatalf("surviving bucket = %v, want the 4-day-old row", buckets[0])
	}
}

// TestCommandExplicitDaysPriority pins「显式参数优先于配置默认值」: an explicit
// --days=90 must win over a configured 5 (a 6-day-old row survives).
func TestCommandExplicitDaysPriority(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-6 * 24 * time.Hour)) // over config 5 but within 90 → survives

	cfg := DefaultConfig()
	cfg.MetricRetainDays = 5
	_, err := newTestProcessor(store, cfg).Run(context.Background(), "90")
	if err != nil {
		t.Fatalf("Run(--days=90) err = %v, want nil", err)
	}
	if store.HourCount() != 1 {
		t.Fatalf("hour rows after --days=90 = %d, want 1 (explicit wins over config 5)", store.HourCount())
	}
}

// TestCommandInvalidDaysFlag pins the defensive single line: a non-integer
// --days must fail (never coerce to 0 and clear almost the whole table) and
// must delete nothing.
func TestCommandInvalidDaysFlag(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-1000 * 24 * time.Hour))

	_, err := newTestProcessor(store, DefaultConfig()).Run(context.Background(), "abc")
	if err == nil {
		t.Fatal("Run(--days=abc) err = nil, want a non-nil error (→ non-zero exit)")
	}
	if store.HourCount() != 1 {
		t.Fatal("--days=abc must not delete any row")
	}
}

// TestCommandDaysOutOfRange pins that 0 / negative / over-max explicit --days
// fail closed and delete nothing (the v11 acceptance set).
func TestCommandDaysOutOfRange(t *testing.T) {
	for _, c := range []struct {
		name string
		flag string
	}{
		{"zero", "0"},
		{"negative", "-1"},
		{"over_max_3651", "3651"},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore()
			store.SeedHour(fixedNow.Add(-1000 * 24 * time.Hour))

			_, err := newTestProcessor(store, DefaultConfig()).Run(context.Background(), c.flag)
			if err == nil {
				t.Fatalf("Run(--days=%s) err = nil, want a non-nil error", c.flag)
			}
			if store.HourCount() != 1 {
				t.Fatalf("--days=%s must not delete any row", c.flag)
			}
		})
	}
}

// TestCommandMinuteDaysOutOfRangeFailsClosed pins that an out-of-range
// configured retain_min_days fails the whole command (the hour prune may have
// already run, but the command still reports failure — never a false success).
func TestCommandMinuteDaysOutOfRangeFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-100 * 24 * time.Hour))
	store.SeedMinute(fixedNow.Add(-100 * 24 * time.Hour))

	cfg := DefaultConfig()
	cfg.RetainMinDays = 99 // outside [1, 14]
	_, err := newTestProcessor(store, cfg).Run(context.Background(), "")
	if !errors.Is(err, ErrInvalidMinuteDays) {
		t.Fatalf("Run() err = %v, want ErrInvalidMinuteDays", err)
	}
}

// TestCommandMinuteDaysDefaultFallback pins that a zero/not-wired
// retain_min_days falls back to the factory default (3) rather than failing.
func TestCommandMinuteDaysDefaultFallback(t *testing.T) {
	store := NewMemoryStore()
	store.SeedMinute(fixedNow.Add(-10 * 24 * time.Hour)) // over 3 days → deleted

	cfg := Config{Enabled: true, MetricRetainDays: DefaultDays, RetainMinDays: 0}
	_, err := newTestProcessor(store, cfg).Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run() err = %v, want nil", err)
	}
	if store.MinuteCount() != 0 {
		t.Fatalf("minute rows after fallback Run = %d, want 0", store.MinuteCount())
	}
}

// TestCommandStoreErrorFailsClosed pins that a persistence failure surfaces as
// a non-nil error (non-zero exit), never a fake success.
func TestCommandStoreErrorFailsClosed(t *testing.T) {
	boom := errors.New("db down")
	_, err := NewProcessor(&errStore{err: boom}, WithConfig(DefaultConfig)).Run(context.Background(), "1")
	if !errors.Is(err, boom) {
		t.Fatalf("Run() err = %v, want the raw store error", err)
	}
}
