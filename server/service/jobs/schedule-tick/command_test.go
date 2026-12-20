package scheduletick

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
)

// recordingRunner returns a schedule.Runner that records each invoked key and
// fails any key in failKeys with a synthetic error.
func recordingRunner(invoked *[]string, failKeys map[string]bool) schedule.Runner {
	return func(_ context.Context, e schedule.Entry) (string, error) {
		*invoked = append(*invoked, e.Key)
		if failKeys[e.Key] {
			return "", errors.New("synthetic command failure")
		}
		return "", nil
	}
}

// TestExecuteDelegatesToTickRunner verifies the handler runs the real tick loop
// through schedule.NewTickRunner and returns the report with a nil error on a
// clean round. It proves the handler does not re-implement the loop: the
// invocation order, due set and executed set come straight from the schedule
// package's runner.
func TestExecuteDelegatesToTickRunner(t *testing.T) {
	entries := []schedule.Entry{
		{Key: "a", Command: "a", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}},
		{Key: "b", Command: "b", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}},
	}
	var invoked []string
	h := New(schedule.NewRegistry(entries), schedule.NewMemoryStore(), recordingRunner(&invoked, nil))

	report, err := h.Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute error = %v, want nil", err)
	}
	if report.Failed() {
		t.Fatalf("report has failures: %+v", report)
	}
	if len(invoked) != 2 || invoked[0] != "a" || invoked[1] != "b" {
		t.Fatalf("invoked = %v, want [a b]", invoked)
	}
	if len(report.Due) != 2 || len(report.Executed) != 2 || len(report.Failures) != 0 {
		t.Fatalf("report = %+v, want 2 due / 2 executed / 0 failures", report)
	}
}

// TestExecutePropagatesTickFailure verifies a failing entry is delegated
// correctly: the report carries the failure and Execute returns
// schedule.ErrTickFailed (non-zero exit), while the remaining entries still
// run — the single-failure-does-not-interrupt rule lives in schedule.Tick and
// is proven to flow through this handler.
func TestExecutePropagatesTickFailure(t *testing.T) {
	entries := []schedule.Entry{
		{Key: "ok", Command: "ok", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}},
		{Key: "boom", Command: "boom", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}},
		{Key: "ok2", Command: "ok2", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}},
	}
	var invoked []string
	h := New(schedule.NewRegistry(entries), schedule.NewMemoryStore(),
		recordingRunner(&invoked, map[string]bool{"boom": true}))

	report, err := h.Execute(context.Background())
	if !errors.Is(err, schedule.ErrTickFailed) {
		t.Fatalf("Execute error = %v, want schedule.ErrTickFailed", err)
	}
	if len(invoked) != 3 || invoked[0] != "ok" || invoked[1] != "boom" || invoked[2] != "ok2" {
		t.Fatalf("invoked = %v, want [ok boom ok2] (boom must not stop ok2)", invoked)
	}
	if len(report.Failures) != 1 || report.Failures[0].Key != "boom" {
		t.Fatalf("failures = %+v, want exactly [boom]", report.Failures)
	}
}

// TestExecuteFailClosed covers the fail-closed contract: each missing
// dependency returns its sentinel error before any work, never a panic and
// never a fake success. A nil handler receiver is the degenerate registry case.
func TestExecuteFailClosed(t *testing.T) {
	entries := []schedule.Entry{{Key: "a", Command: "a", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}}}
	store := schedule.NewMemoryStore()
	var invoked []string
	runner := recordingRunner(&invoked, nil)

	cases := []struct {
		name string
		h    *Handler
		want error
	}{
		{"nil_handler", nil, ErrRegistryNotWired},
		{"nil_registry", New(nil, store, runner), ErrRegistryNotWired},
		{"nil_store", New(schedule.NewRegistry(entries), nil, runner), ErrStoreNotWired},
		{"nil_runner", New(schedule.NewRegistry(entries), store, nil), ErrRunnerNotWired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			report, err := c.h.Execute(context.Background())
			if !errors.Is(err, c.want) {
				t.Fatalf("Execute error = %v, want %v", err, c.want)
			}
			if report.Due != nil || report.Executed != nil || report.SkippedDisabled != nil || report.Failures != nil {
				t.Fatalf("report = %+v, want zero report (no work performed)", report)
			}
		})
	}
	if len(invoked) != 0 {
		t.Fatalf("invoked = %v, want no command run on any missing-dependency path", invoked)
	}
}

// TestExecuteHeartbeat verifies the optional monitor heartbeat is recorded once
// per tick, before delegation, and that a nil heartbeat (the default) disables
// it without panicking.
func TestExecuteHeartbeat(t *testing.T) {
	entries := []schedule.Entry{{Key: "a", Command: "a", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}}}
	var invoked []string
	runner := recordingRunner(&invoked, nil)

	var beats []time.Time
	h := New(schedule.NewRegistry(entries), schedule.NewMemoryStore(), runner).SetHeartbeat(func(now time.Time) {
		beats = append(beats, now)
	})

	if _, err := h.Execute(context.Background()); err != nil {
		t.Fatalf("Execute error = %v, want nil", err)
	}
	if len(beats) != 1 {
		t.Fatalf("heartbeat calls = %d, want 1", len(beats))
	}
	if beats[0].IsZero() {
		t.Fatal("heartbeat timestamp is zero, want a real clock value")
	}

	// nil heartbeat (default) must not panic and must not change the outcome.
	h2 := New(schedule.NewRegistry(entries), schedule.NewMemoryStore(), runner)
	if _, err := h2.Execute(context.Background()); err != nil {
		t.Fatalf("Execute (no heartbeat) error = %v, want nil", err)
	}
}

// TestExecuteDelegatesDisabledSkip is a wiring check, not a re-test of the
// issue-#395 rules (those are the schedule package's TestD16/G03). It proves
// the handler wires the store through to the tick runner: a toggleable entry
// with schedule_lock.enabled=0 is skipped, not executed.
func TestExecuteDelegatesDisabledSkip(t *testing.T) {
	store := schedule.NewMemoryStore()
	store.SeedLock("toggle", "idle", 0, false) // enabled=0
	entries := []schedule.Entry{
		{Key: "toggle", Command: "toggle", Frequency: schedule.Frequency{Type: schedule.TypeEveryCycle}, Toggleable: true},
	}
	var invoked []string
	h := New(schedule.NewRegistry(entries), store, recordingRunner(&invoked, nil))

	report, err := h.Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute error = %v, want nil (skipping a disabled toggleable task is not a failure)", err)
	}
	if len(invoked) != 0 {
		t.Fatalf("invoked = %v, want [] (disabled toggleable task must not run)", invoked)
	}
	if len(report.SkippedDisabled) != 1 || report.SkippedDisabled[0] != "toggle" {
		t.Fatalf("skipped = %v, want [toggle]", report.SkippedDisabled)
	}
}
