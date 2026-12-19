package statretention

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/retention"
)

// fakeComputer pins argument passing and error propagation in isolation from
// the retention store.
type fakeComputer struct {
	called bool
	days   int
	at     string
	cells  []retention.Cell
	err    error
}

func (f *fakeComputer) ComputeBatch(_ context.Context, days int, at string) ([]retention.Cell, error) {
	f.called = true
	f.days = days
	f.at = at
	return f.cells, f.err
}

// ctx returns a background context for command tests (no cancellation needed).
func ctx() context.Context { return context.Background() }

// TestDefaultDaysAbsent pins the v11 default: an absent --days selects
// DefaultDays (7) and an absent --at passes "" so the retention service
// resolves "yesterday" itself (v11 passes null).
func TestDefaultDaysAbsent(t *testing.T) {
	f := &fakeComputer{cells: []retention.Cell{{CohortDate: "2026-09-24", IntervalDays: 1, CohortSize: 2, ReturnedCount: 1}}}
	cmd := New(f)

	out, err := cmd.Run(ctx(), "", "")
	if err != nil {
		t.Fatalf("Run() err = %v, want nil", err)
	}
	if !f.called {
		t.Fatal("compute not called")
	}
	if f.days != DefaultDays {
		t.Fatalf("days = %d, want %d", f.days, DefaultDays)
	}
	if f.at != "" {
		t.Fatalf("at = %q, want empty (service resolves yesterday)", f.at)
	}
	if !strings.Contains(out, "已计算 1 个留存格子") {
		t.Fatalf("output %q missing total line", out)
	}
}

// TestInvalidDaysNonNumeric pins the strict integer guard: "--days=abc" fails
// loudly with ErrInvalidDaysOption and the compute boundary is never reached
// (v11 filter_var(...) === false → exit 1, no stat_retention writes).
func TestInvalidDaysNonNumeric(t *testing.T) {
	f := &fakeComputer{}
	cmd := New(f)

	_, err := cmd.Run(ctx(), "abc", "2026-09-25")
	if !errors.Is(err, ErrInvalidDaysOption) {
		t.Fatalf("Run(abc) err = %v, want ErrInvalidDaysOption", err)
	}
	if f.called {
		t.Fatal("compute called for non-numeric --days, want short-circuit")
	}
}

// TestInvalidDaysOutOfRange drives the real retention service: --days=0 and
// --days=366 are rejected by the service range check (ErrInvalidDays) and no
// stat_retention cell is written (fail-closed, no partial write).
func TestInvalidDaysOutOfRange(t *testing.T) {
	store := retention.NewMemoryStore()
	cmd := New(retention.New(store))

	for _, days := range []string{"0", "366"} {
		_, err := cmd.Run(ctx(), days, "2026-09-25")
		if !errors.Is(err, retention.ErrInvalidDays) {
			t.Fatalf("Run(%s) err = %v, want ErrInvalidDays", days, err)
		}
	}
	if store.CellCount() != 0 {
		t.Fatalf("cell count = %d, want 0 (no write on invalid --days)", store.CellCount())
	}
}

// TestInvalidReference drives the real retention service: a malformed --at
// ("2026/09/25") fails with ErrInvalidReference and no cell is written.
func TestInvalidReference(t *testing.T) {
	store := retention.NewMemoryStore()
	cmd := New(retention.New(store))

	_, err := cmd.Run(ctx(), "1", "2026/09/25")
	if !errors.Is(err, retention.ErrInvalidReference) {
		t.Fatalf("Run(at=2026/09/25) err = %v, want ErrInvalidReference", err)
	}
	if store.CellCount() != 0 {
		t.Fatalf("cell count = %d, want 0 (no write on invalid --at)", store.CellCount())
	}
}

// TestNilComputeFailClosed pins the missing-dependency guard: a Command built
// with a nil compute fails closed with ErrNotWired instead of panicking.
func TestNilComputeFailClosed(t *testing.T) {
	cmd := New(nil)
	_, err := cmd.Run(ctx(), "1", "2026-09-25")
	if !errors.Is(err, ErrNotWired) {
		t.Fatalf("Run(nil compute) err = %v, want ErrNotWired", err)
	}
}

// TestRunPropagatesStoreError pins fail-closed on store failure: any error from
// ComputeBatch surfaces as a non-nil Run error (mapped to a non-zero exit by
// the caller), never a rendered success.
func TestRunPropagatesStoreError(t *testing.T) {
	boom := errors.New("store down")
	cmd := New(&fakeComputer{err: boom})

	_, err := cmd.Run(ctx(), "1", "2026-09-25")
	if !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want %v", err, boom)
	}
}

