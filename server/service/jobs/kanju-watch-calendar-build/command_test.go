package kanjuwatchcalendarbuild

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/kanjutheme"
)

// stubBuilder is a Builder double that returns a fixed result/error and records
// the week it was handed, so the command body's option handling and output
// mapping can be exercised without a store.
type stubBuilder struct {
	res   kanjutheme.BuildResult
	err   error
	weeks []string
}

func (s *stubBuilder) BuildWeek(_ context.Context, week string) (kanjutheme.BuildResult, error) {
	s.weeks = append(s.weeks, week)
	return s.res, s.err
}

// fixedClock returns a fixed "today" for deterministic scheduling.
func fixedClock(y, m, d int) func() time.Time {
	t := time.Date(y, time.Month(m), d, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return t }
}

// seedPool seeds a MemoryStore with the root kind map and a pool of visible
// vods across the three kind columns so a real build materializes rows.
func seedPool(st *kanjutheme.MemoryStore) {
	st.SetKindMap(kanjutheme.KindMap{Series: 1, Anime: 2, Movie: 3, Variety: 4})
	st.SetTypePID(1, 0)
	st.SetTypePID(2, 0)
	st.SetTypePID(3, 0)
	st.SetTypePID(4, 0)
	id := int64(1)
	for i := 0; i < 20; i++ {
		st.AddVod(kanjutheme.Vod{ID: id, TypeID: 1, Name: "剧", Pic: "p", Year: 2026, Hits: 1000 - id, Status: 1})
		id++
	}
	for i := 0; i < 20; i++ {
		st.AddVod(kanjutheme.Vod{ID: id, TypeID: 3, Name: "影", Pic: "p", Year: 2026, Hits: 900 - id, Status: 1})
		id++
	}
	for i := 0; i < 20; i++ {
		st.AddVod(kanjutheme.Vod{ID: id, TypeID: 4, Name: "综", Pic: "p", Year: 2026, Hits: 800 - id, Status: 1})
		id++
	}
}

// newRealService builds the real WatchCalendarService over a MemoryStore with a
// fixed clock, so the command is exercised end-to-end (not a stub).
func newRealService(st *kanjutheme.MemoryStore) *kanjutheme.WatchCalendarService {
	svc := kanjutheme.NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16)) // Wednesday
	return svc.WithRules(func() kanjutheme.CalendarRules {
		return kanjutheme.CalendarRules{AutoEnabled: true, DailyTarget: 12}
	})
}

// TestSummaryMapsResultBranches locks the three v11 output branches verbatim.
func TestSummaryMapsResultBranches(t *testing.T) {
	if got := Summary(kanjutheme.BuildResult{Skipped: true}); got != msgPluginDisabled {
		t.Fatalf("skipped output = %q, want %q", got, msgPluginDisabled)
	}
	if got := Summary(kanjutheme.BuildResult{Locked: false}); got != msgLockContended {
		t.Fatalf("contended output = %q, want %q", got, msgLockContended)
	}
	if got := Summary(kanjutheme.BuildResult{Locked: true, Batches: 3, Rows: 41}); got != "追剧日历：3 批次，41 条" {
		t.Fatalf("success output = %q, want %q", got, "追剧日历：3 批次，41 条")
	}
}

// TestRunTrimsWeekOption locks the v11 option handling: a padded --week is
// trimmed to the bare date before it reaches the builder.
func TestRunTrimsWeekOption(t *testing.T) {
	ctx := context.Background()
	stub := &stubBuilder{res: kanjutheme.BuildResult{Locked: true, Batches: 1, Rows: 5}}
	cmd := New(stub)
	if _, err := cmd.Run(ctx, "  2026-12-14  "); err != nil {
		t.Fatalf("Run err = %v", err)
	}
	if len(stub.weeks) != 1 || stub.weeks[0] != "2026-12-14" {
		t.Fatalf("builder weeks = %v, want [2026-12-14]", stub.weeks)
	}
}

// TestRunBuildErrorPropagates locks the fail-closed contract: a real build
// error is surfaced as a non-nil error (the caller marks the run failed),
// never swallowed into a fabricated success line.
func TestRunBuildErrorPropagates(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom: insert item failed")
	cmd := New(&stubBuilder{err: boom})
	if _, err := cmd.Run(ctx, ""); !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want %v", err, boom)
	}
}

// TestRunNilBuilderFailClosed locks the wiring contract: a missing builder is a
// non-nil error, never a fabricated success summary.
func TestRunNilBuilderFailClosed(t *testing.T) {
	ctx := context.Background()
	cmd := New(nil)
	if _, err := cmd.Run(ctx, ""); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Run err = %v, want ErrNotConfigured", err)
	}
}

