package retention

import (
	"context"
	"math"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// ——— Rate ———

func TestRate(t *testing.T) {
	cases := []struct {
		returned, cohort int
		want             float64
	}{
		{0, 0, 0.0},
		{5, 0, 0.0},
		{0, 5, 0.0},
		{1, 1, 1.0},
		{2, 3, 0.6667},
		{1, 3, 0.3333},
		{2, 4, 0.5},
		{1, 8, 0.125},
		{7, 10, 0.7},
		{333, 1000, 0.333},
	}
	for _, tc := range cases {
		got := Rate(tc.returned, tc.cohort)
		if math.Abs(got-tc.want) > 1e-9 {
			t.Fatalf("Rate(%d,%d) = %v, want %v", tc.returned, tc.cohort, got, tc.want)
		}
	}
}

// ——— resolveReferenceDay ———

func TestResolveReferenceDay(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)

	if got, err := resolveReferenceDay(now, ""); err != nil || got != "2026-12-14" {
		t.Fatalf("resolveReferenceDay(now, \"\") = (%q, %v), want (2026-12-14, nil)", got, err)
	}
	if got, err := resolveReferenceDay(now, "2026-09-20"); err != nil || got != "2026-09-20" {
		t.Fatalf("resolveReferenceDay(now, 2026-09-20) = (%q, %v)", got, err)
	}
	for _, bad := range []string{"2026-09-20 10:00:00", "2026/09/20", "not-a-date", "2026-02-30"} {
		if _, err := resolveReferenceDay(now, bad); err != ErrInvalidReference {
			t.Fatalf("resolveReferenceDay(now, %q) err = %v, want ErrInvalidReference", bad, err)
		}
	}
}

// ——— intersectSize ———

func TestIntersectSize(t *testing.T) {
	a := map[VisitorKey]struct{}{
		{IPTruncated: "10.0.0.1", DeviceCategory: "mobile"}:  {},
		{IPTruncated: "10.0.0.2", DeviceCategory: "desktop"}: {},
		{IPTruncated: "10.0.0.3", DeviceCategory: "mobile"}:  {},
	}
	b := map[VisitorKey]struct{}{
		{IPTruncated: "10.0.0.1", DeviceCategory: "mobile"}:  {},
		{IPTruncated: "10.0.0.2", DeviceCategory: "desktop"}: {},
		{IPTruncated: "10.0.0.9", DeviceCategory: "tablet"}:  {},
	}
	if got := intersectSize(a, b); got != 2 {
		t.Fatalf("intersectSize = %d, want 2", got)
	}
	if got := intersectSize(a, map[VisitorKey]struct{}{}); got != 0 {
		t.Fatalf("intersectSize(empty) = %d, want 0", got)
	}
}

// ——— MemoryStore-backed ComputeCell ———

// seedRetentionSessions seeds a cohort day (2026-12-14) with three distinct
// visitors (one duplicated on the same (ip,device) identity) and a return day
// (2026-12-15) with two of them returning plus one non-cohort visitor.
func seedRetentionSessions(t *testing.T, store Store) {
	t.Helper()
	m, ok := store.(*MemoryStore)
	if !ok {
		t.Fatalf("expected *MemoryStore, got %T", store)
	}
	// cohort day 2026-12-14: distinct (ip,device) = 3 (the 4th row dupes 10.0.0.1/mobile).
	m.SeedSession("10.0.0.1", "mobile", "2026-12-14 09:00:00")
	m.SeedSession("10.0.0.1", "mobile", "2026-12-14 15:00:00") // duplicate identity
	m.SeedSession("10.0.0.2", "desktop", "2026-12-14 10:30:00")
	m.SeedSession("10.0.0.3", "mobile", "2026-12-14 23:59:59")
	// return day 2026-12-15: 10.0.0.1 and 10.0.0.2 return; 10.0.0.9 is new.
	m.SeedSession("10.0.0.1", "mobile", "2026-12-15 08:00:00")
	m.SeedSession("10.0.0.2", "desktop", "2026-12-15 12:00:00")
	m.SeedSession("10.0.0.9", "tablet", "2026-12-15 20:00:00")
}

func TestComputeCellDedupAndRateMemory(t *testing.T) {
	store := NewMemoryStore()
	seedRetentionSessions(t, store)
	svc := New(store)

	cell, err := svc.ComputeCell(ctx(), "2026-12-15", 1)
	if err != nil {
		t.Fatalf("ComputeCell: %v", err)
	}

	if cell.CohortDate != "2026-12-14" {
		t.Fatalf("cohort_date = %q, want 2026-12-14", cell.CohortDate)
	}
	if cell.CohortType != CohortTypeVisitor {
		t.Fatalf("cohort_type = %q, want %q", cell.CohortType, CohortTypeVisitor)
	}
	if cell.IntervalDays != 1 {
		t.Fatalf("interval_days = %d, want 1", cell.IntervalDays)
	}
	if cell.CohortSize != 3 {
		t.Fatalf("cohort_size = %d, want 3 (dedup by ip|device)", cell.CohortSize)
	}
	if cell.ReturnedCount != 2 {
		t.Fatalf("returned_count = %d, want 2", cell.ReturnedCount)
	}
	if cell.RetentionRate != 0.6667 {
		t.Fatalf("retention_rate = %v, want 0.6667", cell.RetentionRate)
	}

	// The persisted cell matches the returned cell.
	got, ok := store.Cell("2026-12-14", CohortTypeVisitor, 1)
	if !ok {
		t.Fatal("persisted cell missing")
	}
	if got.CohortSize != 3 || got.ReturnedCount != 2 {
		t.Fatalf("persisted cell = %+v, want cohort_size=3 returned_count=2", got)
	}
}