// TestDefaultDaysSevenCellsEndToEnd pins the v11 CLI contract "未显式传 --days 时取
// 默认 7 天" over the real retention service: Run with an absent --days and an
// explicit --at computes exactly 7 cells (one per interval 1..7), even on an
// empty store.
func TestDefaultDaysSevenCellsEndToEnd(t *testing.T) {
	store := retention.NewMemoryStore()
	cmd := New(retention.New(store))

	out, err := cmd.Run(ctx(), "", "2026-09-30")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out, "已计算 7 个留存格子") {
		t.Fatalf("output %q missing 7-cell total line", out)
	}
	if store.CellCount() != 7 {
		t.Fatalf("cell count = %d, want 7 (default --days=7)", store.CellCount())
	}
	// cohort_date = reference - interval, so interval 7 → 2026-09-23.
	if _, ok := store.Cell("2026-09-23", retention.CohortTypeVisitor, 7); !ok {
		t.Fatal("cell (2026-09-23, visitor, 7) missing")
	}
	if _, ok := store.Cell("2026-09-29", retention.CohortTypeVisitor, 1); !ok {
		t.Fatal("cell (2026-09-29, visitor, 1) missing")
	}
}

// TestRunComputesAndRenders is the end-to-end positive: the command drives the
// real retention service over a MemoryStore seeded with the v11 fixture
// (StatRetentionServiceTest) and renders the exact per-cell output. Replay is
// idempotent (DELETE+INSERT converges to the same cells, not new rows).
func TestRunComputesAndRenders(t *testing.T) {
	store := retention.NewMemoryStore()
	// v11 StatRetentionServiceTest first case:
	//   X: 09-23 first, 09-25 return (interval 2 hit)
	//   Y: 09-24 first, 09-25 return (interval 1 hit)
	//   Z: 09-24 first, no return
	//   W: 09-23 first, no return
	store.SeedSession("1.1.1.0", "desktop", "2026-09-23 10:00:00")
	store.SeedSession("1.1.1.0", "desktop", "2026-09-25 10:00:00")
	store.SeedSession("2.2.2.0", "mobile", "2026-09-24 10:00:00")
	store.SeedSession("2.2.2.0", "mobile", "2026-09-25 11:00:00")
	store.SeedSession("3.3.3.0", "desktop", "2026-09-24 12:00:00")
	store.SeedSession("4.4.4.0", "mobile", "2026-09-23 12:00:00")

	cmd := New(retention.New(store))

	out, err := cmd.Run(ctx(), "2", "2026-09-25")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !strings.Contains(out, "已计算 2 个留存格子") {
		t.Fatalf("output %q missing total line", out)
	}
	if !strings.Contains(out, "cohort_date=2026-09-24 interval_days=1 cohort_size=2 returned_count=1") {
		t.Fatalf("output %q missing interval-1 cell line", out)
	}
	if !strings.Contains(out, "cohort_date=2026-09-23 interval_days=2 cohort_size=2 returned_count=1") {
		t.Fatalf("output %q missing interval-2 cell line", out)
	}
	if strings.Contains(out, "retention_rate=") {
		t.Fatalf("output %q must not print retention_rate (v11 prints counts only)", out)
	}

	// interval 1 → cohort 2026-09-24: Y and Z first-visited → cohort_size=2, only Y returned.
	c1, ok := store.Cell("2026-09-24", retention.CohortTypeVisitor, 1)
	if !ok {
		t.Fatal("cell (2026-09-24, visitor, 1) missing")
	}
	if c1.CohortSize != 2 || c1.ReturnedCount != 1 {
		t.Fatalf("interval-1 cell = (%d,%d), want (2,1)", c1.CohortSize, c1.ReturnedCount)
	}
	// interval 2 → cohort 2026-09-23: X and W → cohort_size=2, only X returned.
	c2, ok := store.Cell("2026-09-23", retention.CohortTypeVisitor, 2)
	if !ok {
		t.Fatal("cell (2026-09-23, visitor, 2) missing")
	}
	if c2.CohortSize != 2 || c2.ReturnedCount != 1 {
		t.Fatalf("interval-2 cell = (%d,%d), want (2,1)", c2.CohortSize, c2.ReturnedCount)
	}
	if store.CellCount() != 2 {
		t.Fatalf("cell count = %d, want 2", store.CellCount())
	}

	// Replay converges, never grows (G03 idempotency at the command layer).
	if _, err := cmd.Run(ctx(), "2", "2026-09-25"); err != nil {
		t.Fatalf("replay Run: %v", err)
	}
	if store.CellCount() != 2 {
		t.Fatalf("cell count after replay = %d, want 2 (DELETE+INSERT idempotent)", store.CellCount())
	}
}

// TestRenderEmpty pins the zero-cell output (a valid --days with an empty
// database still succeeds and reports 0 cells, never an error).
func TestRenderEmpty(t *testing.T) {
	out := render(nil)
	if out != "已计算 0 个留存格子\n" {
		t.Fatalf("render(nil) = %q, want %q", out, "已计算 0 个留存格子\n")
	}
}
