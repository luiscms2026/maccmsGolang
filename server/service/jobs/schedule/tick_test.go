package schedule

import (
	"context"
	"errors"
	"testing"
	"time"
)

func mustTime(s string) time.Time {
	t, err := time.ParseInLocation(timeLayout, s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func TestIsDueEveryCycle(t *testing.T) {
	f := Frequency{Type: TypeEveryCycle, IntervalSeconds: 60}
	for _, s := range []string{"2026-09-22 00:00:00", "2026-09-22 23:59:59"} {
		due, err := IsDue(f, mustTime(s))
		if err != nil || !due {
			t.Fatalf("IsDue(every_cycle, %s) = (%v, %v), want (true, nil)", s, due, err)
		}
	}
}

func TestIsDueDailyAt(t *testing.T) {
	f := Frequency{Type: TypeDailyAt, Time: "04:10"}
	cases := []struct {
		s    string
		want bool
	}{
		{"2026-09-22 04:10:00", true},
		{"2026-09-22 04:10:59", true},
		{"2026-09-22 04:11:00", false},
		{"2026-09-22 04:09:00", false},
		{"2026-09-23 04:10:00", true},
	}
	for _, c := range cases {
		due, err := IsDue(f, mustTime(c.s))
		if err != nil || due != c.want {
			t.Fatalf("IsDue(daily_at, %s) = (%v, %v), want %v", c.s, due, err, c.want)
		}
	}
}

func TestIsDueHourlyAt(t *testing.T) {
	f := Frequency{Type: TypeHourlyAt, Minute: 20}
	cases := []struct {
		s    string
		want bool
	}{
		{"2026-09-22 00:20:00", true},
		{"2026-09-22 13:20:30", true},
		{"2026-09-22 23:20:00", true},
		{"2026-09-22 00:21:00", false},
	}
	for _, c := range cases {
		due, err := IsDue(f, mustTime(c.s))
		if err != nil || due != c.want {
			t.Fatalf("IsDue(hourly_at, %s) = (%v, %v), want %v", c.s, due, err, c.want)
		}
	}
}

func TestIsDueUnknownType(t *testing.T) {
	_, err := IsDue(Frequency{Type: "weekly_at"}, mustTime("2026-09-22 00:00:00"))
	if err == nil {
		t.Fatal("IsDue(unknown type) error = nil, want error (no silent skip)")
	}
}

// recordingTickRunner returns a Runner that records each invoked key and fails
// any key in failKeys with a synthetic error.
func recordingTickRunner(invoked *[]string, failKeys map[string]bool) Runner {
	return func(_ context.Context, e Entry) (string, error) {
		*invoked = append(*invoked, e.Key)
		if failKeys[e.Key] {
			return "", errors.New("synthetic command failure")
		}
		return "", nil
	}
}

// TestTickUnknownTypeReportedAndOthersRun is the G02 acceptance: an entry with
// an unknown frequency.type must be reported as a failure (never silently
// skipped), the other due entries must still run, and the overall exit code
// must be non-zero.
func TestTickUnknownTypeReportedAndOthersRun(t *testing.T) {
	entries := []Entry{
		{Key: "ok_before", Command: "ok_before", Frequency: Frequency{Type: TypeEveryCycle}},
		{Key: "boom", Command: "boom", Frequency: Frequency{Type: "weekly_at"}},
		{Key: "ok_after", Command: "ok_after", Frequency: Frequency{Type: TypeEveryCycle}},
	}
	tick := NewTickRunner(NewRegistry(entries), NewMemoryStore(), nil)

	var invoked []string
	tick.runner = recordingTickRunner(&invoked, nil)

	report, err := tick.Tick(context.Background())
	if !errors.Is(err, ErrTickFailed) {
		t.Fatalf("Tick error = %v, want ErrTickFailed (overall exit non-zero)", err)
	}
	if !report.Failed() {
		t.Fatal("report.Failed() = false, want true")
	}

	// boom is recorded as a failure, never executed; the two clean entries run.
	if len(report.Failures) != 1 || report.Failures[0].Key != "boom" {
		t.Fatalf("failures = %+v, want exactly [boom]", report.Failures)
	}
	if len(invoked) != 2 || invoked[0] != "ok_before" || invoked[1] != "ok_after" {
		t.Fatalf("invoked = %v, want [ok_before ok_after]", invoked)
	}
	if len(report.Executed) != 2 || report.Executed[0] != "ok_before" || report.Executed[1] != "ok_after" {
		t.Fatalf("executed = %v, want [ok_before ok_after]", report.Executed)
	}
}

// TestTickSingleFailureDoesNotInterrupt covers the "single failure does not
// interrupt the loop" rule: a command error only marks its own entry; the
// remaining due entries still run and the exit code is non-zero.
func TestTickSingleFailureDoesNotInterrupt(t *testing.T) {
	entries := []Entry{
		{Key: "ok_before", Command: "ok_before", Frequency: Frequency{Type: TypeEveryCycle}},
		{Key: "boom", Command: "boom", Frequency: Frequency{Type: TypeEveryCycle}},
		{Key: "ok_after", Command: "ok_after", Frequency: Frequency{Type: TypeEveryCycle}},
	}
	tick := NewTickRunner(NewRegistry(entries), NewMemoryStore(), nil)

	var invoked []string
	tick.runner = recordingTickRunner(&invoked, map[string]bool{"boom": true})

	report, err := tick.Tick(context.Background())
	if !errors.Is(err, ErrTickFailed) {
		t.Fatalf("Tick error = %v, want ErrTickFailed", err)
	}
	if len(invoked) != 3 || invoked[0] != "ok_before" || invoked[1] != "boom" || invoked[2] != "ok_after" {
		t.Fatalf("invoked = %v, want [ok_before boom ok_after] (boom must not stop ok_after)", invoked)
	}
	if len(report.Failures) != 1 || report.Failures[0].Key != "boom" {
		t.Fatalf("failures = %+v, want exactly [boom]", report.Failures)
	}
}

// TestTickNoFailuresExitsZero verifies a clean round (including one with no due
// entries) reports no failures and nil error.
func TestTickNoFailuresExitsZero(t *testing.T) {
	entries := []Entry{
		{Key: "a", Command: "a", Frequency: Frequency{Type: TypeEveryCycle}},
		{Key: "b", Command: "b", Frequency: Frequency{Type: TypeEveryCycle}},
	}
	tick := NewTickRunner(NewRegistry(entries), NewMemoryStore(), nil)
	var invoked []string
	tick.runner = recordingTickRunner(&invoked, nil)

	report, err := tick.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if report.Failed() || len(report.Failures) != 0 {
		t.Fatalf("report has failures: %+v", report)
	}
	if len(invoked) != 2 {
		t.Fatalf("invoked = %v, want 2", invoked)
	}

	// Nothing due → still exit zero.
	none := []Entry{
		{Key: "only_daily", Command: "only_daily", Frequency: Frequency{Type: TypeDailyAt, Time: "05:00"}},
	}
	tick2 := NewTickRunner(NewRegistry(none), NewMemoryStore(), nil)
	tick2.now = func() time.Time { return mustTime("2026-09-22 00:00:00") }
	report2, err := tick2.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick(none due) error = %v, want nil", err)
	}
	if report2.Failed() || len(report2.Due) != 0 {
		t.Fatalf("none-due report = %+v, want empty", report2)
	}
}

// TestTickToggleableOnlyReadsDisabledList is the G03 acceptance: a
// non-toggleable core task (buffer_flush) with enabled=0 set directly in the
// lock table still runs, while the toggleable update_check with enabled=0 is
// skipped.
func TestTickToggleableOnlyReadsDisabledList(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	store.SeedLock("update_check", "idle", 0, true)
	// Simulate a direct DB flip to enabled=0 for both keys (bypassing the
	// service's toggleable guard).
	now := mustTime("2026-09-22 00:00:00")
	if err := store.SetEnabled(context.Background(), "buffer_flush", false, now); err != nil {
		t.Fatalf("set buffer_flush enabled=0: %v", err)
	}
	if err := store.SetEnabled(context.Background(), "update_check", false, now); err != nil {
		t.Fatalf("set update_check enabled=0: %v", err)
	}

	tick := NewTickRunner(DefaultRegistry(), store, nil)
	var invoked []string
	tick.runner = recordingTickRunner(&invoked, nil)

	report, err := tick.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick error = %v, want nil (skipping a disabled toggleable task is not a failure)", err)
	}

	// buffer_flush is non-toggleable → runs despite enabled=0.
	foundBuffer := false
	for _, k := range report.Executed {
		if k == "buffer_flush" {
			foundBuffer = true
		}
	}
	if !foundBuffer {
		t.Fatalf("buffer_flush not executed; executed = %v", report.Executed)
	}

	// update_check is toggleable → skipped.
	foundUpdate := false
	for _, k := range report.SkippedDisabled {
		if k == "update_check" {
			foundUpdate = true
		}
	}
	if !foundUpdate {
		t.Fatalf("update_check not skipped; skipped = %v", report.SkippedDisabled)
	}
	for _, k := range invoked {
		if k == "update_check" {
			t.Fatal("update_check was executed despite enabled=0")
		}
	}
}