func TestComputeCellIdempotentMemory(t *testing.T) {
	store := NewMemoryStore()
	seedRetentionSessions(t, store)
	svc := New(store)

	first, err := svc.ComputeCell(ctx(), "2026-12-15", 1)
	if err != nil {
		t.Fatalf("first ComputeCell: %v", err)
	}
	second, err := svc.ComputeCell(ctx(), "2026-12-15", 1)
	if err != nil {
		t.Fatalf("second ComputeCell: %v", err)
	}

	if first.CohortSize != second.CohortSize || first.ReturnedCount != second.ReturnedCount {
		t.Fatalf("rerun drifted: first=(%d,%d) second=(%d,%d)",
			first.CohortSize, first.ReturnedCount, second.CohortSize, second.ReturnedCount)
	}
	if first.RetentionRate != second.RetentionRate {
		t.Fatalf("rerun rate drifted: %v vs %v", first.RetentionRate, second.RetentionRate)
	}
	if store.CellCount() != 1 {
		t.Fatalf("cell count = %d, want 1 (DELETE+INSERT replaced the row)", store.CellCount())
	}
}

func TestComputeCellZeroCohort(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	cell, err := svc.ComputeCell(ctx(), "2026-12-15", 1)
	if err != nil {
		t.Fatalf("ComputeCell: %v", err)
	}
	if cell.CohortSize != 0 || cell.ReturnedCount != 0 || cell.RetentionRate != 0.0 {
		t.Fatalf("empty cohort cell = %+v, want zeros and rate 0.0", cell)
	}
}

func TestComputeBatchBoundsAndReference(t *testing.T) {
	svc := New(NewMemoryStore())

	if _, err := svc.ComputeBatch(ctx(), 0, "2026-12-15"); err != ErrInvalidDays {
		t.Fatalf("days=0 err = %v, want ErrInvalidDays", err)
	}
	if _, err := svc.ComputeBatch(ctx(), 366, "2026-12-15"); err != ErrInvalidDays {
		t.Fatalf("days=366 err = %v, want ErrInvalidDays", err)
	}
	if _, err := svc.ComputeBatch(ctx(), 1, "bad"); err != ErrInvalidReference {
		t.Fatalf("at=bad err = %v, want ErrInvalidReference", err)
	}
	if _, err := svc.ComputeCell(ctx(), "bad", 1); err != ErrInvalidReference {
		t.Fatalf("ComputeCell reference=bad err = %v, want ErrInvalidReference", err)
	}
	if _, err := svc.ComputeCell(ctx(), "2026-12-15", 0); err != ErrInvalidInterval {
		t.Fatalf("ComputeCell interval=0 err = %v, want ErrInvalidInterval", err)
	}
}

func TestComputeBatchCells(t *testing.T) {
	store := NewMemoryStore()
	seedRetentionSessions(t, store)
	svc := New(store)

	cells, err := svc.ComputeBatch(ctx(), 3, "2026-12-15")
	if err != nil {
		t.Fatalf("ComputeBatch: %v", err)
	}
	if len(cells) != 3 {
		t.Fatalf("cells = %d, want 3", len(cells))
	}
	// interval 1 → cohort 2026-12-14 (has data), interval 2 → 2026-12-13, interval 3 → 2026-12-12.
	if cells[0].CohortDate != "2026-12-14" || cells[0].IntervalDays != 1 {
		t.Fatalf("cells[0] = %+v, want cohort 2026-12-14 interval 1", cells[0])
	}
	if cells[0].CohortSize != 3 || cells[0].ReturnedCount != 2 {
		t.Fatalf("cells[0] counts = (%d,%d), want (3,2)", cells[0].CohortSize, cells[0].ReturnedCount)
	}
	if cells[1].CohortDate != "2026-12-13" || cells[1].IntervalDays != 2 {
		t.Fatalf("cells[1] = %+v, want cohort 2026-12-13 interval 2", cells[1])
	}
	if cells[1].CohortSize != 0 || cells[1].ReturnedCount != 0 {
		t.Fatalf("cells[1] counts = (%d,%d), want (0,0)", cells[1].CohortSize, cells[1].ReturnedCount)
	}
	if store.CellCount() != 3 {
		t.Fatalf("cell count = %d, want 3", store.CellCount())
	}
}
