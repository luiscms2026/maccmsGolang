package recycle

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// ts returns a pointer to the given instant, the shape the executor produces
// when it scans a recycled_at column into *time.Time.
func ts(v string) *time.Time {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestAssertDeleteEligibleAllRecycled(t *testing.T) {
	rows := []Row{
		{ID: 1, RecycledAt: ts("2026-12-15T10:00:00Z")},
		{ID: 2, RecycledAt: ts("2026-12-15T10:01:00Z")},
		{ID: 3, RecycledAt: ts("2026-12-15T10:02:00Z")},
	}
	if err := AssertDeleteEligible(rows); err != nil {
		t.Fatalf("AssertDeleteEligible(all recycled) = %v, want nil", err)
	}
}

func TestAssertDeleteEligibleSingleRow(t *testing.T) {
	if err := AssertDeleteEligible([]Row{{ID: 1, RecycledAt: ts("2026-12-15T10:00:00Z")}}); err != nil {
		t.Fatalf("AssertDeleteEligible(single recycled) = %v, want nil", err)
	}
}

func TestAssertDeleteEligibleEmpty(t *testing.T) {
	// A delete over ids that match no rows selects nothing; v11 skips the loop
	// and returns deleted=0, so the gate must pass.
	if err := AssertDeleteEligible(nil); err != nil {
		t.Fatalf("AssertDeleteEligible(nil) = %v, want nil", err)
	}
	if err := AssertDeleteEligible([]Row{}); err != nil {
		t.Fatalf("AssertDeleteEligible(empty) = %v, want nil", err)
	}
}

func TestAssertDeleteEligibleRejectsNotRecycled(t *testing.T) {
	cases := []struct {
		name string
		rows []Row
	}{
		{
			name: "single not recycled",
			rows: []Row{{ID: 1, RecycledAt: nil}},
		},
		{
			name: "not recycled among recycled",
			rows: []Row{
				{ID: 1, RecycledAt: ts("2026-12-15T10:00:00Z")},
				{ID: 2, RecycledAt: nil},
				{ID: 3, RecycledAt: ts("2026-12-15T10:02:00Z")},
			},
		},
		{
			name: "first not recycled stops the scan",
			rows: []Row{
				{ID: 1, RecycledAt: nil},
				{ID: 2, RecycledAt: ts("2026-12-15T10:01:00Z")},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := AssertDeleteEligible(tc.rows)
			if err == nil {
				t.Fatal("AssertDeleteEligible() = nil, want NotInRecycleError")
			}
			if got := NotInRecycleCode(err); got != CodeNotInRecycle {
				t.Fatalf("NotInRecycleCode(err) = %q, want %q", got, CodeNotInRecycle)
			}
			if got := err.Error(); got != CodeNotInRecycle {
				t.Fatalf("err.Error() = %q, want %q", got, CodeNotInRecycle)
			}
		})
	}
}

func TestRowRecycled(t *testing.T) {
	notRecycled := Row{ID: 1, RecycledAt: nil}
	if notRecycled.Recycled() {
		t.Fatal("Row{RecycledAt: nil}.Recycled() = true, want false")
	}
	recycled := Row{ID: 1, RecycledAt: ts("2026-12-15T10:00:00Z")}
	if !recycled.Recycled() {
		t.Fatal("Row{RecycledAt: non-nil}.Recycled() = false, want true")
	}
}

func TestNotInRecycleCode(t *testing.T) {
	if got := NotInRecycleCode(nil); got != "" {
		t.Fatalf("NotInRecycleCode(nil) = %q, want empty", got)
	}
	if got := NotInRecycleCode(errors.New("other")); got != "" {
		t.Fatalf("NotInRecycleCode(other) = %q, want empty", got)
	}
	if got := NotInRecycleCode(&NotInRecycleError{}); got != CodeNotInRecycle {
		t.Fatalf("NotInRecycleCode(NotInRecycleError) = %q, want %q", got, CodeNotInRecycle)
	}
	// The helper must unwrap: the executor may annotate with %w.
	wrapped := fmt.Errorf("delete batch failed: %w", &NotInRecycleError{})
	if got := NotInRecycleCode(wrapped); got != CodeNotInRecycle {
		t.Fatalf("NotInRecycleCode(wrapped) = %q, want %q", got, CodeNotInRecycle)
	}
}