// TestRunSkipsWhenPluginDisabled locks the v11 #1486 contract end-to-end: the
// kanjutheme plugin is not enabled, so the command prints the skip line, exits
// 0, and writes no snapshot.
func TestRunSkipsWhenPluginDisabled(t *testing.T) {
	ctx := context.Background()
	st := kanjutheme.NewMemoryStore() // plugin disabled by default
	cmd := New(newRealService(st))

	out, err := cmd.Run(ctx, "")
	if err != nil {
		t.Fatalf("Run err = %v, want nil (disabled still exits 0)", err)
	}
	if out != msgPluginDisabled {
		t.Fatalf("Run output = %q, want %q", out, msgPluginDisabled)
	}
	if got := st.SnapshotCount(); got != 0 {
		t.Fatalf("snapshot count = %d, want 0 (disabled must not materialize)", got)
	}
}

// TestRunSkipsWhenLockContended locks the lock-contention branch: another
// builder holds the build lock, so the command prints the skip line, exits 0,
// and writes nothing.
func TestRunSkipsWhenLockContended(t *testing.T) {
	ctx := context.Background()
	st := kanjutheme.NewMemoryStore()
	st.SetEnabled(true)
	seedPool(st)
	if ok, err := st.ClaimBuildLock(ctx); err != nil || !ok {
		t.Fatalf("ClaimBuildLock = %v, %v; want true, nil", ok, err)
	}
	cmd := New(newRealService(st))

	out, err := cmd.Run(ctx, "2026-12-14")
	if err != nil {
		t.Fatalf("Run err = %v, want nil (contended lock still exits 0)", err)
	}
	if out != msgLockContended {
		t.Fatalf("Run output = %q, want %q", out, msgLockContended)
	}
	if got := st.SnapshotCount(); got != 0 {
		t.Fatalf("snapshot count = %d, want 0 (contended lock must not materialize)", got)
	}
}

// TestRunBuildsWeekSuccessfully locks the success path end-to-end against the
// real service: a specific Monday's week is materialized and the summary line
// carries a positive row count.
func TestRunBuildsWeekSuccessfully(t *testing.T) {
	ctx := context.Background()
	st := kanjutheme.NewMemoryStore()
	st.SetEnabled(true)
	seedPool(st)
	cmd := New(newRealService(st))

	out, err := cmd.Run(ctx, "2026-12-14") // Monday
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if !strings.HasPrefix(out, "追剧日历：") || !strings.Contains(out, "1 批次") {
		t.Fatalf("Run output = %q, want %q", out, "追剧日历：1 批次，… 条")
	}
	if got := st.SnapshotCount(); got != 1 {
		t.Fatalf("snapshot count = %d, want 1", got)
	}
	if got := st.CalItemCount(); got == 0 {
		t.Fatalf("calendar items = %d, want > 0", got)
	}
}

// TestRunBuildsAllWeeksWithEmptyWeek locks the scheduled (no --week) form:
// an empty week materializes every natural week in today..today+13, so the
// batch count exceeds one for a fixed mid-week clock.
func TestRunBuildsAllWeeksWithEmptyWeek(t *testing.T) {
	ctx := context.Background()
	st := kanjutheme.NewMemoryStore()
	st.SetEnabled(true)
	seedPool(st)
	cmd := New(newRealService(st))

	out, err := cmd.Run(ctx, "")
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if !strings.HasPrefix(out, "追剧日历：") {
		t.Fatalf("Run output = %q, want summary line", out)
	}
	if got := st.SnapshotCount(); got < 2 {
		t.Fatalf("snapshot count = %d, want >= 2 (today..today+13 spans multiple natural weeks)", got)
	}
}

// TestRunInvalidWeekFailsClosed locks the fail-closed invalid-input contract: a
// malformed --week is surfaced as a non-nil error, never a fabricated success.
func TestRunInvalidWeekFailsClosed(t *testing.T) {
	ctx := context.Background()
	st := kanjutheme.NewMemoryStore()
	st.SetEnabled(true)
	cmd := New(newRealService(st))

	if _, err := cmd.Run(ctx, "2026-13-45"); !errors.Is(err, kanjutheme.ErrValidationFailed) {
		t.Fatalf("Run err = %v, want ErrValidationFailed", err)
	}
	if got := st.SnapshotCount(); got != 0 {
		t.Fatalf("snapshot count = %d, want 0 (invalid week must not materialize)", got)
	}
}
