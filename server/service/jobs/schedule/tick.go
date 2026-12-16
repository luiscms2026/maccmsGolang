package schedule

import (
	"context"
	"fmt"
	"time"
)

// Runner executes one registry entry's command and returns its captured
// command output plus its status (nil error = exit 0 = success, mirroring v11
// RunJob's [$exitCode, $text]). The output is the command's stdout text, which
// the schedule.run worker records verbatim into schedule_run.output regardless
// of success (v11 RunJob writes mb_substr($text, 0, 20000) unconditionally);
// the tick runner discards it and only uses the error. The tick runner never
// lets one entry's failure abort the loop; it reports the failure and continues
// to the next due entry.
type Runner func(ctx context.Context, entry Entry) (string, error)

// ScheduleTickRunner is the single-process scheduler loop body (v11
// `php think schedule:tick`, called by the host every ~60s). It walks the
// explicit registry once per tick, selects the entries due at the current time
// (pure IsDue, no I/O), and runs each in order — printing nothing here but
// recording every outcome. A single entry's failure (or dirty frequency type)
// only marks the report and the overall non-zero exit code; it never stops the
// remaining entries.
type ScheduleTickRunner struct {
	registry *Registry
	store    Store
	runner   Runner
	now      func() time.Time
}

// NewTickRunner returns a ScheduleTickRunner over the given registry, store and
// command runner. now defaults to time.Now; tests in this package may override
// the unexported field.
func NewTickRunner(registry *Registry, store Store, runner Runner) *ScheduleTickRunner {
	return &ScheduleTickRunner{
		registry: registry,
		store:    store,
		runner:   runner,
		now:      time.Now,
	}
}

// TickFailure records one failed or dirty entry.
type TickFailure struct {
	Key string
	Err string
}

// TickReport summarizes one tick.
type TickReport struct {
	Due             []string      // keys selected this tick (including dirty ones)
	Executed        []string      // keys actually run to success, in order
	SkippedDisabled []string      // toggleable keys skipped because enabled=0
	Failures        []TickFailure // dirty-frequency keys and run failures
}

// Failed reports whether the tick ended with a non-zero overall exit code.
func (r TickReport) Failed() bool { return len(r.Failures) > 0 }

// Tick runs one scheduler pass and returns the report plus ErrTickFailed when
// any entry failed (v11: any failure sets the overall exit code non-zero). The
// disabled-key list is read once, and only when at least one due entry is
// toggleable; a read failure only skips toggleable entries (and is recorded as
// their failure) while non-toggleable core tasks still run.
func (t *ScheduleTickRunner) Tick(ctx context.Context) (TickReport, error) {
	now := t.now()
	entries := t.registry.All()

	// Pass 1: pure selection. IsDue is pure (no I/O), so an unknown frequency
	// type is recorded as a selection failure and the entry is still queued for
	// the failure report below — never silently dropped.
	report := TickReport{}
	type dueEntry struct {
		entry        Entry
		selectionErr error
	}
	due := make([]dueEntry, 0, len(entries))
	for _, e := range entries {
		ok, err := IsDue(e.Frequency, now)
		if err != nil {
			due = append(due, dueEntry{entry: e, selectionErr: err})
			report.Due = append(report.Due, e.Key)
			continue
		}
		if ok {
			due = append(due, dueEntry{entry: e})
			report.Due = append(report.Due, e.Key)
		}
	}

	// issue #395: read the disabled list once, only when at least one due entry
	// is toggleable. A read failure only affects toggleable entries.
	disabledSet := map[string]struct{}{}
	var disabledErr error
	for _, d := range due {
		if d.selectionErr == nil && d.entry.Toggleable {
			keys, err := t.store.DisabledKeys(ctx)
			if err != nil {
				disabledErr = err
			} else {
				disabledSet = toSet(keys)
			}
			break
		}
	}

	// Pass 2: execute each due entry in order, recording every outcome.
	for _, d := range due {
		key := d.entry.Key

		if d.selectionErr != nil {
			report.Failures = append(report.Failures, TickFailure{Key: key, Err: d.selectionErr.Error()})
			continue
		}

		if d.entry.Toggleable {
			if disabledErr != nil {
				report.Failures = append(report.Failures, TickFailure{Key: key, Err: "read enabled state failed: " + disabledErr.Error()})
				continue
			}
			if _, skipped := disabledSet[key]; skipped {
				report.SkippedDisabled = append(report.SkippedDisabled, key)
				continue
			}
		}

		if _, err := t.runner(ctx, d.entry); err != nil {
			report.Failures = append(report.Failures, TickFailure{Key: key, Err: err.Error()})
			continue
		}
		report.Executed = append(report.Executed, key)
	}

	if report.Failed() {
		return report, ErrTickFailed
	}
	return report, nil
}

// IsDue reports whether frequency is due at now. It is a pure function (no
// I/O). An unknown frequency type is an error, never a silent skip (v11
// ScheduleTick::isDue throws RuntimeException). now's location is authoritative
// for the HH:MM / minute comparisons.
func IsDue(f Frequency, now time.Time) (bool, error) {
	switch f.Type {
	case TypeEveryCycle:
		return true, nil
	case TypeDailyAt:
		return now.Format("15:04") == f.Time, nil
	case TypeHourlyAt:
		return now.Minute() == f.Minute, nil
	default:
		return false, fmt.Errorf("schedule: unknown frequency.type %q", f.Type)
	}
}
